package store

import (
	"database/sql"
	"encoding/json"
	"time"
)

type LayoutSnapshotInfo struct {
	LibraryLayout
	ID        string `json:"id"`
	CreatedAt string `json:"createdAt"`
	WorkCount int    `json:"workCount"`
	FileCount int    `json:"fileCount"`
}

type LayoutMetadata struct {
	Work       LogicalWork         `json:"metadata"`
	Tags       []Tag               `json:"tags"`
	Categories []ComicCategoryInfo `json:"categories"`
}

type LayoutArchive struct {
	LibraryLayout
	LibraryID string                    `json:"libraryId"`
	CreatedAt string                    `json:"createdAt"`
	Paths     map[string]string         `json:"files"`
	Owners    map[string]string         `json:"owners"`
	Manual    map[string]string         `json:"manual"`
	Works     map[string]LayoutMetadata `json:"works"`
}

type LayoutChange struct {
	Revision int64
	Before   LayoutArchive
	Count    int
	After    LibraryLayout
	Owners   map[string]string
	Seeds    []LogicalWorkSeed
	Entries  []WorkShelfEntry
	Metadata map[string]LayoutMetadata
}

type LibrarySnapshotSummary struct {
	ID        string               `json:"id"`
	Name      string               `json:"name"`
	Type      string               `json:"type"`
	Snapshots []LayoutSnapshotInfo `json:"snapshots"`
}

// Avoid running ownership reconciliation or loading snapshot payloads just to list backups.
func LibrarySnapshotIndex() ([]LibrarySnapshotSummary, error) {
	rows, err := db.Query(`SELECT l.id,l.name,l.type,s.id,s.createdAt,s.depth,s.editionScope,s.workCount,s.fileCount
		FROM Library l JOIN LayoutSnapshot s ON s.libraryId=l.id ORDER BY l.sortOrder,l.name,l.id,s.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []LibrarySnapshotSummary{}
	for rows.Next() {
		var lib LibrarySnapshotSummary
		var s LayoutSnapshotInfo
		if err := rows.Scan(&lib.ID, &lib.Name, &lib.Type, &s.ID, &s.CreatedAt, &s.Depth, &s.EditionScope, &s.WorkCount, &s.FileCount); err != nil {
			return nil, err
		}
		if len(items) == 0 || items[len(items)-1].ID != lib.ID {
			items = append(items, lib)
		}
		item := &items[len(items)-1]
		if len(item.Snapshots) < 10 {
			item.Snapshots = append(item.Snapshots, s)
		}
	}
	return items, rows.Err()
}

func LayoutSnapshots(id string) ([]LayoutSnapshotInfo, error) {
	rows, err := db.Query(`SELECT id,createdAt,depth,editionScope,workCount,fileCount FROM LayoutSnapshot WHERE libraryId=? ORDER BY id DESC LIMIT 10`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LayoutSnapshotInfo{}
	for rows.Next() {
		var s LayoutSnapshotInfo
		if err := rows.Scan(&s.ID, &s.CreatedAt, &s.Depth, &s.EditionScope, &s.WorkCount, &s.FileCount); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func ReadLayoutSnapshot(libraryID, snapshotID string) (LayoutArchive, error) {
	var encoded string
	var snapshot LayoutArchive
	if err := db.QueryRow(`SELECT payload FROM LayoutSnapshot WHERE libraryId=? AND id=?`, libraryID, snapshotID).Scan(&encoded); err != nil {
		return snapshot, err
	}
	if err := json.Unmarshal([]byte(encoded), &snapshot); err != nil {
		return snapshot, err
	}
	if snapshot.LibraryID != libraryID || !snapshot.LibraryLayout.Valid() {
		return snapshot, ErrLayoutChanged
	}
	return snapshot, nil
}

func LoadLayoutMetadata(ids []string) (map[string]LayoutMetadata, error) {
	out := make(map[string]LayoutMetadata, len(ids))
	for start := 0; start < len(ids); start += batchSize {
		batch := ids[start:min(len(ids), start+batchSize)]
		works, err := GetLogicalWorksByIDs(batch)
		if err != nil {
			return nil, err
		}
		tags, err := GetLogicalWorkTagsByWorkIDs(batch)
		if err != nil {
			return nil, err
		}
		categories, err := GetLogicalWorkCategoriesByWorkIDs(batch)
		if err != nil {
			return nil, err
		}
		for id, work := range works {
			out[id] = LayoutMetadata{work, tags[id], categories[id]}
		}
	}
	return out, nil
}

func saveLayoutMetadata(tx *sql.Tx, libraryID, id string, data LayoutMetadata, owners map[string]string) error {
	w := data.Work
	if w.LibraryID != libraryID {
		return ErrLayoutChanged
	}
	if w.CoverComicID != "" && owners[w.CoverComicID] != id {
		w.CoverComicID, w.CoverPage = "", nil
	}
	_, err := tx.Exec(`UPDATE LogicalWork SET title=?,sortTitle=?,author=?,publisher=?,year=?,description=?,language=?,genre=?,status=?,
		metadataSource=?,metadataLocked=?,externalRating=?,externalRatingMax=?,externalRatingSource=?,externalRatingUpdatedAt=?,
		coverSource=?,coverComicId=NULLIF(?,''),coverPage=?,coverUrl=?,coverAspectRatio=?,coverLocked=?,scrapeStatus=?,lastScrapedAt=?,scrapeError=?,updatedAt=?
		WHERE id=? AND libraryId=?`, w.Title, w.SortTitle, w.Author, w.Publisher, w.Year, w.Description, w.Language, w.Genre, w.Status,
		w.MetadataSource, w.MetadataLocked, w.ExternalRating, w.ExternalRatingMax, w.ExternalRatingSource, w.ExternalRatingUpdatedAt,
		w.CoverSource, w.CoverComicID, w.CoverPage, w.CoverURL, w.CoverAspectRatio, w.CoverLocked, w.ScrapeStatus, w.LastScrapedAt, w.ScrapeError, time.Now().UTC(), id, libraryID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM LogicalWorkTag WHERE workId=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM LogicalWorkCategory WHERE workId=?`, id); err != nil {
		return err
	}
	for _, tag := range data.Tags {
		if _, err := tx.Exec(`INSERT INTO Tag(name,color) VALUES(?,?) ON CONFLICT(name) DO NOTHING`, tag.Name, tag.Color); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO LogicalWorkTag(workId,tagId) SELECT ?,id FROM Tag WHERE name=?`, id, tag.Name); err != nil {
			return err
		}
	}
	for _, cat := range data.Categories {
		if _, err := tx.Exec(`INSERT INTO Category(name,slug,icon) VALUES(?,?,?) ON CONFLICT(slug) DO NOTHING`, cat.Name, cat.Slug, cat.Icon); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO LogicalWorkCategory(workId,categoryId) SELECT ?,id FROM Category WHERE slug=?`, id, cat.Slug); err != nil {
			return err
		}
	}
	return nil
}

