package service

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/store"
	"github.com/nowen-reader/nowen-reader/internal/workmodel"
)

var ErrInvalidLayout = errors.New("无效的书库规则，或当前结构存在冲突")

type FolderRule struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

type FolderInfo struct {
	FolderRule
	Files  int    `json:"files"`
	Reason string `json:"reason"`
}

func LibraryFolders(id string, layout store.LibraryLayout) ([]FolderInfo, error) {
	files, _, _, err := store.ListShelfFiles(store.ShelfFileQuery{Libraries: []string{id}, Kind: "comic", SortBy: "path"})
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, workmodel.NormalizePath(f.RelativePath))
	}
	plan := workmodel.PlanFolders(paths, layout.Depth, layout.FolderRules)
	counts := map[string]int{}
	reasons := map[string]string{}
	for _, rel := range paths {
		for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
			counts[dir]++
			if dir == path.Dir(rel) {
				reason := plan[rel].Reason
				if prior := reasons[dir]; prior != "" && prior != reason {
					reason = "综合目录结构与章节命名"
				}
				reasons[dir] = reason
			}
		}
	}
	out := make([]FolderInfo, 0, len(counts))
	for dir, count := range counts {
		mode := firstNonEmpty(layout.FolderRules[dir], "auto")
		out = append(out, FolderInfo{FolderRule{dir, mode}, count, firstNonEmpty(reasons[dir], "包含下级目录")})
	}
	sort.Slice(out, func(i, j int) bool { return naturalLess(out[i].Path, out[j].Path) })
	return out, nil
}

type LayoutRequest struct {
	store.LibraryLayout
	Folder          *FolderRule `json:"folder,omitempty"`
	SnapshotID      string      `json:"snapshotId"`
	Token           string      `json:"token"`
	ConfirmMetadata bool        `json:"confirmMetadata"`
}

type layoutExample struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type LayoutMetadataChange struct {
	WorkID         string   `json:"workId"`
	RootPath       string   `json:"rootPath"`
	Title          string   `json:"title"`
	Fields         []string `json:"fields"`
	Edited         bool     `json:"edited"`
	MetadataLocked bool     `json:"metadataLocked"`
	CoverLocked    bool     `json:"coverLocked"`
}

type LayoutPreview struct {
	store.LibraryLayout
	Folder          *FolderRule            `json:"folder,omitempty"`
	Token           string                 `json:"token"`
	BeforeCount     int                    `json:"beforeCount"`
	AfterCount      int                    `json:"afterCount"`
	FileCount       int                    `json:"fileCount"`
	ChangedFiles    int                    `json:"changedFiles"`
	Conflicts       []string               `json:"conflicts"`
	Examples        []layoutExample        `json:"examples"`
	MetadataChanges []LayoutMetadataChange `json:"metadataChanges"`
}

