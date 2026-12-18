package service

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var ErrMetadataSearchUnavailable = errors.New("数据源请求失败，请稍后重试")

// Keep transport failures separate from a valid, empty result. This report is
// request-local; neither search terms nor provider error bodies enter SSE.
type MetadataSearchReport struct {
	Results   []ComicMetadata
	sources   []string
	failed    map[string]bool
	novel     bool
	selection *comicSelection
}

func (r MetadataSearchReport) EmptyWithoutErrors() bool {
	return len(r.sources) != 0 && len(r.Results) == 0 && len(r.failed) == 0
}

func (r MetadataSearchReport) summary(reasons []string) string {
	sources := append([]string(nil), r.sources...)
	bySource := make(map[string][]string)
	for i, m := range r.Results {
		if _, ok := bySource[m.Source]; !ok && len(r.sources) == 0 {
			sources = append(sources, m.Source)
		}
		reason := "候选"
		if i < len(reasons) && reasons[i] != "" {
			reason = reasons[i]
		}
		if m.detailUnavailable && reason != "详情失败" {
			reason += "（详情失败）"
		}
		bySource[m.Source] = append(bySource[m.Source], reason)
	}
	var parts []string
	for _, id := range sources {
		items := bySource[id]
		counts := make(map[string]int)
		for _, reason := range items {
			counts[reason]++
		}
		var detail []string
		for _, reason := range uniqueNonEmptyStrings(items) {
			detail = append(detail, fmt.Sprintf("%s%d", reason, counts[reason]))
		}
		if r.failed[id] {
			detail = append(detail, "请求失败")
		} else if len(items) == 0 {
			detail = append(detail, "无结果")
		}
		parts = append(parts, id+"："+strings.Join(detail, "、"))
	}
	return strings.Join(parts, "；")
}

// ============================================================
// Unified search (parallel)
// ============================================================

var metadataAddress = regexp.MustCompile(`(?i)://|^//|^(?:www\.|(?:[a-z0-9-]+\.)+[a-z]{2,}(?:[/:?#]|$))`)

func metadataLink(query string) bool {
	query = strings.TrimSpace(query)
	return metadataAddress.MatchString(query) || strings.HasPrefix(query, "/") || strings.Contains(strings.ToLower(query), "ac.qq.com/")
}

// SearchMetadata searches multiple sources concurrently.
// contentType: "comic" | "novel" | "" (auto-detect default sources).
func SearchMetadata(query string, sources []string, lang string, contentType ...string) []ComicMetadata {
	ct := ""
	if len(contentType) > 0 {
		ct = contentType[0]
	}

	items, _ := ManualMetadataSearch(query, sources, lang, ct)
	return items
}

func ManualMetadataSearch(query string, sources []string, lang, kind string) ([]ComicMetadata, string) {
	if metadataLink(query) {
		switch {
		case kind == "novel":
			return nil, "请输入小说书名"
		case biliWorkURL.MatchString(strings.TrimSpace(query)):
			sources = []string{biliSourceName}
		case tencentComicIDFromQuery(query) != "":
			sources = []string{tencentSourceName}
		default:
			return nil, "不支持的作品链接"
		}
	}
	if len(sources) == 0 {
		if kind == "novel" {
			sources = []string{"googlebooks", "anilist_novel", "bangumi_novel"}
		} else {
			sources = []string{"bilibili", "tencent", "anilist", "bangumi", "mangadex", "mangaupdates", "kitsu"}
		}
	}
	r := searchMetadataReport(query, sources, lang)
	if kind != "novel" {
		orderComicCandidates(r.Results, query, sources)
	}
	if r.failed[biliSourceName] && (len(r.Results) == 0 || len(sources) == 1 || sources[0] == biliSourceName) {
		return r.Results, "哔哩哔哩漫画暂时不可用，可粘贴作品链接"
	}
	if len(r.Results) == 0 && len(r.failed) > 0 {
		return nil, ErrMetadataSearchUnavailable.Error()
	}
	return r.Results, ""
}

// Source priority breaks ties between matches, not between a match and an unrelated book.
func orderComicCandidates(items []ComicMetadata, query string, sources []string) {
	selection := newComicSelection(query)
	orderMetadataSources(items, sources)
	slices.SortStableFunc(items, func(a, b ComicMetadata) int {
		ar, br := selection.titleRank(a), selection.titleRank(b)
		if a.Source == b.Source || ar == noTitle || br == noTitle {
			return br - ar
		}
		return 0
	})
}

