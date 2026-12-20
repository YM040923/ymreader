package service

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func SearchMetadataForTarget(ctx context.Context, query, libraryID, lang, kind string, target ComicMetadata, row *store.LogicalWork, skipCover bool, work *Work) (MetadataSearchReport, error) {
	if kind == "novel" {
		return SearchAutomaticMetadataReport(query, libraryID, lang, kind)
	}
	prefs, err := LoadMetadataSources()
	if err != nil {
		return MetadataSearchReport{}, err
	}
	sources := prefs.enabled(libraryID)
	if len(sources) == 0 {
		return MetadataSearchReport{}, ErrNoMetadataSources
	}
	if err := ctx.Err(); err != nil {
		return MetadataSearchReport{}, err
	}
	if work != nil && work.LibraryID == libraryID && work.Title == target.Title && !store.IsDrive115Library(libraryID) {
		if embedded := workComicInfo(*work, row); embedded != nil {
			sources = append([]string{"comicinfo"}, sources...)
			return orderedMetadata(ctx, sources, query, lang, target, row, skipCover, false, func(id, q, language string) []ComicMetadata {
				if id == "comicinfo" {
					return []ComicMetadata{*embedded}
				}
				return metadataProvider(id, q, language)
			})
		}
	}
	return orderedMetadata(ctx, sources, query, lang, target, row, skipCover, false, metadataProvider)
}

// ComicInfo in a chapter archive can describe that chapter instead of the whole series.
func workComicInfo(work Work, row *store.LogicalWork) *ComicMetadata {
	id := work.RepresentativeComicID
	if id == "" || store.IsDrive115Library(work.LibraryID) || store.IsDrive115Comic(id) || MetadataWorkProtected(row) ||
		row != nil && (row.ID != work.ID || row.LibraryID != work.LibraryID) {
		return nil
	}
	file, err := GlobalFileResolver.ResolveContentPath(id)
	if err != nil || file.LibraryID != work.LibraryID || file.IsFolder || file.AbsolutePath == "" || isPDF(file.AbsolutePath) || IsNovelFilename(file.AbsolutePath) {
		return nil
	}
	meta, err := ExtractComicInfoFromArchive(file.AbsolutePath)
	if err != nil || meta == nil || newComicSelection(work.Title).titleRank(*meta) != exactTitle {
		return nil
	}
	return meta
}

type comicSelection struct {
	name    string
	want    matchIdentity
	match   ComicMetadata
	picked  map[string]bool
	reasons []string
}

func newComicSelection(name string) *comicSelection {
	return &comicSelection{name: name, want: titleIdentity(name), picked: make(map[string]bool)}
}

var comicEditionSuffix = regexp.MustCompile(`(?i)\s*[@＠]\s*comic\s*[!！。]*\s*$`)
var comicScript = strings.NewReplacer("徹", "彻", "敗", "败", "復", "复", "輝", "辉", "腦", "脑", "頭", "头", "養", "养", "嬌", "娇", "門", "门", "鑰", "钥")

func comicTitle(name string) string {
	name = strings.TrimSpace(comicEditionSuffix.ReplaceAllString(strings.TrimSpace(name), ""))
	return comicScript.Replace(name)
}

func titleIdentity(name string) matchIdentity {
	return metadataIdentity(ComicMetadata{Title: comicTitle(name)})
}

const (
	noTitle = iota
	translatedTitle
	exactTitle
)

var comicExtra = regexp.MustCompile(`(?i)画集|画册|画报|设定集|設定集|资料集|資料集|插图集|イラスト集|ファンブック|\b(?:art[ -]?book|illustrations?|fan[ -]?book|novel)\b|(?:小[说説]|小说版|轻小说|联动|聯動|续作|后日谈|特典)[\]】)》\s]*$`)

