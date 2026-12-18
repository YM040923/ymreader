package service

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const bangumiAPI = "https://api.bgm.tv"

func SearchBangumi(query, lang string) []ComicMetadata {
	return searchBangumiWithType(query, lang, 1, "bangumi")
}

func SearchBangumiNovel(query, lang string) []ComicMetadata {
	return searchBangumiWithType(query, lang, 2, "bangumi_novel")
}

type bangumiTag struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Search and v0 detail expose different subsets of this subject. Only combine
// responses for the same subject, never two search hits with the same name.
type bangumiSubject struct {
	ID       int          `json:"id"`
	Name     string       `json:"name"`
	NameCN   string       `json:"name_cn"`
	Summary  string       `json:"summary"`
	Date     string       `json:"date"`
	AirDate  string       `json:"air_date"`
	Platform string       `json:"platform"`
	Tags     []bangumiTag `json:"tags"`
	MetaTags []string     `json:"meta_tags"`
	Infobox  []struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	} `json:"infobox"`
	Rating struct {
		Score float64 `json:"score"`
	} `json:"rating"`
	Images struct {
		Large  string `json:"large"`
		Common string `json:"common"`
		Medium string `json:"medium"`
	} `json:"images"`
}

func searchBangumiWithType(query, lang string, bangumiType int, sourceName string) []ComicMetadata {
	u := fmt.Sprintf("%s/search/subject/%s?type=%d&responseGroup=large&max_results=10",
		bangumiAPI, url.PathEscape(query), bangumiType)
	resp, err := httpGet(u, map[string]string{"User-Agent": "NowenReader/1.0", "Accept": "application/json"}, 15*time.Second)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var data struct {
		Results *int             `json:"results"`
		List    []bangumiSubject `json:"list"`
	}
	if json.NewDecoder(resp.Body).Decode(&data) != nil || data.List == nil && (data.Results == nil || *data.Results != 0) {
		return nil
	}
	results := make([]ComicMetadata, len(data.List))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 5)
	for i, subject := range data.List {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = buildBangumiMetadata(subject, fetchBangumiSubjectDetail(subject.ID), lang, sourceName)
		}()
	}
	wg.Wait()
	return results
}

func fetchBangumiSubjectDetail(subjectID int) *bangumiSubject {
	if subjectID <= 0 {
		return nil
	}
	u := fmt.Sprintf("%s/v0/subjects/%d", bangumiAPI, subjectID)
	resp, err := httpGet(u, map[string]string{"User-Agent": "NowenReader/1.0", "Accept": "application/json"}, 10*time.Second)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var detail bangumiSubject
	if json.NewDecoder(resp.Body).Decode(&detail) != nil || detail.ID != subjectID {
		return nil
	}
	return &detail
}

var bangumiDate = regexp.MustCompile(`^([12][0-9]{3})(?:[-./年\s]|$)`)

func bangumiYear(values ...string) *int {
	for _, value := range values {
		if m := bangumiDate.FindStringSubmatch(strings.TrimSpace(value)); m != nil {
			if y, err := strconv.Atoi(m[1]); err == nil && y <= time.Now().Year()+1 {
				return &y
			}
		}
	}
	return nil
}

