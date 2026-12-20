package store

import (
	"database/sql"
	"maps"
	"sync"

	"github.com/nowen-reader/nowen-reader/internal/workmodel"
)

type cachedFolderPlan struct {
	revision int64
	layout   LibraryLayout
	plan     map[string]workmodel.Placement
}

var folderPlanCache struct {
	sync.Mutex
	owner   *sql.DB
	entries map[string]cachedFolderPlan
}

// A page of files is not enough to infer whether a directory contains multiple series.
func LibraryFolderPlan(id string, layout LibraryLayout) (map[string]workmodel.Placement, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return folderPlanTx(tx, id, layout)
}

func plannedOwnerTx(tx *sql.Tx, library, relativePath string) (string, error) {
	layouts, err := libraryLayouts(tx)
	if err != nil {
		return "", err
	}
	plan, err := folderPlanTx(tx, library, layouts[library])
	if err != nil {
		return "", err
	}
	if p, ok := plan[workmodel.NormalizePath(relativePath)]; ok {
		return workmodel.StableWorkID(library, p.Root), nil
	}
	return "", nil
}

func folderPlanTx(tx *sql.Tx, id string, layout LibraryLayout) (map[string]workmodel.Placement, error) {
	versions, err := libraryCountRevisions(tx, []string{id})
	if err != nil {
		return nil, err
	}
	cache := &folderPlanCache
	cache.Lock()
	if cache.owner != db {
		cache.owner = db
		cache.entries = make(map[string]cachedFolderPlan)
	}
	entry, found := cache.entries[id]
	cache.Unlock()
	if found && versions != nil && entry.revision == versions[id] && layout.SameGrouping(entry.layout) {
		return entry.plan, nil
	}
	rows, err := tx.Query(`SELECT coalesce(nullif(trim(relativePath),''),filename) FROM Comic WHERE libraryId=? AND type='comic'`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var rel string
		if err := rows.Scan(&rel); err != nil {
			return nil, err
		}
		if normalized := workmodel.NormalizePath(rel); normalized != "" {
			paths = append(paths, normalized)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	plan := workmodel.PlanFolders(paths, layout.Depth, layout.FolderRules)
	if versions != nil {
		layout.FolderRules = maps.Clone(layout.FolderRules)
		cache.Lock()
		if cache.owner == db && cache.entries[id].revision <= versions[id] {
			if len(cache.entries) >= 128 {
				clear(cache.entries)
			}
			cache.entries[id] = cachedFolderPlan{versions[id], layout, plan}
		}
		cache.Unlock()
	}
	return plan, nil
}
