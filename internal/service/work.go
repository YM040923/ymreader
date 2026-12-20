package service

import (
	"crypto/sha1"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
	"github.com/nowen-reader/nowen-reader/internal/workmodel"
)

// Work is the logical manga/book shown to clients. Physical Comic rows are
// implementation details and become one or more Units under a Work.
type Work struct {
	ID                    string                    `json:"id"`
	LibraryID             string                    `json:"libraryId"`
	Title                 string                    `json:"title"`
	RootPath              string                    `json:"rootPath"`
	SeriesID              string                    `json:"seriesId,omitempty"`
	MetadataHostType      string                    `json:"metadataHostType"`
	MetadataHostID        string                    `json:"metadataHostId"`
	RepresentativeComicID string                    `json:"representativeComicId"`
	CoverComicID          string                    `json:"coverComicId"`
	CoverURL              string                    `json:"coverUrl,omitempty"`
	CoverAspectRatio      float64                   `json:"coverAspectRatio"`
	FileCount             int                       `json:"fileCount"`
	Formats               []string                  `json:"formats,omitempty"`
	Depth                 int                       `json:"-"`
	ItemCount             int                       `json:"itemCount"`
	CompletedItemCount    int                       `json:"completedItemCount"`
	PageCount             int                       `json:"pageCount"`
	FileSize              int64                     `json:"fileSize"`
	TotalReadTime         int                       `json:"totalReadTime"`
	AddedAt               string                    `json:"addedAt"`
	UpdatedAt             string                    `json:"updatedAt"`
	SortOrder             int                       `json:"sortOrder"`
	Author                string                    `json:"author"`
	Publisher             string                    `json:"publisher"`
	Year                  *int                      `json:"year"`
	Description           string                    `json:"description"`
	Language              string                    `json:"language"`
	Genre                 string                    `json:"genre"`
	Status                string                    `json:"status"`
	MetadataSource        string                    `json:"metadataSource"`
	ExternalRating        *float64                  `json:"externalRating,omitempty"`
	ExternalRatingMax     *float64                  `json:"externalRatingMax,omitempty"`
	ExternalRatingSource  string                    `json:"externalRatingSource,omitempty"`
	Tags                  []store.ComicTagInfo      `json:"tags"`
	Categories            []store.ComicCategoryInfo `json:"categories"`
	IsFavorite            bool                      `json:"isFavorite"`
	Rating                *int                      `json:"rating"`
	ReadingStatus         string                    `json:"readingStatus"`
	ManualMembership      bool                      `json:"manualMembership,omitempty"`
	LastReadAt            *string                   `json:"lastReadAt,omitempty"`
	ContinueComicID       string                    `json:"continueComicId,omitempty"`
	ContinuePage          int                       `json:"continuePage"`
	ContinueUnitID        string                    `json:"continueUnitId,omitempty"`
	Units                 []WorkUnit                `json:"units,omitempty"`
	StoredCoverURL        string                    `json:"-"`
	CoverLocked           bool                      `json:"-"`
}

// WorkUnit is a readable volume/chapter/section. StartPage is the absolute
// page offset in the physical Comic. LastReadPage is relative to this Unit.
type WorkUnit struct {
	ID               string     `json:"id"`
	WorkID           string     `json:"workId"`
	ComicID          string     `json:"comicId"`
	Title            string     `json:"title"`
	DisplayLabel     string     `json:"displayLabel"`
	Supplement       bool       `json:"supplement"`
	RelativePath     string     `json:"relativePath,omitempty"`
	InternalPath     string     `json:"internalPath,omitempty"`
	Format           string     `json:"format,omitempty"`
	FileSize         int64      `json:"fileSize"`
	EditionMode      string     `json:"editionMode,omitempty"`
	Editions         []WorkUnit `json:"editions,omitempty"`
	Copies           int        `json:"copies,omitempty"`
	driveEdition     *driveEdition
	editionKey       string
	archivePages     int
	StartPage        int     `json:"startPage"`
	PageCount        int     `json:"pageCount"`
	CoverPage        int     `json:"coverPage"`
	SortIndex        int     `json:"sortIndex"`
	CoverURL         string  `json:"coverUrl,omitempty"`
	CoverAspectRatio float64 `json:"coverAspectRatio"`
	LastReadPage     int     `json:"lastReadPage"`
	LastReadAt       *string `json:"lastReadAt,omitempty"`
	ReadingStatus    string  `json:"readingStatus,omitempty"`
	FileFavorite     bool    `json:"-"`
	FileRating       *int    `json:"-"`
	FileReadTime     int     `json:"-"`
}

type WorkBuildOptions struct {
	Placements           map[string]map[string]workmodel.Placement
	Layouts              map[string]store.LibraryLayout
	ProbeInternalArchive bool
	ResolveComicPath     func(store.ComicListItem) (string, bool)
}

type workAccumulator struct {
	work       *Work
	sources    map[string]store.ComicListItem
	standalone map[string]bool
}

func BuildLibraryWorks(items []store.ComicListItem, opts WorkBuildOptions) ([]Work, error) {
	layouts := opts.Layouts
	if layouts == nil {
		var err error
		layouts, err = store.LibraryLayouts()
		if err != nil {
			return nil, err
		}
		opts.Layouts = layouts
	}
	if opts.Placements == nil {
		opts.Placements = make(map[string]map[string]workmodel.Placement)
		for _, item := range items {
			if _, found := opts.Placements[item.LibraryID]; found {
				continue
			}
			plan, err := store.LibraryFolderPlan(item.LibraryID, layouts[item.LibraryID])
			if err != nil {
				return nil, err
			}
			opts.Placements[item.LibraryID] = plan
		}
	}
	return BuildWorksFromComicList(items, opts), nil
}