// Only an internal function word may be inserted or omitted, never a name, number or negation.
func closeComicTitle(a, b string) bool {
	short, long := []rune(a), []rune(b)
	if len(short) > len(long) {
		short, long = long, short
	}
	if len(short) < 5 || len(long) != len(short)+1 {
		return false
	}
	for i, r := range short {
		if r != long[i] {
			return i > 0 && strings.ContainsRune("的是和与之", long[i]) && slices.Equal(short[i:], long[i+1:])
		}
	}
	return false
}

func (s *comicSelection) compareTitle(title string) (rank int, allowAliases bool) {
	id := titleIdentity(title)
	if id.title == "" || id.volume != "" && id.volume != s.want.volume || id.chapter != "" && id.chapter != s.want.chapter {
		return noTitle, false
	}
	if id.title == s.want.title {
		return exactTitle, false
	}
	// Test editions before CleanTitle can strip a distinguishing suffix in brackets.
	if titleEdition.MatchString(matchWidth(title)) || titleEdition.MatchString(matchWidth(s.name)) || comicExtra.MatchString(matchWidth(comicTitle(title))) ||
		!slices.Equal(titleNumbers.FindAllString(id.title, -1), titleNumbers.FindAllString(s.want.title, -1)) {
		return noTitle, false
	}
	key := matchKey(comicTitle(CleanTitle(s.name)))
	if key != "" && key == matchKey(comicTitle(CleanTitle(title))) {
		return exactTitle, false
	}
	if closeComicTitle(s.want.title, id.title) {
		return translatedTitle, true
	}
	return noTitle, true
}

func (s *comicSelection) titleRank(item ComicMetadata) int {
	if item.otherMedium || strings.HasSuffix(item.Source, "_novel") || item.Source == "googlebooks" || strings.HasPrefix(item.Source, "ai_") {
		return noTitle
	}
	rank, allowAliases := s.compareTitle(item.Title)
	if !allowAliases || item.Source == "comicinfo" {
		if item.Source == "comicinfo" && rank != exactTitle {
			return noTitle
		}
		return rank
	}
	for _, alias := range item.Aliases {
		if alias != item.Title {
			other, _ := s.compareTitle(alias)
			rank = max(rank, other)
		}
	}
	for _, alias := range s.match.Aliases {
		if matchKey(alias) == matchKey(item.Title) {
			return exactTitle
		}
	}
	return rank
}

func MatchingComicResults(query string, items []ComicMetadata) []ComicMetadata {
	selection := newComicSelection(query)
	if !usableMetadataTitle(selection.want) {
		return []ComicMetadata{}
	}
	return slices.DeleteFunc(items, func(m ComicMetadata) bool { return selection.titleRank(m) == noTitle })
}

func fillComicBlanks(best *ComicMetadata, other ComicMetadata) {
	fillMetadataBlanks(best, other)
	if strings.TrimSpace(best.Author) == "" && strings.TrimSpace(other.Author) != "" {
		best.Author = strings.TrimSpace(other.Author)
		best.noteSource("作者", other.Source)
	}
	if best.Year == nil && other.Year != nil {
		best.Year = other.Year
		best.noteSource("年份", other.Source)
	}
}

func (s *comicSelection) add(item ComicMetadata) string {
	if item.Year != nil && (*item.Year < 1000 || *item.Year > time.Now().Year()+1) {
		item.Year = nil
	}
	s.picked[item.Source] = true
	if len(s.picked) == 1 {
		s.match = item
		s.match.FieldSources = make(map[string]string)
		return "书名匹配"
	}
	before := len(s.match.FieldSources)
	fillComicBlanks(&s.match, item)
	if len(s.match.FieldSources) > before {
		return "补充缺项"
	}
	return "已有资料"
}

func (s *comicSelection) accept(items []ComicMetadata) {
	for len(items) > 0 {
		batch, source := items, items[0].Source
		best, rank, start := -1, noTitle, len(s.reasons)
		for len(items) > 0 && items[0].Source == source {
			item := items[0]
			items = items[1:]
			reason := "书名或卷次不符"
			if item.otherMedium || strings.HasSuffix(source, "_novel") || source == "googlebooks" {
				reason = "非漫画版本"
			} else if r := s.titleRank(item); r > noTitle {
				reason = "同源其他候选"
				if !s.picked[source] && r > rank {
					best, rank = len(s.reasons)-start, r
				}
			}
			s.reasons = append(s.reasons, reason)
		}
		if best >= 0 {
			s.reasons[start+best] = s.add(batch[best])
		}
	}
}

