package service

import (
	"fmt"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func EnsureFolderGrouping() error {
	var grouped, numbered bool
	if err := store.DB().QueryRow(`SELECT EXISTS(SELECT 1 FROM WorkRevision WHERE scope='folder-grouping-v1'),
		EXISTS(SELECT 1 FROM WorkRevision WHERE scope='numbered-archive-v1')`).Scan(&grouped, &numbered); err != nil || grouped && numbered {
		return err
	}
	if err := expandCachedDriveChapters(!grouped); err != nil {
		return err
	}
	libs, err := store.GetAllLibraries()
	if err != nil {
		return err
	}
	var ids []string
	for _, lib := range libs {
		if lib.Type != "novel" {
			ids = append(ids, lib.ID)
		}
	}
	if len(ids) > 0 {
		for _, id := range ids {
			if err := persistWorkShelves([]string{id}, true); err != nil {
				return err
			}
		}
		pending, err := store.DirtyWorkShelves(ids)
		if err != nil {
			return err
		}
		if len(pending) > 0 {
			return fmt.Errorf("grouping interrupted: %d shelves changed", len(pending))
		}
	}
	_, err = store.DB().Exec(`INSERT OR IGNORE INTO WorkRevision(scope,revision) VALUES('folder-grouping-v1',1),('numbered-archive-v1',1)`)
	return err
}

func PersistAndApplyLogicalWorks(works []Work) error {
	if !store.LogicalWorkPersistenceAvailable() {
		return nil
	}
	seeds := make([]store.LogicalWorkSeed, 0, len(works))
	workIDs := make([]string, 0, len(works))
	for _, work := range works {
		workIDs = append(workIDs, work.ID)
		// Manual Works share their source directory with an automatic Work, so
		// re-deriving an ID from RootPath would overwrite that other row.
		if isManualWorkID(work.ID) {
			continue
		}
		seeds = append(seeds, store.LogicalWorkSeed{
			ID:               work.ID,
			LibraryID:        work.LibraryID,
			RootPath:         work.RootPath,
			ContentType:      "comic",
			Title:            work.Title,
			CoverComicID:     work.CoverComicID,
			CoverAspectRatio: work.CoverAspectRatio,
		})
	}
	if err := store.UpsertDetectedLogicalWorks(seeds); err != nil {
		return err
	}
	for _, work := range works {
		if isManualWorkID(work.ID) || (len(work.Tags) == 0 && len(work.Categories) == 0) {
			continue
		}
		if err := store.SeedLogicalWorkRelations(work.ID, work.Tags, work.Categories); err != nil {
			return err
		}
	}
	persisted, err := store.GetLogicalWorksByIDs(workIDs)
	if err != nil {
		return err
	}
	tags, err := store.GetLogicalWorkTagsByWorkIDs(workIDs)
	if err != nil {
		return err
	}
	categories, err := store.GetLogicalWorkCategoriesByWorkIDs(workIDs)
	if err != nil {
		return err
	}
	ApplyLogicalWorkMetadata(works, persisted, tags, categories)
	return nil
}

// ApplyPersistedLogicalWorks overlays already-persisted Work metadata without
// creating or updating any database rows. Read handlers must use this function
// so a GET request can never contend with scanners or metadata writers.
func ApplyPersistedLogicalWorks(works []Work) error {
	if !store.LogicalWorkPersistenceAvailable() || len(works) == 0 {
		return nil
	}
	workIDs := make([]string, 0, len(works))
	for _, work := range works {
		workIDs = append(workIDs, work.ID)
	}
	persisted, err := store.GetLogicalWorksByIDs(workIDs)
	if err != nil {
		return err
	}
	tags, err := store.GetLogicalWorkTagsByWorkIDs(workIDs)
	if err != nil {
		return err
	}
	categories, err := store.GetLogicalWorkCategoriesByWorkIDs(workIDs)
	if err != nil {
		return err
	}
	ApplyLogicalWorkMetadata(works, persisted, tags, categories)
	return nil
}

// PersistDetectedWorksForLibraries rebuilds the logical Work layout after a
// content scan. It only persists local detection results and never performs an
// online metadata scrape.
func PersistDetectedWorksForLibraries(libraryIDs []string) error {
	return persistWorkShelves(libraryIDs, false)
}

func persistWorkShelves(libraryIDs []string, changedOnly bool) error {
	if !store.LogicalWorkPersistenceAvailable() {
		return nil
	}
	libraryIDs = uniqueNonEmptyStrings(libraryIDs)
	dirty, err := store.DirtyWorkShelves(libraryIDs)
	if err != nil {
		return err
	}
	// Unscoped background and forced scans must leave cloud shelves dirty for
	// their own sync. Explicit library IDs are also used by non-local importers.
	if len(libraryIDs) == 0 {
		for id := range dirty {
			if store.IsDrive115Library(id) {
				delete(dirty, id)
			}
		}
	}
	readIDs := libraryIDs
	if changedOnly {
		if len(dirty) == 0 {
			return nil
		}
		// An empty ID also covers legacy rows with a NULL libraryId, which IN cannot match.
		if _, legacy := dirty[""]; !legacy {
			readIDs = make([]string, 0, len(dirty))
			for id := range dirty {
				readIDs = append(readIDs, id)
			}
		}
	}
	result, err := store.GetAllComics(store.ComicListOptions{
		ContentType:      "comic",
		SortBy:           "title",
		SortOrder:        "asc",
		Page:             0,
		PageSize:         0,
		LibraryIDs:       readIDs,
		FilterLibraryIDs: len(readIDs) > 0,
	})
	if err != nil {
		return err
	}
	items := result.Comics[:0]
	for _, comic := range result.Comics {
		if isDrive115Source(comic.ID, comic.LibraryID, comic.Filename) &&
			!(len(libraryIDs) > 0 && store.IsDrive115Library(comic.LibraryID)) {
			continue
		}
		items = append(items, comic)
	}
	result.Comics = items
	works, err := BuildLibraryWorks(result.Comics, WorkBuildOptions{ProbeInternalArchive: true})
	if err != nil {
		return err
	}
	shelves := make(map[string][]store.WorkShelfEntry, len(dirty))
	for _, work := range works {
		if _, rebuild := dirty[work.LibraryID]; rebuild {
			shelves[work.LibraryID] = append(shelves[work.LibraryID], workShelfEntry(work))
		}
	}
	if err := PersistAndApplyLogicalWorks(works); err != nil {
		return err
	}
	visibleByLibrary := make(map[string][]string)
	for _, work := range works {
		visibleByLibrary[work.LibraryID] = append(visibleByLibrary[work.LibraryID], work.ID)
	}
	for _, libraryID := range libraryIDs {
		if changedOnly {
			if _, changed := dirty[libraryID]; !changed {
				continue
			}
		}
		if err := store.MarkMissingLogicalWorks(libraryID, visibleByLibrary[libraryID]); err != nil {
			return err
		}
	}
	for libraryID, revision := range dirty {
		if err := store.ReplaceWorkShelf(libraryID, revision, shelves[libraryID]); err != nil {
			return err
		}
	}
	return nil
}