func ChangeLibraryLayout(id string, request LayoutRequest, apply bool) (*LayoutPreview, error) {
	if apply {
		if !tryBeginLibraryOperation(id) {
			return nil, store.ErrLayoutChanged
		}
		defer endLibraryOperation(id)
	}
	revision, err := store.LayoutRevision()
	if err != nil {
		return nil, err
	}
	lib, err := store.GetLibraryByID(id)
	if err != nil {
		return nil, err
	}
	if lib == nil {
		return nil, sql.ErrNoRows
	}
	layouts, err := store.LibraryLayouts()
	if err != nil {
		return nil, err
	}
	before := layouts[id]
	if before.EditionScope == "" {
		before.EditionScope = "directory"
	}
	if request.FolderRules != nil || request.Folder != nil && (request.SnapshotID != "" || lib.Type == "novel") {
		return nil, ErrInvalidLayout
	}
	request.FolderRules = maps.Clone(before.FolderRules)
	var restore store.LayoutArchive
	if request.SnapshotID != "" {
		restore, err = store.ReadLayoutSnapshot(id, request.SnapshotID)
		if err != nil {
			return nil, err
		}
		request.LibraryLayout = restore.LibraryLayout
	}
	if !request.Valid() || (lib.Type == "novel" && request.Depth != 0) {
		return nil, ErrInvalidLayout
	}
	if (request.Folder != nil || store.IsDrive115Library(id)) && (before.Depth != request.Depth || before.EditionScope != request.EditionScope) {
		return nil, ErrInvalidLayout
	}
	files, _, _, err := store.ListShelfFiles(store.ShelfFileQuery{Libraries: []string{id}, SortBy: "path"})
	if err != nil {
		return nil, err
	}
	if rule := request.Folder; rule != nil {
		if rule.Path == "" || workmodel.NormalizePath(rule.Path) != rule.Path || strings.ContainsRune(rule.Path, 0) {
			return nil, ErrInvalidLayout
		}
		found := false
		for _, file := range files {
			if file.Type == "comic" && strings.HasPrefix(workmodel.NormalizePath(file.RelativePath), rule.Path+"/") {
				found = true
				break
			}
		}
		if !found {
			return nil, store.ErrLayoutChanged
		}
		switch rule.Mode {
		case "auto":
			delete(request.FolderRules, rule.Path)
		case "single", "separate":
			if request.FolderRules == nil {
				request.FolderRules = make(map[string]string)
			}
			request.FolderRules[rule.Path] = rule.Mode
		default:
			return nil, ErrInvalidLayout
		}
	}
	preview := &LayoutPreview{
		LibraryLayout: request.LibraryLayout, Folder: request.Folder,
		Conflicts: []string{}, Examples: []layoutExample{}, MetadataChanges: []LayoutMetadataChange{},
	}
	manual, err := store.GetWorkMemberships([]string{id}, true)
	if err != nil {
		return nil, err
	}
	change := store.LayoutChange{Revision: revision, After: request.LibraryLayout, Metadata: map[string]store.LayoutMetadata{},
		Before: store.LayoutArchive{LibraryLayout: before, LibraryID: id, Manual: manual, Paths: map[string]string{}},
	}
	for _, f := range files {
		change.Before.Paths[f.ID] = f.RelativePath
	}
	preview.FileCount = len(files)
	if lib.Type == "novel" {
		change.Before.Owners = novelOwners(files, before)
		change.Owners = novelOwners(files, request.LibraryLayout)
		preview.compare(files, &change, nil)
	} else if err := preview.planWorks(files, &change, restore); err != nil {
		return nil, err
	}
	change.Count = preview.BeforeCount
	// Bind confirmation to the actual restore inputs, not WorkRevision (reading heartbeats).
	digest := sha256.New()
	encoder := json.NewEncoder(digest)
	if err := encoder.Encode(change.Before); err != nil {
		return nil, err
	}
	if err := encoder.Encode([]any{lib.Type, lib.RootPaths, change.After, request.SnapshotID}); err != nil {
		return nil, err
	}
	for _, file := range files {
		if err := encoder.Encode([]any{file.ID, file.Filename, file.Title, file.Type, file.Author, file.GroupID, file.PageCount, file.FileSize}); err != nil {
			return nil, err
		}
	}
	if request.SnapshotID != "" {
		// A previously grouped-away work can still have an editable LogicalWork row.
		// Check those targets too, without adding them to the active shelf's backup.
		var ids []string
		for target := range change.Metadata {
			if _, active := change.Before.Works[target]; !active {
				ids = append(ids, target)
			}
		}
		extra, err := store.LoadLayoutMetadata(ids)
		if err != nil {
			return nil, err
		}
		preview.compareMetadata(&change, extra)
		if err := encoder.Encode([]any{extra, change.Metadata, change.Owners}); err != nil {
			return nil, err
		}
	}
	preview.Token = fmt.Sprintf("%x", digest.Sum(nil))
	if apply {
		if request.Token != preview.Token {
			return nil, store.ErrLayoutChanged
		}
		if len(preview.MetadataChanges) > 0 && !request.ConfirmMetadata {
			return nil, fmt.Errorf("请先确认覆盖当前作品资料：%w", ErrInvalidLayout)
		}
		if len(preview.Conflicts) != 0 || (before.SameGrouping(request.LibraryLayout) && before.EditionScope == request.EditionScope && request.SnapshotID == "") {
			return nil, ErrInvalidLayout
		}
		return preview, store.CommitLibraryLayout(change)
	}
	return preview, nil
}