func (r MetadataSearchReport) Resolve(ctx context.Context, target ComicMetadata, ai *AIConfig) (ComicMetadata, string, error) {
	if err := ctx.Err(); err != nil {
		return ComicMetadata{}, "", err
	}
	if r.novel {
		return r.resolveNovel(ctx, target, ai)
	}
	s := r.selection
	if s == nil || s.name != target.Title {
		s = newComicSelection(target.Title)
		s.accept(r.Results)
	}
	if !usableMetadataTitle(s.want) {
		return ComicMetadata{}, "", ErrNoTrustedMetadata
	}
	detail := r.summary(s.reasons)
	if len(s.picked) > 0 {
		return s.match, detail, nil
	}
	if len(r.failed) > 0 && len(r.failed) == len(r.sources) {
		return ComicMetadata{}, detail, ErrMetadataSearchUnavailable
	}
	return ComicMetadata{}, detail, ErrNoTrustedMetadata
}

func SearchWorkCover(ctx context.Context, work Work, row *store.LogicalWork, lang string) (MetadataSearchReport, error) {
	if row == nil || row.ID != work.ID || row.LibraryID != work.LibraryID || !CanApplyWorkCover(row, false) {
		return MetadataSearchReport{}, ErrMetadataProtected
	}
	prefs, err := LoadMetadataSources()
	if err != nil {
		return MetadataSearchReport{}, err
	}
	return orderedMetadata(ctx, prefs.enabled(work.LibraryID), work.Title, lang, work.MetadataMatchTarget(), row, false, true, metadataProvider)
}

func orderedMetadata(ctx context.Context, sources []string, query, lang string, target ComicMetadata, row *store.LogicalWork, skipCover, coverOnly bool, lookup func(string, string, string) []ComicMetadata) (MetadataSearchReport, error) {
	s := newComicSelection(target.Title)
	fetchCover := !skipCover && CanApplyWorkCover(row, false)
	tried := make(map[string]bool)
	r := MetadataSearchReport{failed: make(map[string]bool), selection: s}
	if len(sources) == 0 {
		return r, ErrNoMetadataSources
	}
	query = strings.TrimSpace(query)
	if !usableMetadataTitle(s.want) || query == "" || metadataLink(query) {
		return r, ErrNoTrustedMetadata
	}
	for _, source := range sources {
		r.sources = append(r.sources, source)
		var batch []ComicMetadata
		queries := metadataQueries(query, source, s.match)
		if source == "comicinfo" {
			queries = queries[:1]
		} else if hint := comicSearchHint(query, source); hint != "" && !slices.Contains(queries, hint) {
			queries = append(queries, hint)
		}
		for _, q := range queries {
			if ctx.Err() != nil {
				return r, ctx.Err()
			}
			items := lookup(source, q, lang)
			if ctx.Err() != nil {
				return r, ctx.Err()
			}
			if items == nil {
				r.failed[source] = true
				break
			}
			var hits []ComicMetadata
			matched := false
			for _, item := range items {
				if item.Source == source {
					hits = append(hits, item)
					matched = matched || s.titleRank(item) != noTitle
				}
			}
			batch = mergeResults(batch, hits)
			if matched {
				break
			}
		}
		sortByRelevance(batch, query)
		s.accept(batch)
		r.Results = append(r.Results, batch...)
		if fetchCover && s.match.preparedCover == nil && s.match.CoverURL != "" {
			url := s.match.CoverURL
			if !tried[url] {
				tried[url] = true
				data, ratio, err := fetchMetadataCover(ctx, url)
				if ctx.Err() != nil {
					return r, ctx.Err()
				}
				if err == nil {
					s.match.preparedCover = &metadataCover{url: url, data: data, ratio: ratio}
					s.match.coverFailed = false
				}
			}
			if s.match.preparedCover == nil {
				s.match.CoverURL, s.match.coverFailed = "", true
				delete(s.match.FieldSources, "封面")
			}
		}
		if coverOnly {
			if s.match.preparedCover != nil {
				break
			}
			continue
		}
		if len(s.picked) != 0 && metadataComplete(target, row, s.match, skipCover) {
			break
		}
	}
	return r, nil
}