func buildBangumiMetadata(s bangumiSubject, detail *bangumiSubject, lang, source string) ComicMetadata {
	m := ComicMetadata{Source: source, providerID: strconv.Itoa(s.ID)}
	if detail == nil || detail.ID != s.ID {
		m.detailUnavailable = true
		detail = &bangumiSubject{}
	}
	m.Title = firstNonEmpty(s.Name, detail.Name, s.NameCN, detail.NameCN)
	if strings.HasPrefix(lang, "zh") {
		m.Title = firstNonEmpty(s.NameCN, detail.NameCN, m.Title)
	}
	m.Aliases = uniqueNonEmptyStrings([]string{s.Name, s.NameCN, detail.Name, detail.NameCN})
	m.Description = firstNonEmpty(s.Summary, detail.Summary)
	m.CoverURL = strings.Replace(firstNonEmpty(s.Images.Large, s.Images.Common, s.Images.Medium, detail.Images.Large), "http://", "https://", 1)
	var authors, published, serialized []string
	for _, info := range detail.Infobox {
		value := extractInfoboxValue(info.Value)
		switch info.Key {
		case "作者", "著者", "作画", "原作", "脚本", "绘者", "漫画":
			authors = append(authors, strings.Split(value, ", ")...)
		case "出版社", "连载杂志", "发行":
			m.Publisher = firstNonEmpty(m.Publisher, value)
		case "语言":
			m.Language = firstNonEmpty(m.Language, value)
		case "开始", "连载开始", "开始连载", "首发":
			serialized = append(serialized, value)
		case "发售日", "出版日期", "发行日期", "出版年":
			published = append(published, value)
		case "别名", "其他名称":
			m.Aliases = append(m.Aliases, strings.Split(value, ", ")...)
		}
	}
	m.Author = strings.Join(uniqueNonEmptyStrings(authors), ", ")
	m.Year = bangumiYear(serialized...)
	if m.Year == nil {
		m.Year = bangumiYear(s.Date, detail.Date, s.AirDate, detail.AirDate)
	}
	if m.Year == nil {
		m.Year = bangumiYear(published...)
	}
	if m.Language == "" {
		platform := strings.ToLower(detail.Platform)
		switch {
		case strings.Contains(platform, "日本"), strings.Contains(platform, "japan"):
			m.Language = "ja"
		case strings.Contains(platform, "中国"), strings.Contains(platform, "china"):
			m.Language = "zh"
		case strings.Contains(platform, "韩国"), strings.Contains(platform, "korea"):
			m.Language = "ko"
		}
	}
	platform := matchWidth(firstNonEmpty(detail.Platform, s.Platform))
	switch platform {
	case "小说", "轻小说", "novel", "light novel", "小説", "ライトノベル", "画集", "画册", "设定集", "イラスト集", "artbook":
		m.otherMedium = source == "bangumi"
	}
	tags := append(append([]bangumiTag(nil), s.Tags...), detail.Tags...)
	for _, names := range [][]string{s.MetaTags, detail.MetaTags} {
		for _, name := range names {
			tags = append(tags, bangumiTag{Name: name})
		}
	}
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].Count > tags[j].Count })
	var genres, extra []string
	for _, t := range tags {
		name := strings.TrimSpace(t.Name)
		if name == "" || bangumiYear(name) != nil || sameCredits(matchAuthor(name), matchAuthor(m.Author)) || name == m.Publisher {
			continue
		}
		switch matchWidth(name) {
		case "漫画", "日本", "中国", "韩国", "日漫", "国漫", "小说", "已完结", "完结", "连载中", "连载", "manga":
			continue
		}
		genre := TranslateGenre(name, lang)
		if _, known := genreENtoZH[strings.ToLower(name)]; known || isBangumiGenre(name) {
			genres = append(genres, genre)
		} else {
			extra = append(extra, name)
		}
	}
	genres, extra = uniqueNonEmptyStrings(genres), uniqueNonEmptyStrings(extra)
	m.Genre = strings.Join(genres[:min(8, len(genres))], ", ")
	m.ExtraTags = strings.Join(extra[:min(8, len(extra))], ", ")
	if score := s.Rating.Score; score > 0 {
		maxScore := 10.0
		m.ExternalRating, m.ExternalRatingMax, m.ExternalRatingSource = &score, &maxScore, "bangumi"
	}
	return m
}

func isBangumiGenre(name string) bool {
	key := matchWidth(name)
	switch key {
	case "搞笑", "治愈", "战斗", "热血", "青春", "轻松", "纯爱", "百合", "推理", "美食", "古风", "奇幻冒险", "恋爱喜剧", "恋爱漫画", "科幻", "少年漫画", "少女漫画", "青年漫画":
		return true
	}
	for _, translated := range genreENtoZH {
		if translated == key {
			return true
		}
	}
	return false
}

func extractInfoboxValue(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		var names []string
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if text, ok := m["v"].(string); ok {
					names = append(names, text)
				}
			}
		}
		return strings.Join(uniqueNonEmptyStrings(names), ", ")
	}
	return ""
}