func novelOwners(files []store.ShelfFile, layout store.LibraryLayout) map[string]string {
	layouts := map[string]store.LibraryLayout{}
	if len(files) > 0 {
		layouts[files[0].LibraryID] = layout
	}
	keys := store.ShelfEditionKeys(files, layouts)
	owners := map[string]string{}
	first := map[string]string{}
	for _, file := range files {
		key := keys[file.ID]
		if key == "" {
			owners[file.ID] = file.ID
			continue
		}
		if first[key] == "" {
			first[key] = file.ID
		}
		owners[file.ID] = first[key]
	}
	return owners
}

func (p *LayoutPreview) compare(files []store.ShelfFile, change *store.LayoutChange, names map[string]string) {
	oldSet, newSet := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		old, next := change.Before.Owners[f.ID], change.Owners[f.ID]
		if old != "" {
			oldSet[old] = true
		}
		if next != "" {
			newSet[next] = true
		}
		if old != next {
			p.ChangedFiles++
			if len(p.Examples) < 12 {
				p.Examples = append(p.Examples, layoutExample{f.RelativePath, firstNonEmpty(names[old], change.Before.Paths[old]), firstNonEmpty(names[next], change.Before.Paths[next])})
			}
		}
	}
	p.BeforeCount, p.AfterCount = len(oldSet), len(newSet)
}