// BuildWorksFromComicList converts every supported physical layout into the
// same Work -> Unit -> Page model.
func BuildWorksFromComicList(items []store.ComicListItem, opts WorkBuildOptions) []Work {
	if opts.ProbeInternalArchive && opts.ResolveComicPath == nil {
		opts.ResolveComicPath = workPathResolver()
	}
	sortedItems := append([]store.ComicListItem(nil), items...)
	sort.SliceStable(sortedItems, func(i, j int) bool {
		if sortedItems[i].LibraryID != sortedItems[j].LibraryID {
			return sortedItems[i].LibraryID < sortedItems[j].LibraryID
		}
		left := normalizeWorkPath(firstNonEmpty(sortedItems[i].RelativePath, sortedItems[i].Filename))
		right := normalizeWorkPath(firstNonEmpty(sortedItems[j].RelativePath, sortedItems[j].Filename))
		if left != right {
			return naturalLess(left, right)
		}
		return sortedItems[i].ID < sortedItems[j].ID
	})

	if opts.Placements == nil {
		paths := make(map[string][]string)
		for _, item := range sortedItems {
			rel := normalizeWorkPath(firstNonEmpty(item.RelativePath, item.Filename))
			if rel != "" {
				paths[item.LibraryID] = append(paths[item.LibraryID], rel)
			}
		}
		opts.Placements = make(map[string]map[string]workmodel.Placement, len(paths))
		for id, names := range paths {
			layout := opts.Layouts[id]
			opts.Placements[id] = workmodel.PlanFolders(names, layout.Depth, layout.FolderRules)
		}
	}
	byKey := make(map[string]*workAccumulator)
	keys := make([]string, 0)
	for _, item := range sortedItems {
		rel := normalizeWorkPath(firstNonEmpty(item.RelativePath, item.Filename))
		if rel == "" {
			continue
		}
		depth := opts.Layouts[item.LibraryID].Depth
		originalRoot, originalLabel, originalFile := splitWorkRoot(rel, item.Title)
		p, ok := opts.Placements[item.LibraryID][rel]
		if !ok {
			p = workmodel.PlanFolders([]string{rel}, depth, opts.Layouts[item.LibraryID].FolderRules)[rel]
		}
		root, itemLabel, standaloneFile := p.Root, p.Label, p.Standalone
		if depth == 0 && root == originalRoot && !config.IsSupportedArchive(rel) && !strings.Contains(rel, "/") {
			itemLabel = originalLabel
		}
		if root == "" {
			continue
		}
		key := item.LibraryID + "\x00" + root
		acc := byKey[key]
		if acc == nil {
			workID := stableWorkID(item.LibraryID, root)
			acc = &workAccumulator{
				work: &Work{
					ID:         workID,
					LibraryID:  item.LibraryID,
					Title:      workTitle(root, item.Title),
					RootPath:   root,
					Tags:       []store.ComicTagInfo{},
					Categories: []store.ComicCategoryInfo{},
					Units:      []WorkUnit{},
				},
				sources:    make(map[string]store.ComicListItem),
				standalone: make(map[string]bool),
			}
			byKey[key] = acc
			keys = append(keys, key)
		}
		if root == rel && standaloneFile && config.IsSupportedArchive(root) {
			acc.work.Title = strings.TrimSuffix(path.Base(root), path.Ext(root))
		}
		acc.work.Depth = depth
		acc.sources[item.ID] = item
		acc.standalone[item.ID] = standaloneFile
		// Keep the pre-inference unit ID even when the displayed book changes.
		unitOwner := stableWorkID(item.LibraryID, originalRoot)
		if originalFile || originalLabel == "" || originalLabel == "." {
			originalLabel = "全文"
		}
		acc.work.FileSize += item.FileSize
		acc.work.PageCount += item.PageCount

		internalLayout := archiveLayout{}
		if opts.ProbeInternalArchive {
			if store.IsDrive115Library(item.LibraryID) {
				internalLayout = driveArchiveLayout(item.DriveLayout)
			} else if isComicContainer(rel) {
				if filePath, ok := opts.ResolveComicPath(item); ok {
					internalLayout = probeArchiveLayout(filePath)
				}
			}
		}
		if len(internalLayout.Units) > 0 {
			prefix := ""
			if !standaloneFile {
				prefix = itemLabel + " / "
			}
			for _, chapter := range internalLayout.Units {
				title, label := chapter.Title, chapter.DisplayLabel
				if internalLayout.Numbered {
					title = formatNumberedChapter(title)
					label = title
				}
				appendWorkUnit(acc.work, item, title, prefix+label, chapter.Path, chapter.StartPage, chapter.PageCount, chapter.CoverPage)
				idPrefix := ""
				if depth == 0 && !originalFile {
					idPrefix = originalLabel + " / "
				}
				acc.work.Units[len(acc.work.Units)-1].ID = chapter.unitID(unitOwner, item.ID, idPrefix)
			}
			// Covers outside chapter folders count once per archive, not once per unit.
			acc.work.Units[len(acc.work.Units)-1].archivePages = internalLayout.TotalPages
			if item.PageCount <= 0 {
				acc.work.PageCount += internalLayout.TotalPages
			}
			continue
		}

		label := strings.TrimSpace(itemLabel)
		if label == "" || label == "." || standaloneFile {
			label = "全文"
		}
		appendWorkUnit(acc.work, item, label, label, "", 0, item.PageCount, 0)
		acc.work.Units[len(acc.work.Units)-1].ID = stableUnitID(unitOwner, item.ID, "", originalLabel)
	}

	result := make([]Work, 0, len(keys))
	for _, key := range keys {
		acc := byKey[key]
		finalizeWork(acc)
		result = append(result, *acc.work)
	}
	sort.SliceStable(result, func(i, j int) bool {
		if order := workmodel.NaturalCompare(result[i].Title, result[j].Title); order != 0 {
			return order < 0
		}
		return result[i].ID < result[j].ID
	})
	return result
}

