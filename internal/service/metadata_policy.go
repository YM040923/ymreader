package service

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

var (
	ErrMetadataUnchanged = errors.New("没有可写入的新字段，已保留原资料和封面")
	ErrMetadataProtected = errors.New("已跳过手工编辑、锁定或不可用的作品")
	ErrMetadataPartial   = errors.New("部分资料已保存")
	ErrNoOnlineCover     = errors.New("未找到在线封面，已保留原封面")
)

// Keep the existing warning SSE status understood by selected-item clients.
func MetadataStatus(err error) string {
	switch {
	case err == nil:
		return "success"
	case errors.Is(err, ErrMetadataPartial):
		return "warning"
	case errors.Is(err, ErrMetadataProtected), errors.Is(err, ErrMetadataUnchanged),
		errors.Is(err, ErrNoTrustedMetadata), errors.Is(err, ErrNoMetadataSources), errors.Is(err, ErrNoOnlineCover):
		return "skipped"
	default:
		return "failed"
	}
}

func MetadataOutcome(changed bool, err error) error {
	if changed && err != nil {
		return fmt.Errorf("%w：%v", ErrMetadataPartial, err)
	}
	if !changed && err == nil {
		return ErrMetadataUnchanged
	}
	return err
}

func MetadataWithDetail(err error, detail string) error {
	if err == nil || detail == "" {
		return err
	}
	return fmt.Errorf("%w；%s", err, detail)
}

// Keep the established missing-only policy: an undated but otherwise complete
// sourced work isn't queued forever. Report the actual gaps even on a no-op.
func MetadataWorkGaps(row *store.LogicalWork, skipCover bool) string {
	if row == nil {
		row = &store.LogicalWork{}
	}
	var fields []string
	if strings.TrimSpace(row.Author) == "" {
		fields = append(fields, "作者")
	}
	if row.Year == nil {
		fields = append(fields, "年份")
	}
	if strings.TrimSpace(row.Genre) == "" {
		fields = append(fields, "题材")
	}
	if strings.TrimSpace(row.Description) == "" {
		fields = append(fields, "简介")
	}
	if strings.TrimSpace(row.MetadataSource) == "" {
		fields = append(fields, "来源")
	}
	if !skipCover && CanApplyWorkCover(row, false) {
		fields = append(fields, "在线封面")
	}
	if len(fields) == 0 {
		return ""
	}
	return "仍缺：" + strings.Join(fields, "、")
}

func WorkScrapeOutcome(id string, skipCover bool, err error) error {
	if err != nil && !errors.Is(err, ErrMetadataPartial) && !errors.Is(err, ErrMetadataUnchanged) {
		return err
	}
	row, readErr := store.GetLogicalWork(id)
	if readErr != nil || row == nil {
		if err != nil {
			return err
		}
		return fmt.Errorf("%w：无法复核保存结果", ErrMetadataPartial)
	}
	if err == nil && MetadataWorkMissing(row, skipCover) {
		err = ErrMetadataPartial
	}
	return MetadataWithDetail(err, MetadataWorkGaps(row, skipCover))
}

func ManualMetadata(source string) bool {
	return strings.EqualFold(strings.TrimSpace(source), "manual")
}

func scrapeWorkSnapshot(work Work) *store.LogicalWork {
	return &store.LogicalWork{
		MetadataSource: work.MetadataSource, CoverLocked: work.CoverLocked,
		CoverURL: work.StoredCoverURL, CoverComicID: work.CoverComicID, Author: work.Author,
		Description: work.Description, Genre: work.Genre, Year: work.Year,
	}
}

func MetadataWorkProtected(row *store.LogicalWork) bool {
	return row != nil && (row.MetadataLocked || ManualMetadata(row.MetadataSource) || row.MissingSince != nil)
}