// Read live cursors under the write lock; snapshots never contain personal data.
func relocateLayoutProgress(tx *sql.Tx, libraryID string, owners map[string]string, entries []WorkShelfEntry) error {
	byFile := map[string][]ShelfUnit{}
	for _, entry := range entries {
		for _, unit := range entry.Units {
			byFile[unit.ComicID] = append(byFile[unit.ComicID], unit)
		}
	}
	rows, err := tx.Query(`SELECT `+snapshotColumns()+` FROM UserWorkProgress WHERE workId IN (SELECT id FROM LogicalWork WHERE libraryId=?)`, libraryID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type cursorKey struct{ user, work string }
	latest := map[cursorKey]WorkProgressSnapshot{}
	var moved []WorkProgressSnapshot
	for rows.Next() {
		cursor, err := scanWorkProgress(rows)
		if err != nil {
			return err
		}
		owner := owners[cursor.ComicID]
		if owner == "" {
			continue
		}
		before := cursor
		cursor.WorkID = owner
		for _, unit := range byFile[cursor.ComicID] {
			if unit.Internal && cursor.AbsolutePage >= unit.Start && cursor.AbsolutePage < unit.Start+unit.Pages {
				cursor.UnitID, cursor.RelativePage = unit.ID, cursor.AbsolutePage-unit.Start
				break
			}
		}
		if before.WorkID != owner || before.UnitID != cursor.UnitID || before.RelativePage != cursor.RelativePage {
			moved = append(moved, before)
		}
		key := cursorKey{cursor.UserID, owner}
		if prev, ok := latest[key]; !ok || cursor.UpdatedAt.After(prev.UpdatedAt) || (cursor.UpdatedAt.Equal(prev.UpdatedAt) && cursor.ComicID < prev.ComicID) {
			latest[key] = cursor
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	affected := map[cursorKey]bool{}
	for _, cursor := range moved {
		if _, err := tx.Exec(`DELETE FROM UserWorkProgress WHERE userId=? AND workId=?`, cursor.UserID, cursor.WorkID); err != nil {
			return err
		}
		affected[cursorKey{cursor.UserID, owners[cursor.ComicID]}] = true
	}
	for key := range affected {
		p := latest[key]
		if _, err := tx.Exec(`INSERT INTO UserWorkProgress (`+snapshotColumns()+`) VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(userId,workId) DO UPDATE SET unitId=excluded.unitId,comicId=excluded.comicId,relativePage=excluded.relativePage,
			absolutePage=excluded.absolutePage,updatedAt=excluded.updatedAt,clientSessionId=excluded.clientSessionId,lastSequence=excluded.lastSequence`,
			p.UserID, p.WorkID, p.UnitID, p.ComicID, p.RelativePage, p.AbsolutePage, p.UpdatedAt, p.ClientSessionID, p.LastSequence); err != nil {
			return err
		}
	}
	return nil
}

func CommitLibraryLayout(change LayoutChange) error {
	old := change.Before
	id := old.LibraryID
	old.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	encoded, err := json.Marshal(old)
	if err != nil {
		return err
	}
	logicalWorkWriteMu.Lock()
	defer logicalWorkWriteMu.Unlock()
	return runSerializedDBWrite("library-layout", func() error {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		check, err := tx.Exec(`UPDATE WorkRevision SET revision=revision+1 WHERE scope='' AND revision=?`, change.Revision)
		if err != nil {
			return err
		}
		if n, err := check.RowsAffected(); err != nil || n != 1 {
			return ErrLayoutChanged
		}
		if _, err := tx.Exec(`INSERT INTO LayoutSnapshot(libraryId,createdAt,depth,editionScope,workCount,fileCount,payload) VALUES(?,?,?,?,?,?,?)`, id, old.CreatedAt, old.Depth, old.EditionScope, change.Count, len(old.Paths), string(encoded)); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM LayoutSnapshot WHERE libraryId=? AND id NOT IN (SELECT id FROM LayoutSnapshot WHERE libraryId=? ORDER BY id DESC LIMIT 10)`, id, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO LibraryLayout(libraryId,depth,editionScope) VALUES(?,?,?) ON CONFLICT(libraryId) DO UPDATE SET depth=excluded.depth,editionScope=excluded.editionScope`, id, change.After.Depth, change.After.EditionScope); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO LibraryCountRevision VALUES(?,1) ON CONFLICT(libraryId) DO UPDATE SET revision=revision+1`, id); err != nil {
			return err
		}
		if !old.SameGrouping(change.After) {
			if _, err := tx.Exec(`DELETE FROM FolderGrouping WHERE libraryId=?`, id); err != nil {
				return err
			}
			for folder, mode := range change.After.FolderRules {
				if _, err := tx.Exec(`INSERT INTO FolderGrouping(libraryId,path,mode) VALUES(?,?,?)`, id, folder, mode); err != nil {
					return err
				}
			}
			if err := upsertDetectedLogicalWorksTx(tx, change.Seeds); err != nil {
				return err
			}
			if err := writeShelfEntries(tx, id, change.Entries); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO WorkShelfState(libraryId,revision,ready) VALUES(?,1,1) ON CONFLICT(libraryId) DO UPDATE SET revision=revision+1,ready=1`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE LogicalWork SET missingSince=CURRENT_TIMESTAMP WHERE libraryId=? AND missingSince IS NULL
				AND id NOT IN (SELECT workId FROM WorkShelf WHERE libraryId=?) AND id NOT IN (SELECT workId FROM WorkMembership WHERE libraryId=?)`, id, id, id); err != nil {
				return err
			}
			if err := relocateLayoutProgress(tx, id, change.Owners, change.Entries); err != nil {
				return err
			}
		}
		for workID, meta := range change.Metadata {
			if err := saveLayoutMetadata(tx, id, workID, meta, change.Owners); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}