func finalizeWork(acc *workAccumulator) {
	work := acc.work
	sortWorkUnits(work.Units, work.Title)
	for i := range work.Units {
		work.Units[i].SortIndex = i
		// 展示名统一成腾讯动漫/哔哩哔哩漫画的写法；排序仍用上面的原始标签，
		// Unit ID 也早已按原始标签生成，改名不会影响阅读进度。
		if formatted := formatUnitLabel(work.Units[i].DisplayLabel, work.Title); formatted != "" {
			work.Units[i].DisplayLabel = formatted
		}
		if formatted := formatUnitLabel(work.Units[i].Title, work.Title); formatted != "" {
			work.Units[i].Title = formatted
		}
	}
	work.ItemCount = len(work.Units)

	sources := make([]store.ComicListItem, 0, len(acc.sources))
	for _, item := range acc.sources {
		sources = append(sources, item)
	}
	sort.SliceStable(sources, func(i, j int) bool {
		left := normalizeWorkPath(firstNonEmpty(sources[i].RelativePath, sources[i].Filename))
		right := normalizeWorkPath(firstNonEmpty(sources[j].RelativePath, sources[j].Filename))
		if left != right {
			return naturalLess(left, right)
		}
		return sources[i].ID < sources[j].ID
	})

	representative := chooseRepresentativeSource(sources)
	if representative != nil {
		work.RepresentativeComicID = representative.ID
		work.StoredCoverURL = representative.CoverImageURL
		work.CoverLocked = representative.MetadataSource == "manual" && representative.CoverImageURL != ""
		applyRepresentativeMetadata(work, *representative)
	}
	if len(sources) > 1 {
		work.SeriesID = stableSeriesID("series", work.LibraryID, work.RootPath)
		work.MetadataHostType = "series"
		work.MetadataHostID = work.SeriesID
	} else if representative != nil {
		work.MetadataHostType = "comic"
		work.MetadataHostID = representative.ID
		if acc.standalone[representative.ID] && strings.TrimSpace(representative.Title) != "" {
			work.Title = strings.TrimSpace(representative.Title)
			if work.Title == path.Base(work.RootPath) && config.IsSupportedArchive(work.RootPath) {
				work.Title = strings.TrimSuffix(work.Title, path.Ext(work.Title))
			}
		}
	}
	aggregateWorkOrdering(work, sources)
	for _, item := range sources {
		mergeMissingMetadata(work, item)
		mergeWorkUserState(work, item)
		work.TotalReadTime += item.TotalReadTime
		work.Tags = mergeTags(work.Tags, item.Tags)
		work.Categories = mergeCategories(work.Categories, item.Categories)
	}
	sort.SliceStable(work.Tags, func(i, j int) bool { return naturalLess(work.Tags[i].Name, work.Tags[j].Name) })
	sort.SliceStable(work.Categories, func(i, j int) bool {
		return naturalLess(work.Categories[i].Name, work.Categories[j].Name)
	})

	coverSource := chooseCoverSource(work.Units, acc.sources, sources)
	if coverSource != nil {
		work.CoverComicID = coverSource.ID
		work.CoverURL = comicCoverURL(*coverSource)
		work.CoverAspectRatio = coverSource.CoverAspectRatio
	}
	if work.CoverAspectRatio <= 0 && representative != nil {
		work.CoverAspectRatio = representative.CoverAspectRatio
	}
	work.ReadingStatus = aggregateWorkReadingStatus(sources)
	projectReadingProgress(work, acc.sources)
	projectCompletedUnits(work, acc.sources)
}

// ApplySeriesMetadata overlays the persistent ComicSeries metadata for
// directory/multi-file Works. Standalone ZIP/CBZ/PDF Works keep their physical
// Comic as the metadata host.
func ApplySeriesMetadata(works []Work, summaries []store.SeriesSummary) {
	seriesByKey := make(map[string]store.SeriesSummary, len(summaries))
	for _, summary := range summaries {
		key := summary.LibraryID + "\x00" + normalizeWorkPath(summary.RootRelativePath)
		seriesByKey[key] = summary
	}
	for index := range works {
		work := &works[index]
		summary, ok := seriesByKey[work.LibraryID+"\x00"+normalizeWorkPath(work.RootPath)]
		if !ok {
			continue
		}
		work.SeriesID = summary.ID
		work.MetadataHostType = "series"
		work.MetadataHostID = summary.ID
		if strings.TrimSpace(summary.Title) != "" {
			work.Title = summary.Title
		}
		if summary.CoverComicID != "" {
			work.CoverComicID = summary.CoverComicID
		}
		if summary.CoverURL != "" {
			work.CoverURL = summary.CoverURL
			if summary.CoverAspectRatio > 0 {
				work.CoverAspectRatio = summary.CoverAspectRatio
			}
		} else if summary.CoverComicID != "" {
			work.CoverURL = store.BuildComicCoverURL(summary.CoverComicID)
			if summary.CoverAspectRatio > 0 {
				work.CoverAspectRatio = summary.CoverAspectRatio
			}
		}
		if summary.Author != "" {
			work.Author = summary.Author
		}
		if summary.Publisher != "" {
			work.Publisher = summary.Publisher
		}
		if summary.Year != nil {
			work.Year = cloneInt(summary.Year)
		}
		if summary.Description != "" {
			work.Description = summary.Description
		}
		if summary.Language != "" {
			work.Language = summary.Language
		}
		if summary.Genre != "" {
			work.Genre = summary.Genre
		}
		if summary.Status != "" {
			work.Status = summary.Status
		}
		if summary.MetadataSource != "" {
			work.MetadataSource = summary.MetadataSource
		}
		work.StoredCoverURL = summary.StoredCoverURL
		work.CoverLocked = summary.MetadataLocked && summary.MetadataSource == "manual"
		if summary.ExternalRating != nil {
			work.ExternalRating = cloneFloat64(summary.ExternalRating)
			work.ExternalRatingMax = cloneFloat64(summary.ExternalRatingMax)
			work.ExternalRatingSource = summary.ExternalRatingSource
		}
		if summary.UpdatedAt > work.UpdatedAt {
			work.UpdatedAt = summary.UpdatedAt
		}
		work.IsFavorite = work.IsFavorite || summary.IsFavorite
		if readAtAfter(summary.LastReadAt, work.LastReadAt) {
			work.LastReadAt = cloneString(summary.LastReadAt)
		}
		seriesTags := make([]store.ComicTagInfo, 0, len(summary.Tags))
		for _, tag := range summary.Tags {
			seriesTags = append(seriesTags, store.ComicTagInfo{Name: tag.Name, Color: tag.Color})
		}
		work.Tags = mergeTags(work.Tags, seriesTags)
		sort.SliceStable(work.Tags, func(i, j int) bool { return naturalLess(work.Tags[i].Name, work.Tags[j].Name) })
	}
}

