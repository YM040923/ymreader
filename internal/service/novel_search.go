package service

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

var (
	ErrEmptyNovelQuery   = errors.New("搜索词不能为空")
	ErrInvalidNovelQuery = errors.New("搜索词须为有效 UTF-8，最多 128 个字符、8 个词")
	ErrNotNovel          = errors.New("仅支持小说全文搜索")
	ErrNovelUnavailable  = errors.New("未找到小说文件")
	ErrNovelExtraction   = errors.New("无法提取小说章节内容")
)

type NovelSearchItem struct {
	ChapterIndex  int     `json:"chapterIndex"`
	ChapterTitle  string  `json:"chapterTitle"`
	MatchText     string  `json:"matchText"`
	MatchCount    int     `json:"matchCount"`
	PositionRatio float64 `json:"positionRatio"`
}

type NovelSearchResult struct {
	Items           []NovelSearchItem `json:"items"`
	Truncated       bool              `json:"truncated"`
	ScannedChapters int               `json:"scannedChapters"`
	TotalChapters   int               `json:"totalChapters"`
	FailedChapters  int               `json:"failedChapters"`
}

// SearchNovel uses the same chapter boundaries as the reader. The limit applies
// to matching chapters, not to the number of chapters examined.
func SearchNovel(ctx context.Context, comicID, query string, limit int) (*NovelSearchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(query) > 512 || !utf8.ValidString(query) || utf8.RuneCountInString(query) > 128 {
		return nil, ErrInvalidNovelQuery
	}
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return nil, ErrEmptyNovelQuery
	}
	if len(terms) > 8 {
		return nil, ErrInvalidNovelQuery
	}
	unique := terms[:0]
	seen := make(map[string]bool)
	for _, term := range terms {
		if !seen[term] {
			unique = append(unique, term)
			seen[term] = true
		}
	}
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 200)

	fp, _, err := FindComicFilePath(comicID)
	if err != nil {
		return nil, ErrNovelUnavailable
	}
	kind := archive.DetectType(fp)
	if !archive.IsNovelType(kind) {
		return nil, ErrNotNovel
	}
	if archive.IsEbookType(kind) {
		comic, err := store.GetComicByID(comicID)
		if err != nil || comic == nil {
			return nil, ErrNovelUnavailable
		}
		if comic.ComicType == "comic" {
			return nil, ErrNotNovel
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var reader archive.Reader
	if kind == archive.TypeTxt {
		selection, err := store.GetComicChapterRuleSelection(comicID)
		if err != nil {
			return nil, ErrNovelExtraction
		}
		if selection != nil && selection.Rule != nil && selection.RuleID != store.ChapterRuleAutoID {
			// The configured cache owns these immutable in-memory TXT readers.
			reader, err = getConfiguredTxtReader(comicID, fp, selection.RuleID, selection.Rule.Pattern)
			if err != nil {
				return nil, ErrNovelExtraction
			}
		}
	}
	if reader == nil {
		lease, err := getPooledReader(fp)
		if err != nil {
			return nil, ErrNovelExtraction
		}
		defer lease.release()
		reader = lease.reader
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Novel readers expose a flat virtual TOC. Image-mode MOBI exposes pages
	// instead of chapters; detect it without opening and parsing the book again.
	entries := reader.ListEntries()
	if len(entries) == 0 {
		return nil, ErrNovelExtraction
	}
	if (kind == archive.TypeMobi || kind == archive.TypeAzw3) && strings.HasPrefix(entries[0].Name, "page-") {
		return nil, ErrNotNovel
	}
	titles := getChapterTitles(reader, kind)
	return scanNovel(ctx, len(entries), titles, unique, limit, func(index int) (string, error) {
		return archive.NovelSearchText(reader, index)
	})
}

func scanNovel(ctx context.Context, total int, titles, terms []string, limit int, read func(int) (string, error)) (*NovelSearchResult, error) {
	result := &NovelSearchResult{Items: make([]NovelSearchItem, 0, min(total, limit)), TotalChapters: total}
	for index := 0; index < total; index++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text, err := read(index)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		result.ScannedChapters++
		if err != nil {
			result.FailedChapters++
			continue
		}
		// Keep scanning for extraction failures, but don't build discarded snippets.
		lower := strings.ToLower(text)
		first := firstNovelMatch(lower, terms)
		if first < 0 {
			continue
		}
		if len(result.Items) == limit {
			result.Truncated = true
			continue
		}
		item := novelMatchDetails(text, lower, first, terms)
		item.ChapterIndex = index
		if index < len(titles) {
			item.ChapterTitle = novelRuneRange(titles[index], 0, 512)
		}
		result.Items = append(result.Items, item)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if result.FailedChapters == total {
		return nil, ErrNovelExtraction
	}
	return result, nil
}

// All distinct terms must occur in the same chapter, in any order.
func firstNovelMatch(lower string, terms []string) int {
	first := len(lower)
	for _, term := range terms {
		pos := strings.Index(lower, term)
		if pos < 0 {
			return -1
		}
		first = min(first, pos)
	}
	return first
}

func novelMatchDetails(text, lower string, first int, terms []string) NovelSearchItem {
	count := 0
	for _, term := range terms {
		count += strings.Count(lower[first:], term)
	}
	// Lowercasing can change UTF-8 byte widths, but not the rune index.
	start := utf8.RuneCountInString(lower[:first])
	length := start + utf8.RuneCountInString(lower[first:])
	return NovelSearchItem{
		MatchText:     strings.TrimSpace(novelRuneRange(text, max(0, start-36), start+128)),
		MatchCount:    count,
		PositionRatio: float64(start) / float64(length),
	}
}

// Copy only the requested runes so results don't retain entire books.
func novelRuneRange(text string, left, right int) string {
	var part strings.Builder
	for _, ch := range text {
		if right == 0 {
			break
		}
		if left <= 0 {
			part.WriteRune(ch)
		}
		left--
		right--
	}
	return part.String()
}
