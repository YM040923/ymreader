package store

import (
	"database/sql"
	"strings"
	"sync"

	"github.com/nowen-reader/nowen-reader/internal/workmodel"
)

type LibraryCounts struct {
	ComicCount int `json:"comicCount"`
	WorkCount  int `json:"workCount"`
	UnitCount  int `json:"unitCount"`
	FileCount  int `json:"fileCount"`
}

const libraryCountCacheLimit = 1024

type libraryCountEntry struct {
	revision int64
	novel    bool
	counts   LibraryCounts
}

var libraryCountCache struct {
	sync.Mutex
	owner   *sql.DB
	entries map[string]libraryCountEntry
}

// GetLibraryCounts reads revisions and physical ownership from the same snapshot.
func GetLibraryCounts(libraryTypes map[string]string) (map[string]LibraryCounts, error) {
	result := make(map[string]LibraryCounts, len(libraryTypes))
	if len(libraryTypes) == 0 {
		return result, nil
	}
	owner := db
	tx, err := owner.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids := make([]string, 0, len(libraryTypes))
	for id := range libraryTypes {
		ids = append(ids, id)
	}
	revisions, err := libraryCountRevisions(tx, ids)
	if err != nil {
		return nil, err
	}
	var comics, novels []string
	cache := &libraryCountCache
	cache.Lock()
	if cache.owner != owner {
		cache.owner = owner
		cache.entries = make(map[string]libraryCountEntry)
	}
	for _, id := range ids {
		novel := libraryTypes[id] == "novel"
		entry, ok := cache.entries[id]
		if revisions != nil && ok && entry.revision == revisions[id] && entry.novel == novel {
			result[id] = entry.counts
			continue
		}
		result[id] = LibraryCounts{}
		if novel {
			novels = append(novels, id)
		} else {
			comics = append(comics, id)
		}
	}
	cache.Unlock()

	if len(comics) > 0 {
		pending := comics
		if revisions != nil {
			pending, err = countIndexedLibraries(tx, comics, result)
			if err != nil {
				return nil, err
			}
		}
		if len(pending) > 0 {
			if err := countLibraryComics(tx, pending, result); err != nil {
				return nil, err
			}
		}
	}
	if len(novels) > 0 {
		if err := countLibraryNovels(tx, novels, result); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if revisions == nil || len(comics)+len(novels) == 0 {
		return result, nil
	}
	cache.Lock()
	defer cache.Unlock()
	if cache.owner != owner {
		return result, nil
	}
	for _, id := range append(comics, novels...) {
		prev, exists := cache.entries[id]
		if exists && prev.revision > revisions[id] {
			continue
		}
		if !exists && len(cache.entries) >= libraryCountCacheLimit {
			for key := range cache.entries {
				delete(cache.entries, key)
				break
			}
		}
		cache.entries[id] = libraryCountEntry{revisions[id], libraryTypes[id] == "novel", result[id]}
	}
	return result, nil
}

// A missing revision row is version zero; a missing table disables caching.
func libraryCountRevisions(tx *sql.Tx, ids []string) (map[string]int64, error) {
	rows, err := tx.Query(`SELECT "libraryId", "revision" FROM "LibraryCountRevision"
		WHERE "libraryId" IN (`+placeholders(len(ids))+`)`, anyStrings(ids)...)
	if err != nil {
		if strings.Contains(err.Error(), "no such table: LibraryCountRevision") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	versions := make(map[string]int64, len(ids))
	for rows.Next() {
		var id string
		var version int64
		if err := rows.Scan(&id, &version); err != nil {
			return nil, err
		}
		versions[id] = version
	}
	return versions, rows.Err()
}

func countLibraryNovels(tx *sql.Tx, ids []string, result map[string]LibraryCounts) error {
	layouts, err := libraryLayouts(tx)
	if err != nil {
		return err
	}
	var hasChoices bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='EditionChoice')`).Scan(&hasChoices); err != nil {
		return err
	}
	group, join := "NULL", ""
	if hasChoices {
		group, join = "e.groupId", ` LEFT JOIN EditionChoice e ON e.comicId=c.id `
	}
	rows, err := tx.Query(`SELECT c.id,c.libraryId,c.type,c.filename,coalesce(nullif(c.relativePath,''),c.filename),c.author,`+group+`
		FROM Comic c `+join+` WHERE c.libraryId IN (`+placeholders(len(ids))+`)`, anyStrings(ids)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	books := make(map[string][]ShelfFile)
	for rows.Next() {
		var f ShelfFile
		if err := rows.Scan(&f.ID, &f.LibraryID, &f.Type, &f.Filename, &f.RelativePath, &f.Author, &f.GroupID); err != nil {
			return err
		}
		books[f.LibraryID] = append(books[f.LibraryID], f)
	}
	for id, files := range books {
		keys := ShelfEditionKeys(files, layouts)
		groups := make(map[string]bool)
		for _, key := range keys {
			groups[key] = true
		}
		total := len(files) - len(keys) + len(groups)
		result[id] = LibraryCounts{total, total, len(files), len(files)}
	}
	return rows.Err()
}

func countIndexedLibraries(tx *sql.Tx, ids []string, result map[string]LibraryCounts) ([]string, error) {
	rows, err := tx.Query(`SELECT s.libraryId,
		(SELECT COUNT(*) FROM WorkShelf w WHERE w.libraryId = s.libraryId),
		(SELECT COUNT(*) FROM Comic c WHERE c.libraryId = s.libraryId AND (c.type = 'comic' OR c.contentType = 'comic'))
		FROM WorkShelfState s WHERE s.ready = 1 AND s.libraryId IN (`+placeholders(len(ids))+`)
		AND NOT EXISTS (SELECT 1 FROM WorkMembership m WHERE m.libraryId = s.libraryId)`, anyStrings(ids)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	indexed := make(map[string]bool, len(ids))
	for rows.Next() {
		var id string
		var works, files int
		if err := rows.Scan(&id, &works, &files); err != nil {
			return nil, err
		}
		result[id] = LibraryCounts{works, works, files, files}
		indexed[id] = true
	}
	var pending []string
	for _, id := range ids {
		if !indexed[id] {
			pending = append(pending, id)
		}
	}
	return pending, rows.Err()
}

func countLibraryComics(tx *sql.Tx, ids []string, result map[string]LibraryCounts) error {
	layouts, err := libraryLayouts(tx)
	if err != nil {
		return err
	}
	var hasMembership bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='WorkMembership')`).Scan(&hasMembership); err != nil {
		return err
	}
	workID, join := `''`, ""
	if hasMembership {
		workID = `COALESCE(m."workId", '')`
		join = `LEFT JOIN "WorkMembership" m ON m."comicId" = c."id" AND m."libraryId" = c."libraryId"`
	}
	rows, err := tx.Query(`SELECT c."libraryId", COALESCE(c."type", ''), COALESCE(c."relativePath", ''),
		COALESCE(c."filename", ''), `+workID+` FROM "Comic" c `+join+`
		WHERE c."libraryId" IN (`+placeholders(len(ids))+`) AND (c."type" = 'comic' OR c."contentType" = 'comic')`, anyStrings(ids)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	paths := make(map[string][]string, len(ids))
	targets := make(map[string][]string, len(ids))
	for rows.Next() {
		var id, kind, rel, filename, target string
		if err := rows.Scan(&id, &kind, &rel, &filename, &target); err != nil {
			return err
		}
		counts := result[id]
		counts.UnitCount++
		counts.FileCount++
		result[id] = counts
		// GetAllComics filters on type alone; the legacy file count accepts either column.
		if kind != "comic" {
			continue
		}
		if strings.TrimSpace(rel) == "" {
			rel = filename
		}
		if normalized := workmodel.NormalizePath(rel); normalized != "" {
			paths[id] = append(paths[id], normalized)
			targets[id] = append(targets[id], target)
		}
	}
	for id, entries := range paths {
		plan := workmodel.PlanFolders(entries, layouts[id].Depth, layouts[id].FolderRules)
		works := map[string]bool{}
		for i, rel := range entries {
			target := targets[id][i]
			if target == "" {
				target = workmodel.StableWorkID(id, plan[rel].Root)
			}
			works[target] = true
		}
		counts := result[id]
		counts.WorkCount = len(works)
		counts.ComicCount = len(works)
		result[id] = counts
	}
	return rows.Err()
}