func applyLogicalFields(work *Work, metadata store.LogicalWork) {
	if strings.TrimSpace(metadata.Title) != "" {
		work.Title = metadata.Title
	}
	if metadata.Author != "" {
		work.Author = metadata.Author
	}
	if metadata.Publisher != "" {
		work.Publisher = metadata.Publisher
	}
	if metadata.Year != nil {
		work.Year = cloneInt(metadata.Year)
	}
	if metadata.Description != "" {
		work.Description = metadata.Description
	}
	if metadata.Language != "" {
		work.Language = metadata.Language
	}
	if metadata.Genre != "" {
		work.Genre = metadata.Genre
	}
	if metadata.Status != "" {
		work.Status = metadata.Status
	}
	if metadata.MetadataSource != "" {
		work.MetadataSource = metadata.MetadataSource
	}
	if metadata.ExternalRating != nil {
		work.ExternalRating = cloneFloat64(metadata.ExternalRating)
		work.ExternalRatingMax = cloneFloat64(metadata.ExternalRatingMax)
		work.ExternalRatingSource = metadata.ExternalRatingSource
	}
	work.StoredCoverURL = metadata.CoverURL
}

func ApplyLogicalWorkMetadata(
	works []Work,
	persisted map[string]store.LogicalWork,
	tags map[string][]store.Tag,
	categories map[string][]store.ComicCategoryInfo,
) {
	for index := range works {
		work := &works[index]
		metadata, ok := persisted[work.ID]
		if !ok {
			continue
		}
		work.SeriesID = ""
		work.MetadataHostType = "work"
		work.MetadataHostID = work.ID
		applyLogicalFields(work, metadata)
		if metadata.CoverComicID != "" {
			work.CoverComicID = metadata.CoverComicID
		}
		work.CoverLocked = metadata.CoverLocked
		if metadata.CoverURL != "" {
			work.CoverURL = store.BuildLogicalWorkCoverURL(work.ID)
			if metadata.CoverAspectRatio > 0 {
				work.CoverAspectRatio = metadata.CoverAspectRatio
			}
		} else if metadata.CoverComicID != "" {
			work.CoverURL = store.BuildComicCoverURL(metadata.CoverComicID)
			if metadata.CoverAspectRatio > 0 {
				work.CoverAspectRatio = metadata.CoverAspectRatio
			}
		}
		if !metadata.UpdatedAt.IsZero() {
			updatedAt := metadata.UpdatedAt.Format(time.RFC3339Nano)
			if updatedAt > work.UpdatedAt {
				work.UpdatedAt = updatedAt
			}
		}
		if workTags, exists := tags[work.ID]; exists {
			work.Tags = make([]store.ComicTagInfo, 0, len(workTags))
			for _, tag := range workTags {
				work.Tags = append(work.Tags, store.ComicTagInfo{Name: tag.Name, Color: tag.Color})
			}
		}
		if workCategories, exists := categories[work.ID]; exists {
			work.Categories = append([]store.ComicCategoryInfo(nil), workCategories...)
		}
	}
}

// NaturalLess exposes the Work/Unit natural ordering to API adapters so every
// representation sorts Arabic and Chinese numerals identically.
func NaturalLess(left, right string) bool {
	return naturalLess(left, right)
}

func PhysicalComicIDs(work Work) []string {
	seen := make(map[string]struct{}, len(work.Units))
	result := make([]string, 0, len(work.Units))
	for _, unit := range work.Units {
		if unit.ComicID == "" {
			continue
		}
		if _, ok := seen[unit.ComicID]; ok {
			continue
		}
		seen[unit.ComicID] = struct{}{}
		result = append(result, unit.ComicID)
	}
	return result
}

func ApplyComicWorkStatuses(works []Work, statuses map[string]string) {
	for index := range works {
		if works[index].MetadataHostType != "comic" {
			continue
		}
		if status := strings.TrimSpace(statuses[works[index].MetadataHostID]); status != "" {
			works[index].Status = status
		}
	}
}

func ApplyWorkSortOrders(works []Work, orders map[string]int) {
	for index := range works {
		if order, ok := orders[works[index].ID]; ok {
			works[index].SortOrder = order
		}
	}
}