func CanApplyWorkCover(row *store.LogicalWork, overwrite bool) bool {
	if row == nil || row.CoverLocked || row.CoverPage != nil || MetadataWorkProtected(row) {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(row.CoverSource)) {
	case "manual", "uploaded", "upload", "page":
		return false
	}
	// Automatic file references are fallbacks. A user-selected file sets CoverLocked.
	return overwrite || strings.TrimSpace(row.CoverURL) == ""
}

func MetadataWorkMissing(row *store.LogicalWork, skipCover bool) bool {
	if row == nil {
		return true
	}
	if MetadataWorkProtected(row) {
		return false
	}
	missingText := strings.TrimSpace(row.Author) == "" || strings.TrimSpace(row.Description) == "" ||
		strings.TrimSpace(row.Genre) == "" || (strings.TrimSpace(row.MetadataSource) == "" && row.Year == nil)
	return missingText || !skipCover && CanApplyWorkCover(row, false)
}

func MetadataTagNames(meta ComicMetadata) []string {
	names := strings.FieldsFunc(meta.Genre+","+meta.ExtraTags, func(r rune) bool {
		return r == ',' || r == '，' || r == '、' || r == ';' || r == '；' || r == '\n'
	})
	return uniqueNonEmptyStrings(names)
}

func NewComicTags(comic *store.ComicListItem, names []string) []string {
	seen := make(map[string]bool, len(comic.Tags))
	for _, tag := range comic.Tags {
		seen[tag.Name] = true
	}
	var add []string
	for _, name := range names {
		if !seen[name] {
			add = append(add, name)
		}
	}
	return add
}

func SameMetadataTags(tags []store.Tag, names []string) bool {
	if len(tags) != len(names) {
		return false
	}
	seen := make(map[string]bool, len(tags))
	for _, tag := range tags {
		seen[tag.Name] = true
	}
	for _, name := range names {
		if !seen[name] {
			return false
		}
	}
	return true
}

func ApplyComicTags(row *store.ComicListItem, names []string, replace bool) (bool, error) {
	if len(names) == 0 {
		return false, nil
	}
	added := NewComicTags(row, names)
	if replace && (len(added) > 0 || len(names) != len(row.Tags)) {
		err := store.ReplaceWorkTags("", []string{row.ID}, names)
		return err == nil, err
	}
	if len(added) == 0 {
		return false, nil
	}
	err := store.AddTagsToComic(row.ID, added)
	return err == nil, err
}

func AddMetadataWorkTags(id string, names []string) (bool, error) {
	if len(names) == 0 {
		return false, nil
	}
	tags, err := store.GetLogicalWorkTags(id)
	if err != nil {
		return false, err
	}
	seen := make(map[string]bool, len(tags))
	for _, tag := range tags {
		seen[tag.Name] = true
	}
	var add []string
	for _, name := range names {
		if !seen[name] {
			add = append(add, name)
		}
	}
	if len(add) == 0 {
		return false, nil
	}
	err = store.AddLogicalWorkAndComicTags([]string{id}, nil, add)
	return err == nil, err
}

// Filter before any write, including provenance and rating timestamps. The same
// selection is also used when synchronizing to volumes.
func SelectedMetadata(meta ComicMetadata, fields map[string]bool) ComicMetadata {
	if fields == nil {
		return meta
	}
	out := ComicMetadata{Source: meta.Source}
	if fields["title"] {
		out.Title = meta.Title
	}
	if fields["author"] {
		out.Author = meta.Author
	}
	if fields["description"] {
		out.Description = meta.Description
	}
	if fields["genre"] {
		out.Genre = meta.Genre
	}
	if fields["publisher"] {
		out.Publisher = meta.Publisher
	}
	if fields["language"] {
		out.Language = meta.Language
	}
	if fields["year"] {
		out.Year = meta.Year
	}
	if fields["rating"] {
		out.ExternalRating = meta.ExternalRating
		out.ExternalRatingSource = meta.ExternalRatingSource
		out.ExternalRatingMax = meta.ExternalRatingMax
		out.ExternalRatingUpdatedAt = meta.ExternalRatingUpdatedAt
	}
	if fields["cover"] {
		out.CoverURL = meta.CoverURL
	}
	return out
}