func searchMetadataReport(query string, sources []string, lang string) MetadataSearchReport {
	if metadataLink(query) {
		if biliWorkURL.MatchString(strings.TrimSpace(query)) && slices.Contains(sources, biliSourceName) {
			r := MetadataSearchReport{sources: []string{biliSourceName}, failed: make(map[string]bool)}
			r.Results = r.doSearch(query, lang)
			return r
		}
		if id := tencentComicIDFromQuery(query); id != "" && slices.Contains(sources, tencentSourceName) {
			r := MetadataSearchReport{sources: []string{tencentSourceName}, failed: make(map[string]bool)}
			r.Results = r.doSearch(id, lang)
			return r
		}
		return MetadataSearchReport{}
	}
	r := MetadataSearchReport{sources: sources, failed: make(map[string]bool)}
	all := r.doSearch(query, lang)

	// A hit on another site must not suppress a title retry on Bilibili.
	if slices.Contains(sources, biliSourceName) && !r.failed[biliSourceName] {
		selection := newComicSelection(query)
		queries := append(metadataQueries(query, biliSourceName, ComicMetadata{}), comicSearchHint(query, biliSourceName))
		for _, q := range uniqueNonEmptyStrings(queries) {
			if slices.ContainsFunc(all, func(m ComicMetadata) bool {
				return m.Source == biliSourceName && selection.titleRank(m) != noTitle
			}) {
				break
			}
			if q == query || metadataLink(q) || !usableMetadataTitle(titleIdentity(q)) {
				continue
			}
			extra := SearchBilibiliComic(q, lang)
			if extra == nil {
				r.failed[biliSourceName] = true
				break
			}
			all = mergeResults(all, MatchingComicResults(query, extra))
		}
	}
	if clean := CleanTitle(query); len(all) < 3 && len(clean) >= 2 && clean != query && !metadataLink(clean) {
		retry := r
		retry.sources = slices.DeleteFunc(slices.Clone(sources), func(id string) bool { return id == biliSourceName || r.failed[id] })
		all = mergeResults(all, retry.doSearch(clean, lang))
	}

	// 按标题与搜索关键词的匹配度排序，优先返回最相关的结果
	sortByRelevance(all, query, lang)

	r.Results = all
	return r
}

// Adapters return a non-nil empty slice for a successful empty response,
// nil for a failed request/invalid envelope. Collect in configuration order.
func metadataProvider(id, query, lang string) []ComicMetadata {
	providers := map[string]func(string, string) []ComicMetadata{
		"anilist": SearchAniList, "anilist_novel": SearchAniListNovel, "bangumi": SearchBangumi,
		"bangumi_novel": SearchBangumiNovel, "mangadex": SearchMangaDex, "mangaupdates": SearchMangaUpdates,
		"kitsu": SearchKitsu, "tencent": SearchTencentComic, "bilibili": SearchBilibiliComic, "googlebooks": SearchGoogleBooks,
	}
	if search := providers[id]; search != nil {
		return search(query, lang)
	}
	return nil
}

func (r MetadataSearchReport) doSearch(query, lang string) []ComicMetadata {
	responses := make([]chan []ComicMetadata, len(r.sources))
	for i, id := range r.sources {
		responses[i] = make(chan []ComicMetadata, 1)
		if r.failed[id] {
			responses[i] <- nil
			continue
		}
		go func() {
			responses[i] <- metadataProvider(id, query, lang)
		}()
	}
	var all []ComicMetadata
	for i, result := range responses {
		items := <-result
		if items == nil {
			r.failed[r.sources[i]] = true
		}
		all = append(all, items...)
	}
	return all
}

// A second query must not hide another author/year under the same title.
func mergeResults(primary, extra []ComicMetadata) []ComicMetadata {
	type key struct {
		source, title string
		id            matchIdentity
	}
	seen := make(map[key]int)
	merged := make([]ComicMetadata, 0, len(primary)+len(extra))
	for _, list := range [][]ComicMetadata{primary, extra} {
		for _, m := range list {
			k := key{source: m.Source, title: m.providerID}
			if m.providerID == "" || m.providerID == "0" {
				k.title, k.id = strings.ToLower(m.Title), metadataIdentity(m)
			}
			if i, ok := seen[k]; ok {
				old := merged[i]
				if old.detailUnavailable && !m.detailUnavailable || m.otherMedium {
					merged[i] = m
				}
				merged[i].otherMedium = old.otherMedium || m.otherMedium
				merged[i].Aliases = uniqueNonEmptyStrings(slices.Concat(old.Aliases, m.Aliases))
				continue
			}
			seen[k] = len(merged)
			merged = append(merged, m)
		}
	}
	return merged
}