// ApplyUserWorkProgress makes the explicit per-user Work cursor authoritative
// over progress inferred from physical Comic rows.
func ApplyUserWorkProgress(works []Work, progressByWork map[string]store.UserWorkProgress) {
	for workIndex := range works {
		work := &works[workIndex]
		if progress, ok := progressByWork[work.ID]; ok {
			applyWorkCursor(work, progress)
		}
	}
}

func applyWorkCursor(work *Work, progress store.UserWorkProgress) {
	for index := range work.Units {
		unit := &work.Units[index]
		if unit.ID != progress.UnitID || unit.ComicID != progress.ComicID {
			continue
		}
		if progress.RelativePage < 0 || progress.RelativePage >= unit.PageCount ||
			progress.AbsolutePage != unit.StartPage+progress.RelativePage {
			return
		}
		readAt := progress.UpdatedAt.UTC().Format(time.RFC3339Nano)
		work.ContinueComicID = progress.ComicID
		work.ContinueUnitID = progress.UnitID
		work.ContinuePage = progress.AbsolutePage
		work.LastReadAt = &readAt
		if work.ReadingStatus == "" || work.ReadingStatus == "unread" {
			work.ReadingStatus = "reading"
		}
		unit.LastReadPage = progress.RelativePage
		unit.LastReadAt = &readAt
		if unit.ReadingStatus == "" || unit.ReadingStatus == "unread" {
			unit.ReadingStatus = "reading"
		}
		return
	}
}

func aggregateWorkReadingStatus(sources []store.ComicListItem) string {
	if len(sources) == 0 {
		return "unread"
	}
	allFinished := true
	anyStarted := false
	for _, source := range sources {
		finished := strings.EqualFold(source.ReadingStatus, "finished") ||
			(source.PageCount > 0 && source.LastReadAt != nil && source.LastReadPage >= source.PageCount-1)
		started := finished || strings.EqualFold(source.ReadingStatus, "reading") ||
			source.LastReadAt != nil || source.LastReadPage > 0
		allFinished = allFinished && finished
		anyStarted = anyStarted || started
	}
	if allFinished {
		return "finished"
	}
	if anyStarted {
		return "reading"
	}
	return "unread"
}

func comicCoverURL(item store.ComicListItem) string {
	if strings.TrimSpace(item.CoverURL) != "" {
		return item.CoverURL
	}
	return store.BuildComicCoverURL(item.ID)
}

func appendWorkUnit(work *Work, item store.ComicListItem, title, displayLabel, internalPath string, startPage, pageCount, coverPage int) {
	title = strings.TrimSpace(title)
	displayLabel = strings.TrimSpace(displayLabel)
	if displayLabel == "" {
		displayLabel = title
	}
	label := displayLabel
	label = strings.TrimSpace(label)
	if label == "" {
		label = "全文"
	}
	unitTitle := strings.TrimSpace(item.Title)
	if internalPath != "" || unitTitle == "" || strings.EqualFold(unitTitle, work.Title) {
		unitTitle = firstNonEmpty(title, label)
	}
	coverURL := comicCoverURL(item)
	if internalPath != "" {
		coverPage = startPage
		if store.IsDrive115Comic(item.ID) {
			coverURL = ""
			if !item.DriveUnavailable {
				name := archive.ChapterThumbnailName(item.ID, item.DriveRevision, startPage)
				if info, err := archive.StatThumbnail(name); err == nil {
					coverURL = config.JoinBasePath(fmt.Sprintf("/api/comics/%s/thumbnail?chapter=%d&v=%d", item.ID, startPage, info.ModTime().UnixNano()))
				}
			}
		} else {
			coverURL = config.JoinBasePath(fmt.Sprintf("/api/comics/%s/page/%d?thumbnail=chapter", item.ID, coverPage))
		}
	}
	work.Units = append(work.Units, WorkUnit{
		ID:               stableUnitID(work.ID, item.ID, internalPath, label),
		WorkID:           work.ID,
		ComicID:          item.ID,
		Title:            unitTitle,
		DisplayLabel:     label,
		RelativePath:     item.RelativePath,
		InternalPath:     internalPath,
		StartPage:        startPage,
		PageCount:        pageCount,
		CoverPage:        coverPage,
		CoverURL:         coverURL,
		CoverAspectRatio: item.CoverAspectRatio,
		FileFavorite:     item.IsFavorite,
		FileRating:       item.Rating,
		FileReadTime:     item.TotalReadTime,
	})
}

func projectCompletedUnits(work *Work, sourceByID map[string]store.ComicListItem) {
	unitCountByComic := make(map[string]int, len(sourceByID))
	for _, unit := range work.Units {
		unitCountByComic[unit.ComicID]++
	}
	completed := 0
	hasChapters := false
	for index := range work.Units {
		unit := &work.Units[index]
		source, ok := sourceByID[unit.ComicID]
		if !ok {
			continue
		}
		if p, found := source.ChapterProgress[unit.ID]; found && p.StartPage == unit.StartPage && p.PageCount == unit.PageCount {
			hasChapters = true
			unit.LastReadPage, unit.LastReadAt, unit.ReadingStatus = max(0, p.RelativePage), nil, ""
			if p.LastReadAt.Valid {
				at := p.LastReadAt.Time.UTC().Format(time.RFC3339Nano)
				unit.LastReadAt = &at
			}
			if p.RelativePage == unit.PageCount-1 {
				unit.ReadingStatus = "finished"
				completed++
			} else if p.RelativePage >= 0 {
				unit.ReadingStatus = "reading"
			}
			continue
		}
		finished := strings.EqualFold(source.ReadingStatus, "finished")
		if !finished && source.LastReadAt != nil && unit.PageCount > 0 {
			finished = source.LastReadPage >= unit.StartPage+unit.PageCount-1
		}
		if finished {
			unit.ReadingStatus = "finished"
			completed++
		} else if unit.LastReadAt != nil ||
			(unitCountByComic[unit.ComicID] == 1 && strings.EqualFold(source.ReadingStatus, "reading")) {
			unit.ReadingStatus = "reading"
		} else if unitCountByComic[unit.ComicID] == 1 {
			unit.ReadingStatus = source.ReadingStatus
		}
	}
	work.CompletedItemCount = completed
	// The physical cursor can be on the final page with unread chapters before it.
	if hasChapters && completed < len(work.Units) && work.ReadingStatus == "finished" {
		work.ReadingStatus = "reading"
	}
}

