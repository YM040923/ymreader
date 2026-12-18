package service

import (
	"fmt"
	"sync"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

type ManualWorkScrapeResult struct {
	Total   int `json:"total"`
	Success int `json:"success"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
	Partial int `json:"partial"`
}

var libraryOperationMu sync.Mutex
var activeLibraryOperations = make(map[string]struct{})

func tryBeginLibraryOperation(libraryID string) bool {
	libraryOperationMu.Lock()
	defer libraryOperationMu.Unlock()
	if _, exists := activeLibraryOperations[libraryID]; exists {
		return false
	}
	activeLibraryOperations[libraryID] = struct{}{}
	return true
}

func endLibraryOperation(libraryID string) {
	libraryOperationMu.Lock()
	delete(activeLibraryOperations, libraryID)
	libraryOperationMu.Unlock()
}

func BeginLibraryScrape(libraryID string) (func(), bool) {
	if libraryID == "" || !tryBeginLibraryOperation(libraryID) {
		return nil, false
	}
	return func() { endLibraryOperation(libraryID) }, true
}

func LibraryScrapeWorks(libraryID string) ([]Work, error) {
	if libraryID == "" {
		return nil, fmt.Errorf("library id is required")
	}
	result, err := store.GetAllComics(store.ComicListOptions{
		ContentType: "comic", LibraryIDs: []string{libraryID}, FilterLibraryIDs: true,
		SortBy: "title", SortOrder: "asc", Page: 0, PageSize: 0,
	})
	if err != nil {
		return nil, err
	}
	cloud := store.IsDrive115Library(libraryID)
	if cloud {
		available := result.Comics[:0]
		for _, comic := range result.Comics {
			if comic.LibraryID == libraryID && store.IsDrive115Comic(comic.ID) && !comic.DriveUnavailable {
				available = append(available, comic)
			}
		}
		result.Comics = available
	}
	works, err := BuildLibraryWorks(result.Comics, WorkBuildOptions{ProbeInternalArchive: !cloud})
	if err != nil {
		return nil, err
	}
	comicSources := make(map[string]store.ComicListItem, len(result.Comics))
	for _, comic := range result.Comics {
		comicSources[comic.ID] = comic
	}
	memberships, err := store.GetWorkMemberships([]string{libraryID}, true)
	if err != nil {
		return nil, err
	}
	if len(memberships) > 0 {
		manualIDSet := make(map[string]struct{}, len(memberships))
		for _, workID := range memberships {
			manualIDSet[workID] = struct{}{}
		}
		manualIDs := make([]string, 0, len(manualIDSet))
		for workID := range manualIDSet {
			manualIDs = append(manualIDs, workID)
		}
		manualRows, manualErr := store.GetLogicalWorksByIDs(manualIDs)
		if manualErr != nil {
			return nil, manualErr
		}
		works = ApplyManualWorkMemberships(works, memberships, manualRows, comicSources)
	}
	return works, nil
}

// Only materialize absent rows. Re-seeding existing rows can change a cover
// or resurrect a missing work before the scrape policy has checked it.
func PrepareLibraryScrapeWorks(works []Work) error {
	ids := make([]string, 0, len(works))
	for _, work := range works {
		ids = append(ids, work.ID)
	}
	rows, err := store.GetLogicalWorksByIDs(ids)
	if err != nil {
		return err
	}
	var fresh []Work
	for _, work := range works {
		if _, ok := rows[work.ID]; !ok {
			fresh = append(fresh, work)
		}
	}
	if len(fresh) > 0 {
		if err := PersistAndApplyLogicalWorks(fresh); err != nil {
			return err
		}
	}
	return ApplyPersistedLogicalWorks(works)
}

// ScrapeLibraryWorks scrapes each eligible comic Work once. It is synchronous
// by design so the UI receives a complete, unambiguous result and no hidden
// background job can continue writing after the request appears finished.
func ScrapeLibraryWorks(libraryID string, force bool) (ManualWorkScrapeResult, error) {
	if libraryID == "" {
		return ManualWorkScrapeResult{}, fmt.Errorf("library id is required")
	}
	unlock, ok := BeginLibraryScrape(libraryID)
	if !ok {
		return ManualWorkScrapeResult{}, fmt.Errorf("library scrape already running")
	}
	defer unlock()
	works, err := LibraryScrapeWorks(libraryID)
	if err != nil {
		return ManualWorkScrapeResult{}, err
	}
	if err := PrepareLibraryScrapeWorks(works); err != nil {
		return ManualWorkScrapeResult{}, err
	}

	out := ManualWorkScrapeResult{Total: len(works)}
	for _, work := range works {
		row, err := store.GetLogicalWork(work.ID)
		if err == nil && (row == nil || MetadataWorkProtected(row) || !force && !MetadataWorkMissing(row, false)) {
			out.Skipped++
			continue
		}
		if err == nil {
			work.Author, work.Year = row.Author, row.Year
			err = ScrapeWorkMetadata(work, !CanApplyWorkCover(row, false))
		}
		status := MetadataStatus(err)
		switch status {
		case "skipped":
			out.Skipped++
			continue
		case "warning":
			out.Partial++
		case "failed":
			out.Failed++
		default:
			out.Success++
		}
		message := ""
		if err != nil {
			message = err.Error()
		}
		_ = store.UpdateLogicalWorkScrapeState(work.ID, status, message, nil)
	}
	return out, nil
}
