package store

import "sync"

type CleanupSource struct {
	ID, LibraryID, Filename string
	Missing                 bool
}

func ListCleanupSources() ([]CleanupSource, error) {
	rows, err := db.Query(`SELECT id, coalesce(libraryId,''), filename, missingSince IS NOT NULL FROM Comic`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []CleanupSource
	for rows.Next() {
		var item CleanupSource
		if err := rows.Scan(&item.ID, &item.LibraryID, &item.Filename, &item.Missing); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

type FileStamp struct {
	Modified int64
	Root     string
}

type ScanStamp struct {
	LibraryID, Filename string
	Size                int64
	FileStamp
}

var stampPoll struct {
	sync.Mutex
	generation uint64
	after      string
}

func NextScanStampBatch(limit int) ([]ScanStamp, error) {
	if !workTableExists("ComicScanStamp") {
		return nil, nil
	}
	stampPoll.Lock()
	defer stampPoll.Unlock()
	if stampPoll.generation != databaseGeneration {
		stampPoll.after = ""
		stampPoll.generation = databaseGeneration
	}
	rows, err := db.Query(`SELECT s.comicId,c.libraryId,c.filename,c.fileSize,s.modified,s.sourceRoot
		FROM ComicScanStamp s JOIN Comic c ON c.id=s.comicId
		WHERE s.comicId>? ORDER BY s.comicId LIMIT ?`, stampPoll.after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []ScanStamp
	for rows.Next() {
		var item ScanStamp
		if err := rows.Scan(&stampPoll.after, &item.LibraryID, &item.Filename, &item.Size, &item.Modified, &item.Root); err != nil {
			return nil, err
		}
		batch = append(batch, item)
	}
	if len(batch) < limit {
		stampPoll.after = ""
	}
	return batch, rows.Err()
}

func init() {
	Migrations = append(Migrations, Migration{
		Version:     57,
		Description: "Keep the last successfully scanned source modification time",
		SQL: `CREATE TABLE IF NOT EXISTS ComicScanStamp (
			comicId TEXT PRIMARY KEY REFERENCES Comic(id) ON DELETE CASCADE ON UPDATE CASCADE,
			modified INTEGER NOT NULL
		);`,
	}, Migration{
		Version:     59,
		Description: "Track the selected physical root for files with identical relative paths",
		SQL:         `ALTER TABLE ComicScanStamp ADD COLUMN sourceRoot TEXT NOT NULL DEFAULT '';`,
	})
}

func ComicScanStamps(ids []string) (map[string]FileStamp, error) {
	if len(ids) == 0 || !workTableExists("ComicScanStamp") {
		return nil, nil
	}
	result := make(map[string]FileStamp, len(ids))
	for start := 0; start < len(ids); start += batchSize {
		batch := ids[start:min(start+batchSize, len(ids))]
		rows, err := db.Query(`SELECT comicId, modified, sourceRoot FROM ComicScanStamp WHERE comicId IN (`+placeholders(len(batch))+`)`, anyStrings(batch)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var stamp FileStamp
			if err := rows.Scan(&id, &stamp.Modified, &stamp.Root); err != nil {
				rows.Close()
				return nil, err
			}
			result[id] = stamp
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func SaveComicScanStamps(stamps map[string]FileStamp) error {
	if len(stamps) == 0 || !workTableExists("ComicScanStamp") {
		return nil
	}
	return runSerializedDBWrite("scan-stamps", func() error {
		tx, err := writeDB.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		stmt, err := tx.Prepare(`INSERT INTO ComicScanStamp(comicId,modified,sourceRoot)
			SELECT id,?,? FROM Comic WHERE id=? ON CONFLICT(comicId) DO UPDATE SET modified=excluded.modified,sourceRoot=excluded.sourceRoot`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for id, stamp := range stamps {
			if _, err := stmt.Exec(stamp.Modified, stamp.Root, id); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}