func chooseRepresentativeSource(items []store.ComicListItem) *store.ComicListItem {
	if len(items) == 0 {
		return nil
	}
	bestIndex, bestScore := 0, metadataScore(items[0])
	for i := 1; i < len(items); i++ {
		if score := metadataScore(items[i]); score > bestScore {
			bestIndex, bestScore = i, score
		}
	}
	return &items[bestIndex]
}

func metadataScore(item store.ComicListItem) int {
	score := 0
	for _, value := range []string{
		item.Author, item.Publisher, item.Description, item.Language,
		item.Genre, item.MetadataSource, item.CoverImageURL,
	} {
		if strings.TrimSpace(value) != "" {
			score++
		}
	}
	if item.Year != nil {
		score++
	}
	if len(item.Tags) > 0 {
		score++
	}
	if len(item.Categories) > 0 {
		score++
	}
	return score
}

func applyRepresentativeMetadata(work *Work, item store.ComicListItem) {
	work.Author = item.Author
	work.Publisher = item.Publisher
	work.Year = cloneInt(item.Year)
	work.Description = item.Description
	work.Language = item.Language
	work.Genre = item.Genre
	work.MetadataSource = item.MetadataSource
	work.ExternalRating = cloneFloat64(item.ExternalRating)
	if item.ExternalRatingMax > 0 {
		maximum := item.ExternalRatingMax
		work.ExternalRatingMax = &maximum
	}
	work.ExternalRatingSource = item.ExternalRatingSource
}

func aggregateWorkOrdering(work *Work, sources []store.ComicListItem) {
	if len(sources) == 0 {
		return
	}
	work.SortOrder = sources[0].SortOrder
	for _, source := range sources {
		if source.AddedAt != "" && (work.AddedAt == "" || source.AddedAt < work.AddedAt) {
			work.AddedAt = source.AddedAt
		}
		if source.UpdatedAt != "" && source.UpdatedAt > work.UpdatedAt {
			work.UpdatedAt = source.UpdatedAt
		}
	}
}

func mergeMissingMetadata(work *Work, item store.ComicListItem) {
	if work.Author == "" {
		work.Author = item.Author
	}
	if work.Publisher == "" {
		work.Publisher = item.Publisher
	}
	if work.Year == nil {
		work.Year = cloneInt(item.Year)
	}
	if work.Description == "" {
		work.Description = item.Description
	}
	if work.Language == "" {
		work.Language = item.Language
	}
	if work.Genre == "" {
		work.Genre = item.Genre
	}
	if work.MetadataSource == "" {
		work.MetadataSource = item.MetadataSource
	}
}

func mergeWorkUserState(work *Work, item store.ComicListItem) {
	work.IsFavorite = work.IsFavorite || item.IsFavorite
	if work.Rating == nil && item.Rating != nil {
		work.Rating = cloneInt(item.Rating)
	}
	if readingStatusRank(item.ReadingStatus) > readingStatusRank(work.ReadingStatus) {
		work.ReadingStatus = item.ReadingStatus
	}
}

func readingStatusRank(status string) int {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "reading":
		return 4
	case "want":
		return 3
	case "finished":
		return 2
	case "shelved":
		return 1
	default:
		return 0
	}
}

func chooseCoverSource(units []WorkUnit, sourceByID map[string]store.ComicListItem, sources []store.ComicListItem) *store.ComicListItem {
	for _, source := range sources {
		if strings.TrimSpace(source.CoverImageURL) != "" {
			value := source
			return &value
		}
	}
	for _, unit := range units {
		if source, ok := sourceByID[unit.ComicID]; ok {
			value := source
			return &value
		}
	}
	if len(sources) > 0 {
		return &sources[0]
	}
	return nil
}

func projectReadingProgress(work *Work, sourceByID map[string]store.ComicListItem) {
	unitsByComic := make(map[string][]int)
	for index := range work.Units {
		unitsByComic[work.Units[index].ComicID] = append(unitsByComic[work.Units[index].ComicID], index)
	}

	var latest *store.ComicListItem
	comicIDs := make([]string, 0, len(unitsByComic))
	for comicID := range unitsByComic {
		comicIDs = append(comicIDs, comicID)
	}
	sort.Strings(comicIDs)
	for _, comicID := range comicIDs {
		indexes := unitsByComic[comicID]
		item, ok := sourceByID[comicID]
		if !ok || item.LastReadAt == nil {
			continue
		}
		target := locateProgressUnit(work.Units, indexes, item.LastReadPage)
		unit := &work.Units[target]
		unit.LastReadAt = cloneString(item.LastReadAt)
		unit.LastReadPage = item.LastReadPage
		if unit.InternalPath != "" {
			unit.LastReadPage = item.LastReadPage - unit.StartPage
			if unit.LastReadPage < 0 {
				unit.LastReadPage = 0
			}
			if unit.PageCount > 0 && unit.LastReadPage >= unit.PageCount {
				unit.LastReadPage = unit.PageCount - 1
			}
		}
		if latest == nil || readAtAfter(item.LastReadAt, latest.LastReadAt) {
			value := item
			latest = &value
			work.ContinueUnitID = unit.ID
		}
	}
	if latest == nil {
		return
	}
	work.LastReadAt = cloneString(latest.LastReadAt)
	work.ContinueComicID = latest.ID
	// ContinuePage remains absolute because the reader opens the physical Comic.
	work.ContinuePage = latest.LastReadPage
}

