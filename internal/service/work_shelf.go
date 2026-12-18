package service

import (
	"database/sql/driver"
	"encoding/json"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/store"
	"modernc.org/sqlite"
)

// SQLite callbacks must not issue nested store queries.
func init() {
	if err := sqlite.RegisterDeterministicScalarFunction("work_shelf_matches", 7, shelfMatches); err != nil {
		panic(err)
	}
	if err := sqlite.RegisterDeterministicScalarFunction("work_shelf_reading", 6, shelfReading); err != nil {
		panic(err)
	}
}

func shelfMatches(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	search, _ := args[0].(string)
	meta, _ := args[1].(string)
	labels, _ := args[2].(string)
	headings, _ := args[3].(string)
	title, _ := args[4].(string)
	work := Work{Title: title}
	if raw, ok := args[5].(string); ok {
		var rows []struct {
			store.ComicListItem
			HasTags, HasCategories int
		}
		if err := json.Unmarshal([]byte(raw), &rows); err != nil {
			return nil, err
		}
		sources := make([]store.ComicListItem, len(rows))
		for i, row := range rows {
			sources[i] = row.ComicListItem
			if row.HasTags != 0 {
				sources[i].Tags = []store.ComicTagInfo{{}}
			}
			if row.HasCategories != 0 {
				sources[i].Categories = []store.ComicCategoryInfo{{}}
			}
		}
		if rep := chooseRepresentativeSource(sources); rep != nil {
			applyRepresentativeMetadata(&work, *rep)
			work.StoredCoverURL = rep.CoverImageURL
		}
		for _, source := range sources {
			mergeMissingMetadata(&work, source)
		}
	}
	if raw, ok := args[6].(string); ok {
		var overlay store.LogicalWork
		if err := json.Unmarshal([]byte(raw), &overlay); err != nil {
			return nil, err
		}
		applyLogicalFields(&work, overlay)
	}
	if (meta == "missing" && WorkHasMetadata(work)) || (meta == "with" && !WorkHasMetadata(work)) {
		return int64(0), nil
	}
	if search != "" {
		text := strings.ToLower(strings.Join([]string{work.Title, work.Author, work.Publisher, work.Description, work.Genre, headings}, "\n"))
		for _, term := range strings.Fields(search) {
			if !strings.Contains(labels, term) && !strings.Contains(text, term) {
				return int64(0), nil
			}
		}
	}
	return int64(1), nil
}

func shelfReading(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	field, _ := args[0].(string)
	library, _ := args[1].(string)
	units, _ := args[2].(string)
	scope, _ := args[3].(string)
	files, _ := args[4].(string)
	var sources []struct {
		store.ComicListItem
		GroupID          *string `json:"groupId"`
		ReadAt           string  `json:"readAt"`
		DriveSHA1        string  `json:"driveSHA1"`
		DriveUnavailable int     `json:"driveUnavailable"`
		DriveLayout      string  `json:"driveLayout"`
	}
	if err := json.Unmarshal([]byte(files), &sources); err != nil {
		return nil, err
	}
	var indexed []store.ShelfUnit
	if err := json.Unmarshal([]byte(units), &indexed); err != nil {
		return nil, err
	}
	works := []Work{{LibraryID: library, Units: make([]WorkUnit, len(indexed))}}
	work := &works[0]
	items := make([]store.ComicListItem, len(sources))
	byID := make(map[string]store.ComicListItem, len(sources))
	choices := map[string]string{}
	chapterPaths := make(map[string]string)
	for i, src := range sources {
		item := src.ComicListItem
		item.LibraryID = library
		item.DriveSHA1, item.DriveUnavailable = src.DriveSHA1, src.DriveUnavailable != 0
		// The persisted 115 layout already has exact chapter paths. Match by
		// the original stable unit ID, including on shelves built at custom depth.
		if src.DriveLayout != "" && src.DriveSHA1 != "" {
			root, label, standalone := splitWorkRoot(normalizeWorkPath(item.RelativePath), item.Title)
			owner := stableWorkID(library, root)
			for _, ch := range driveArchiveLayout(src.DriveLayout).Units {
				chapterPaths[ch.unitID(owner, item.ID, "")] = ch.Path
				if !standalone {
					chapterPaths[ch.unitID(owner, item.ID, label+" / ")] = ch.Path
				}
			}
		}
		item.LastReadAt = store.ShelfReadTime(src.ReadAt)
		items[i], byID[item.ID] = item, item
		work.PageCount += item.PageCount
		if src.GroupID != nil {
			choices[item.ID] = *src.GroupID
		}
	}
	for i, u := range indexed {
		pages := byID[u.ComicID].PageCount
		unit := WorkUnit{ID: u.ID, ComicID: u.ComicID, StartPage: u.Start, PageCount: pages}
		if u.Internal {
			unit.InternalPath, unit.PageCount, unit.archivePages = chapterPaths[u.ID], u.Pages, u.ArchivePages
			if unit.InternalPath == "" {
				// Never match an unresolved chapter to another file or a whole package.
				unit.InternalPath = "\x00" + u.ID
			}
			if pages <= 0 {
				work.PageCount += u.ArchivePages
			}
		}
		work.Units[i] = unit
	}
	work.ReadingStatus = aggregateWorkReadingStatus(items)
	projectReadingProgress(work, byID)
	projectCompletedUnits(work, byID)
	if raw, ok := args[5].(string); ok {
		var cursor struct {
			store.UserWorkProgress
			At string `json:"at"`
		}
		if err := json.Unmarshal([]byte(raw), &cursor); err != nil {
			return nil, err
		}
		if stamp := store.ShelfReadTime(cursor.At); stamp != nil {
			at, err := time.Parse(time.RFC3339Nano, *stamp)
			if err != nil {
				return nil, err
			}
			cursor.UpdatedAt = at
			applyWorkCursor(work, cursor.UserWorkProgress)
		}
	}
	if field == "lastReadAt" {
		if work.LastReadAt == nil {
			return nil, nil
		}
		return *work.LastReadAt, nil
	}
	applyWorkEditions(works, items, map[string]store.LibraryLayout{library: {EditionScope: scope}}, choices)
	visible := ProjectEditions(*work, "", "")
	if field == "pageCount" {
		return int64(visible.PageCount), nil
	}
	return visible.ReadingStatus, nil
}