func metadataComplete(target ComicMetadata, row *store.LogicalWork, match ComicMetadata, skipCover bool) bool {
	if row == nil {
		row = &store.LogicalWork{Author: target.Author, Year: target.Year, Description: target.Description, Genre: target.Genre, CoverURL: target.CoverURL}
	}
	if !skipCover && CanApplyWorkCover(row, false) && match.CoverURL == "" {
		return false
	}
	return firstNonEmpty(row.Author, match.Author) != "" && firstNonEmpty(row.Description, match.Description) != "" &&
		firstNonEmpty(row.Genre, match.Genre) != "" && (row.Year != nil || match.Year != nil)
}

// One extra lookup on Chinese indexes only; the full title still decides eligibility.
func comicSearchHint(query, source string) string {
	if source != "bangumi" && source != "tencent" && source != "bilibili" {
		return ""
	}
	name := metadataScript.Replace(CleanTitle(comicTitle(query)))
	if len([]rune(name)) < 5 || titleEdition.MatchString(name) || comicExtra.MatchString(name) {
		return ""
	}
	for _, suffix := range []string{"同学", "老师", "学姐", "学长", "先生", "小姐"} {
		if prefix, _, ok := strings.Cut(name, suffix); ok {
			n := len([]rune(prefix))
			if n >= 2 && n <= 5 && containsCJK(prefix) {
				return prefix
			}
		}
	}
	for _, token := range strings.Fields(name) {
		if len([]rune(token)) >= 4 && token != name && containsCJK(token) {
			return token
		}
	}
	if source == "bangumi" || source == "bilibili" && len([]rune(name)) >= 8 {
		prefix := []rune(name)[:4]
		for _, r := range prefix {
			if !unicode.Is(unicode.Han, r) {
				return ""
			}
		}
		return string(prefix)
	}
	return ""
}

func metadataQueries(query, source string, primary ComicMetadata) []string {
	clean := CleanTitle(query)
	if clean == "" || isQueryWeak(clean) || titleEdition.FindString(matchWidth(query)) != titleEdition.FindString(matchWidth(clean)) {
		clean = query
	}
	if source == "bilibili" {
		short := strings.TrimRight(metadataScript.Replace(comicTitle(clean)), "！!。. ～~")
		if short != "" && short != clean && !isQueryWeak(short) {
			return []string{short, clean}
		}
	}
	if source == "anilist" || source == "kitsu" || source == "mangaupdates" || source == "mangadex" {
		var translated string
		for _, name := range primary.Aliases {
			name = strings.TrimSpace(name)
			if name == "" || strings.EqualFold(name, clean) || len(name) > 300 || strings.ContainsAny(name, "\\/\r\n") ||
				strings.IndexFunc(name, unicode.IsControl) != -1 || titleEdition.MatchString(matchWidth(name)) || !usableMetadataTitle(titleIdentity(name)) {
				continue
			}
			if strings.ContainsFunc(name, func(r rune) bool { return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) }) {
				return []string{name, clean}
			}
			if translated == "" && !containsCJK(name) {
				translated = name
			}
		}
		if translated != "" {
			return []string{translated, clean}
		}
	}
	for _, alt := range []string{query, metadataScript.Replace(clean), metadataTraditional.Replace(clean)} {
		if !strings.EqualFold(alt, clean) {
			return []string{clean, alt}
		}
	}
	return []string{clean}
}