func locateProgressUnit(units []WorkUnit, indexes []int, absolutePage int) int {
	if len(indexes) == 0 {
		return 0
	}
	sort.SliceStable(indexes, func(i, j int) bool {
		return units[indexes[i]].StartPage < units[indexes[j]].StartPage
	})
	target := indexes[0]
	for _, index := range indexes {
		unit := units[index]
		if absolutePage < unit.StartPage {
			break
		}
		target = index
		if unit.PageCount <= 0 || absolutePage < unit.StartPage+unit.PageCount {
			break
		}
	}
	return target
}

func readAtAfter(left, right *string) bool {
	if left == nil {
		return false
	}
	if right == nil {
		return true
	}
	leftTime, leftErr := time.Parse(time.RFC3339Nano, *left)
	rightTime, rightErr := time.Parse(time.RFC3339Nano, *right)
	if leftErr == nil && rightErr == nil {
		return leftTime.After(rightTime)
	}
	return *left > *right
}

func mergeTags(existing, incoming []store.ComicTagInfo) []store.ComicTagInfo {
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	result := make([]store.ComicTagInfo, 0, len(existing)+len(incoming))
	for _, tag := range append(append([]store.ComicTagInfo(nil), existing...), incoming...) {
		key := strings.ToLower(strings.TrimSpace(tag.Name))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, tag)
	}
	return result
}

func mergeCategories(existing, incoming []store.ComicCategoryInfo) []store.ComicCategoryInfo {
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	result := make([]store.ComicCategoryInfo, 0, len(existing)+len(incoming))
	for _, category := range append(append([]store.ComicCategoryInfo(nil), existing...), incoming...) {
		key := category.Slug
		if key == "" {
			key = fmt.Sprintf("id:%d", category.ID)
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, category)
	}
	return result
}

type archiveUnit struct {
	Title        string
	DisplayLabel string
	Path         string
	StartPage    int
	PageCount    int
	CoverPage    int
	PriorPath    string `json:",omitempty"`
	PriorLabel   string `json:",omitempty"`
}

func (ch archiveUnit) unitID(workID, comicID, prefix string) string {
	if ch.PriorPath != "" {
		return stableUnitID(workID, comicID, ch.PriorPath, prefix+ch.PriorLabel)
	}
	return stableUnitID(workID, comicID, ch.Path, prefix+ch.DisplayLabel)
}

type archiveProbeCacheEntry struct {
	size    int64
	modTime int64
	layout  archiveLayout
}

type archiveLayout struct {
	Units        []archiveUnit
	TotalPages   int
	IndexVersion int  `json:",omitempty"`
	Numbered     bool `json:",omitempty"`
}

type archiveImage struct {
	pageIndex int
	dirs      []string
	base      string
	isCover   bool
}

var archiveProbeCache = struct {
	sync.RWMutex
	items map[string]archiveProbeCacheEntry
}{items: make(map[string]archiveProbeCacheEntry)}

// ProbeArchiveChapterUnits recognizes both:
//   - 第001话/001.jpg
//   - 作品名/第001话/001.jpg
//
// It only reads archive headers and never extracts page contents.
func ProbeArchiveChapterUnits(filePath string) []archiveUnit {
	return cloneArchiveUnits(probeArchiveLayout(filePath).Units)
}

func probeArchiveLayout(filePath string) archiveLayout {
	if info, err := os.Stat(filePath); err == nil {
		modTime := info.ModTime().UnixNano()
		archiveProbeCache.RLock()
		cached, ok := archiveProbeCache.items[filePath]
		archiveProbeCache.RUnlock()
		if ok && cached.size == info.Size() && cached.modTime == modTime {
			return cloneArchiveLayout(cached.layout)
		}
		layout := probeArchiveLayoutUncached(filePath)
		archiveProbeCache.Lock()
		archiveProbeCache.items[filePath] = archiveProbeCacheEntry{
			size: info.Size(), modTime: modTime, layout: cloneArchiveLayout(layout),
		}
		archiveProbeCache.Unlock()
		return layout
	}
	return probeArchiveLayoutUncached(filePath)
}

func probeArchiveLayoutUncached(filePath string) archiveLayout {
	reader, err := archive.NewReader(filePath)
	if err != nil {
		return archiveLayout{}
	}
	defer reader.Close()
	return layoutFromImages(archive.GetImageEntries(reader))
}