func (p *LayoutPreview) planWorks(files []store.ShelfFile, change *store.LayoutChange, restore store.LayoutArchive) error {
	old := &change.Before
	items := make([]store.ComicListItem, 0, len(files))
	for _, file := range files {
		if file.Type == "comic" {
			items = append(items, store.ComicListItem{ID: file.ID, Filename: file.Filename, RelativePath: file.RelativePath, LibraryID: file.LibraryID, Title: file.Title, AddedAt: file.AddedAt, PageCount: file.PageCount})
		}
	}
	if store.IsDrive115Library(old.LibraryID) {
		if err := store.LoadDrive115Layouts(items); err != nil {
			return err
		}
	}
	names := make(map[string]string)
	baseTitles := make(map[string]string)
	owners := func(layout store.LibraryLayout, target bool) map[string]string {
		result := make(map[string]string, len(items))
		works := BuildWorksFromComicList(items, WorkBuildOptions{ProbeInternalArchive: target && !old.SameGrouping(layout), Layouts: map[string]store.LibraryLayout{old.LibraryID: layout}})
		for _, work := range works {
			ids := PhysicalComicIDs(work)
			names[work.ID] = work.RootPath
			if !target {
				baseTitles[work.ID] = work.Title
			}
			for _, id := range ids {
				result[id] = work.ID
			}
			if target {
				change.Seeds = append(change.Seeds, store.LogicalWorkSeed{ID: work.ID, LibraryID: work.LibraryID, RootPath: work.RootPath, Title: work.Title, CoverComicID: work.CoverComicID})
				change.Entries = append(change.Entries, workShelfEntry(work))
			}
		}
		return result
	}
	old.Owners = owners(old.LibraryLayout, false)
	change.Owners = owners(change.After, true)
	locked := map[string]bool{}
	for id, target := range old.Manual {
		locked[old.Owners[id]], locked[target] = true, true
	}
	seenConflicts := map[string]bool{}
	conflict := func(key, msg string) {
		if !seenConflicts[key] {
			p.Conflicts = append(p.Conflicts, msg)
			seenConflicts[key] = true
		}
	}
	bounds := map[string]string{}
	for _, file := range files {
		id := file.ID
		from, to := old.Owners[id], change.Owners[id]
		if file.Type == "comic" && (from == "" || to == "") {
			conflict(id, "文件路径无效："+file.RelativePath)
		}
		if from != to && (locked[from] || locked[to]) {
			conflict(from, "手动分组涉及「"+names[from]+"」，请先确认原分组")
		}
		if manual := old.Manual[id]; manual != "" {
			old.Owners[id], change.Owners[id] = manual, manual
		}
		if restore.LibraryID != "" && restore.Paths[id] != "" && restore.Manual[id] != old.Manual[id] {
			conflict(id, "快照后手工归属已改变："+file.RelativePath)
		}
		if group := file.GroupID.String; group != "" && file.Type == "comic" {
			if prev := bounds[group]; prev != "" && prev != change.Owners[id] {
				conflict(group, "手动绑定的版本将分属不同作品："+file.RelativePath)
			}
			bounds[group] = change.Owners[id]
		}
	}
	p.compare(files, change, names)
	origins := map[string]map[string]bool{}
	oldIDs := make([]string, 0, p.BeforeCount)
	seen := map[string]bool{}
	for id, from := range old.Owners {
		to := change.Owners[id]
		if !seen[from] {
			seen[from] = true
			oldIDs = append(oldIDs, from)
		}
		if origins[to] == nil {
			origins[to] = map[string]bool{}
		}
		origins[to][from] = true
	}
	var err error
	old.Works, err = store.LoadLayoutMetadata(oldIDs)
	if err != nil {
		return err
	}
	for _, seed := range change.Seeds {
		to := seed.ID
		if saved, ok := restore.Works[to]; ok {
			change.Metadata[to] = saved
			continue
		}
		if old.SameGrouping(change.After) {
			continue
		}
		var candidates []string
		for from := range origins[to] {
			if _, ok := old.Works[from]; ok {
				candidates = append(candidates, from)
			}
		}
		sort.Strings(candidates)
		var selected string
		var tags []store.Tag
		var categories []store.ComicCategoryInfo
		for _, from := range candidates {
			meta := old.Works[from]
			tags = append(tags, meta.Tags...)
			categories = append(categories, meta.Categories...)
			w := meta.Work
			if w.MetadataLocked || w.CoverLocked || w.MetadataSource != "" || (strings.TrimSpace(w.Title) != baseTitles[from] && w.Title != workTitle(w.RootPath, "")) || w.Author != "" || w.Description != "" {
				if selected != "" && selected != from {
					conflict(to, "「"+seed.RootPath+"」将合并多份已编辑的作品资料，请先处理冲突")
				}
				selected = from
			}
		}
		if len(candidates) == 0 || (len(candidates) == 1 && candidates[0] == to) {
			continue
		}
		if selected == "" {
			selected = candidates[0]
		}
		meta := old.Works[selected]
		if meta.Work.Title == workTitle(meta.Work.RootPath, "") || len(candidates) > 1 && !meta.Work.MetadataLocked && meta.Work.MetadataSource == "" {
			meta.Work.Title = seed.Title
			meta.Work.SortTitle = store.BuildTitleSortKey(seed.Title)
		}
		meta.Tags, meta.Categories = tags, categories
		change.Metadata[to] = meta
	}
	// Match saveLayoutMetadata for both archived works and regrouping fallbacks.
	for id, meta := range change.Metadata {
		if cover := meta.Work.CoverComicID; cover != "" && change.Owners[cover] != id {
			meta.Work.CoverComicID, meta.Work.CoverPage = "", nil
			change.Metadata[id] = meta
		}
	}
	return nil
}