func changedString(current, incoming string, overwrite bool) *string {
	current, incoming = strings.TrimSpace(current), strings.TrimSpace(incoming)
	if incoming == "" || current == incoming || current != "" && !overwrite {
		return nil
	}
	return &incoming
}

func changedYear(current, incoming *int, overwrite bool) bool {
	return incoming != nil && (current == nil || overwrite && *incoming != *current)
}

func changedRating(current *float64, source string, max float64, meta ComicMetadata, overwrite bool) bool {
	return meta.ExternalRating != nil && (current == nil || overwrite && (*current != *meta.ExternalRating ||
		source != meta.ExternalRatingSource || meta.ExternalRatingMax != nil && max != *meta.ExternalRatingMax))
}

func (m ComicMetadata) hasText() bool {
	return firstNonEmpty(m.Title, m.Author, m.Description, m.Publisher, m.Language, m.Genre) != "" || m.Year != nil
}

func (m ComicMetadata) ManualReplacementAllowed() bool {
	for _, source := range defaultMetadataSources() {
		if source.ID == m.Source {
			return true
		}
	}
	return m.Source == "googlebooks" || m.Source == "bangumi_novel" || m.Source == "anilist_novel"
}

func WorkMetadataUpdate(row *store.LogicalWork, meta ComicMetadata, overwrite bool) (store.LogicalWorkMetadataUpdate, bool) {
	overwrite = overwrite && row.MissingSince == nil && meta.ManualReplacementAllowed()
	update := store.LogicalWorkMetadataUpdate{
		Title:       changedString(row.Title, meta.Title, overwrite),
		Author:      changedString(row.Author, meta.Author, overwrite),
		Description: changedString(row.Description, meta.Description, overwrite),
		Publisher:   changedString(row.Publisher, meta.Publisher, overwrite),
		Language:    changedString(row.Language, meta.Language, overwrite),
		Genre:       changedString(row.Genre, meta.Genre, overwrite),
	}
	if changedYear(row.Year, meta.Year, overwrite) {
		update.Year = meta.Year
	}
	var max float64
	if row.ExternalRatingMax != nil {
		max = *row.ExternalRatingMax
	}
	if changedRating(row.ExternalRating, row.ExternalRatingSource, max, meta, overwrite) {
		update.ExternalRating = meta.ExternalRating
		update.ExternalRatingMax = meta.ExternalRatingMax
		update.ExternalRatingSource = &meta.ExternalRatingSource
		now := time.Now().UTC()
		update.ExternalRatingUpdatedAt = &now
	}
	changed := update != (store.LogicalWorkMetadataUpdate{})
	if changed && !MetadataWorkProtected(row) || overwrite && meta.hasText() {
		update.MetadataSource = changedString(row.MetadataSource, meta.Source, overwrite)
	}
	return update, changed || update.MetadataSource != nil
}

func ComicMetadataUpdates(row *store.ComicListItem, meta ComicMetadata, overwrite bool) map[string]interface{} {
	updates := make(map[string]interface{})
	if ManualMetadata(row.MetadataSource) && !overwrite {
		return updates
	}
	put := func(field, current, incoming string) {
		if value := changedString(current, incoming, overwrite); value != nil {
			updates[field] = *value
		}
	}
	put("title", row.Title, meta.Title)
	put("author", row.Author, meta.Author)
	put("publisher", row.Publisher, meta.Publisher)
	put("description", row.Description, meta.Description)
	put("language", row.Language, meta.Language)
	put("genre", row.Genre, meta.Genre)
	if changedYear(row.Year, meta.Year, overwrite) {
		updates["year"] = *meta.Year
	}
	if changedRating(row.ExternalRating, row.ExternalRatingSource, row.ExternalRatingMax, meta, overwrite) {
		for k, v := range BuildRatingUpdates(meta) {
			updates[k] = v
		}
	}
	return updates
}