func layoutFromImages(images []string) archiveLayout {
	if len(images) == 0 {
		return archiveLayout{}
	}

	parsed := make([]archiveImage, 0, len(images))
	for pageIndex, imagePath := range images {
		clean := strings.Trim(strings.ReplaceAll(imagePath, "\\", "/"), "/")
		if clean == "" {
			continue
		}
		dir := path.Dir(clean)
		dirs := []string{}
		if dir != "." && dir != "" {
			dirs = strings.Split(dir, "/")
		}
		base := path.Base(clean)
		parsed = append(parsed, archiveImage{
			pageIndex: pageIndex, dirs: dirs, base: base, isCover: archive.IsComicCover(base),
		})
	}
	if len(parsed) == 0 {
		return archiveLayout{}
	}

	wrapper := detectArchiveWorkWrapper(parsed)
	var units []archiveUnit
	var loose []int
	seen := make(map[string]bool)
	lastPath := ""
	for _, image := range parsed {
		dirs := image.dirs
		skip := 0
		if wrapper != "" && len(dirs) > 0 && dirs[0] == wrapper {
			skip = 1
		}
		chapter := deepestArchiveChapterIndex(dirs[skip:])
		key := ""
		if chapter >= 0 {
			key = strings.Join(dirs[:skip+chapter+1], "/")
		} else if image.isCover {
			continue
		}
		// A unit is one contiguous range. Do not stitch pages across a nested bonus.
		n := len(units)
		if n == 0 || key != lastPath || units[n-1].StartPage+units[n-1].PageCount != image.pageIndex {
			u := archiveUnit{StartPage: image.pageIndex, CoverPage: image.pageIndex, Path: key}
			if key == "" {
				loose = append(loose, n)
				u.Path = fmt.Sprintf("/body/%d", image.pageIndex)
			} else {
				u.Title = strings.TrimSpace(dirs[skip+chapter])
				u.DisplayLabel = strings.Join(dirs[skip:skip+chapter+1], " / ")
				if seen[key] {
					u.Path = fmt.Sprintf("/continued/%d/%s", image.pageIndex, key)
					u.DisplayLabel += "（续）"
				}
				seen[key] = true
			}
			units = append(units, u)
			lastPath = key
		}
		u := &units[len(units)-1]
		u.PageCount++
	}
	if len(seen) == 0 || len(loose) > 0 {
		inferred := inferFlatArchive(parsed, len(images), wrapper)
		if len(seen) == 0 || inferred.Numbered {
			return inferred
		}
	}
	for i, index := range loose {
		label := "正文"
		if len(loose) > 1 {
			label = fmt.Sprintf("正文 %d", i+1)
		}
		units[index].Title, units[index].DisplayLabel = label, label
	}
	sort.SliceStable(units, func(i, j int) bool {
		return naturalLess(units[i].DisplayLabel, units[j].DisplayLabel)
	})
	return archiveLayout{Units: units, TotalPages: len(images)}
}

func detectArchiveWorkWrapper(images []archiveImage) string {
	common := ""
	found := false
	for _, image := range images {
		if image.isCover || len(image.dirs) < 2 {
			continue
		}
		if !found {
			common = image.dirs[0]
			found = true
			continue
		}
		if image.dirs[0] != common {
			return ""
		}
	}
	if !found || looksLikeUnitLabel(common) || isSectionLabel(common) {
		return ""
	}
	return common
}

func deepestArchiveChapterIndex(dirs []string) int {
	for index := len(dirs) - 1; index >= 0; index-- {
		if isChapterUnitLabel(dirs[index]) {
			return index
		}
	}
	return -1
}

func cloneArchiveUnits(units []archiveUnit) []archiveUnit {
	return append([]archiveUnit(nil), units...)
}

func cloneArchiveLayout(layout archiveLayout) archiveLayout {
	layout.Units = cloneArchiveUnits(layout.Units)
	return layout
}

func splitWorkRoot(rel, title string) (root, itemLabel string, standaloneFile bool) {
	return workmodel.SplitWorkRoot(rel, title)
}

func looksLikeUnitLabel(value string) bool {
	return workmodel.LooksLikeUnitLabel(value)
}

func isChapterUnitLabel(value string) bool {
	return workmodel.IsChapterUnitLabel(value)
}

func isSectionLabel(value string) bool {
	return workmodel.IsSectionLabel(value)
}

func workTitle(root, fallback string) string {
	if root = strings.TrimSpace(root); root != "" {
		return path.Base(root)
	}
	return strings.TrimSpace(fallback)
}

func stableWorkID(libraryID, root string) string {
	return workmodel.StableWorkID(libraryID, root)
}

func stableUnitID(workID, comicID, internalPath, label string) string {
	sum := sha1.Sum([]byte("unit\x00" + workID + "\x00" + comicID + "\x00" + normalizeWorkPath(internalPath) + "\x00" + strings.TrimSpace(label)))
	return fmt.Sprintf("unit_%x", sum[:10])
}

func normalizeWorkPath(value string) string {
	return workmodel.NormalizePath(value)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func isZipLike(name string) bool {
	extension := strings.ToLower(filepath.Ext(name))
	return extension == ".zip" || extension == ".cbz"
}

func isPDF(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".pdf")
}

func isComicContainer(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".cbz", ".zip", ".cbr", ".rar", ".7z", ".cb7":
		return true
	}
	return false
}

func workPathResolver() func(store.ComicListItem) (string, bool) {
	rootsByLibrary := make(map[string][]string)
	return func(item store.ComicListItem) (string, bool) {
		if isDrive115Source(item.ID, item.LibraryID, item.Filename) || store.IsDrive115Root(item.RelativePath) {
			return "", false
		}
		rel := normalizeWorkPath(firstNonEmpty(item.RelativePath, item.Filename))
		if item.LibraryID != "" && store.DB() != nil {
			roots, loaded := rootsByLibrary[item.LibraryID]
			if !loaded {
				if lib, err := store.GetLibraryByID(item.LibraryID); err == nil && lib != nil {
					roots = lib.RootPaths
				}
				rootsByLibrary[item.LibraryID] = roots
			}
			if file, ok := findWorkArchive(roots, item.Filename); ok {
				return file, true
			}
			if rel != item.Filename {
				if file, ok := findWorkArchive(roots, rel); ok {
					return file, true
				}
			}
		}
		return findWorkArchive([]string{os.Getenv("COMICS_DIR"), config.GetComicsDir()}, rel)
	}
}

func findWorkArchive(roots []string, relative string) (string, bool) {
	if !filepath.IsLocal(relative) {
		return "", false
	}
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		file := filepath.Join(root, filepath.FromSlash(relative))
		if _, err := os.Stat(file); err == nil {
			return file, true
		}
	}
	return "", false
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneFloat64(value *float64) *float64 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