func (p *LayoutPreview) compareMetadata(change *store.LayoutChange, extra map[string]store.LayoutMetadata) {
	for _, seed := range change.Seeds {
		next, writes := change.Metadata[seed.ID]
		if !writes {
			continue
		}
		current, exists := change.Before.Works[seed.ID]
		if !exists {
			current, exists = extra[seed.ID]
		}
		if !exists || current.Work.LibraryID != change.Before.LibraryID {
			continue // No existing work in this library to overwrite.
		}
		fields := layoutMetadataFields(current, next)
		if len(fields) == 0 {
			continue
		}
		w := current.Work
		edited := w.MetadataSource != "" || (strings.TrimSpace(w.Title) != seed.Title && w.Title != workTitle(w.RootPath, "")) ||
			w.Author != "" || w.Publisher != "" || w.Year != nil || w.Description != "" || w.Language != "" || w.Genre != "" || w.Status != "" ||
			w.CoverURL != "" || w.CoverPage != nil || (w.CoverSource != "" && w.CoverSource != "comic" && w.CoverSource != "auto") ||
			len(current.Tags) > 0 || len(current.Categories) > 0
		p.MetadataChanges = append(p.MetadataChanges, LayoutMetadataChange{
			WorkID: seed.ID, RootPath: seed.RootPath, Title: w.Title, Fields: fields,
			Edited: edited, MetadataLocked: w.MetadataLocked, CoverLocked: w.CoverLocked,
		})
	}
	sort.Slice(p.MetadataChanges, func(i, j int) bool {
		a, b := p.MetadataChanges[i], p.MetadataChanges[j]
		riskA, riskB := a.Edited || a.MetadataLocked || a.CoverLocked, b.Edited || b.MetadataLocked || b.CoverLocked
		if riskA != riskB {
			return riskA
		}
		return naturalLess(a.RootPath, b.RootPath)
	})
}

func sameLayoutNumber[T int | float64](a, b *T) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

func sameLayoutTime(a, b *time.Time) bool {
	return a == b || (a != nil && b != nil && a.Equal(*b))
}

// saveLayoutMetadata replaces associations by name/slug, ignoring order, IDs and duplicates.
func layoutLinkKeys[T any](items []T, key func(T) string) map[string]bool {
	keys := make(map[string]bool, len(items))
	for _, item := range items {
		keys[key(item)] = true
	}
	return keys
}

func layoutMetadataFields(before, after store.LayoutMetadata) []string {
	a, b := before.Work, after.Work
	var fields []string
	add := func(field string, changed bool) {
		if changed {
			fields = append(fields, field)
		}
	}
	add("title", a.Title != b.Title)
	add("sortTitle", a.SortTitle != b.SortTitle)
	add("author", a.Author != b.Author)
	add("publisher", a.Publisher != b.Publisher)
	add("year", !sameLayoutNumber(a.Year, b.Year))
	add("description", a.Description != b.Description)
	add("language", a.Language != b.Language)
	add("genre", a.Genre != b.Genre)
	add("status", a.Status != b.Status)
	add("metadataSource", a.MetadataSource != b.MetadataSource)
	add("metadataLocked", a.MetadataLocked != b.MetadataLocked)
	add("externalRating", !sameLayoutNumber(a.ExternalRating, b.ExternalRating))
	add("externalRatingMax", !sameLayoutNumber(a.ExternalRatingMax, b.ExternalRatingMax))
	add("externalRatingSource", a.ExternalRatingSource != b.ExternalRatingSource)
	add("externalRatingUpdatedAt", !sameLayoutTime(a.ExternalRatingUpdatedAt, b.ExternalRatingUpdatedAt))
	add("coverSource", a.CoverSource != b.CoverSource)
	add("coverComicId", a.CoverComicID != b.CoverComicID)
	add("coverPage", !sameLayoutNumber(a.CoverPage, b.CoverPage))
	add("coverUrl", a.CoverURL != b.CoverURL)
	add("coverAspectRatio", a.CoverAspectRatio != b.CoverAspectRatio)
	add("coverLocked", a.CoverLocked != b.CoverLocked)
	add("scrapeStatus", a.ScrapeStatus != b.ScrapeStatus)
	add("lastScrapedAt", !sameLayoutTime(a.LastScrapedAt, b.LastScrapedAt))
	add("scrapeError", a.ScrapeError != b.ScrapeError)
	tagName := func(t store.Tag) string { return t.Name }
	categorySlug := func(c store.ComicCategoryInfo) string { return c.Slug }
	add("tags", !maps.Equal(layoutLinkKeys(before.Tags, tagName), layoutLinkKeys(after.Tags, tagName)))
	add("categories", !maps.Equal(layoutLinkKeys(before.Categories, categorySlug), layoutLinkKeys(after.Categories, categorySlug)))
	return fields
}