func WorkDirectoryPath(work Work) string {
	normalize := func(s string) string {
		return strings.Trim(strings.ReplaceAll(strings.TrimSpace(s), "\\", "/"), "/")
	}
	root := normalize(work.RootPath)
	if root == "" {
		return ""
	}
	if work.Depth > 0 {
		parts := strings.Split(root, "/")
		return strings.Join(parts[:min(len(parts)-1, work.Depth-1)], "/")
	}
	if len(work.Units) == 0 || work.ManualMembership && len(work.Units) != 1 {
		return root
	}
	for _, unit := range work.Units {
		rel := normalize(unit.RelativePath)
		if rel == root && (isComicContainer(rel) || isPDF(rel)) {
			continue
		}
		if ext := path.Ext(rel); ext == "" || !strings.EqualFold(strings.TrimSuffix(rel, ext), root) {
			return root
		}
	}
	if i := strings.LastIndexByte(root, '/'); i >= 0 {
		return root[:i]
	}
	return ""
}

func workShelfEntry(work Work) store.WorkShelfEntry {
	entry := store.WorkShelfEntry{
		ID: work.ID, BaseTitle: work.Title, AddedAt: work.AddedAt, Directory: WorkDirectoryPath(work),
		ComicIDs: PhysicalComicIDs(work), Units: make([]store.ShelfUnit, 0, len(work.Units)),
	}
	var labels strings.Builder
	labels.WriteString(work.RootPath)
	paths := make(map[string]string, len(entry.ComicIDs))
	for _, unit := range work.Units {
		paths[unit.ComicID] = normalizeWorkPath(unit.RelativePath)
		labels.WriteByte('\n')
		labels.WriteString(unit.DisplayLabel)
		if unit.Title != unit.DisplayLabel {
			labels.WriteByte('\n')
			labels.WriteString(unit.Title)
		}
		if _, heading := unitTitleKey(unit.DisplayLabel); heading {
			entry.HeadingIDs = append(entry.HeadingIDs, unit.ID)
		}
		entry.Units = append(entry.Units, store.ShelfUnit{ID: unit.ID, ComicID: unit.ComicID,
			Start: unit.StartPage, Pages: unit.PageCount, Internal: unit.InternalPath != "", Supplement: unit.Supplement, ArchivePages: unit.archivePages})
	}
	// Rating, custom order and representative metadata all use source order, not chapter order.
	sort.SliceStable(entry.ComicIDs, func(i, j int) bool {
		a, b := entry.ComicIDs[i], entry.ComicIDs[j]
		if paths[a] != paths[b] {
			return naturalLess(paths[a], paths[b])
		}
		return a < b
	})
	entry.UnitText = strings.ToLower(labels.String())
	return entry
}

func WorkHasMetadata(work Work) bool {
	return strings.TrimSpace(work.MetadataSource) != "" || strings.TrimSpace(work.Author) != "" ||
		strings.TrimSpace(work.Publisher) != "" || strings.TrimSpace(work.Description) != "" ||
		strings.TrimSpace(work.Genre) != "" || work.Year != nil || work.ExternalRating != nil ||
		strings.TrimSpace(work.StoredCoverURL) != ""
}
