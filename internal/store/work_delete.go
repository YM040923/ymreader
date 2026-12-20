package store

import (
	"fmt"
	"time"
)

func DeleteWorkComics(comicIDs, workIDs []string) (int64, error) {
	ids := uniqueWorkIDs(comicIDs)
	sources, err := GetComicSourceIdentities(ids)
	if err != nil {
		return 0, err
	}
	if len(sources) != len(ids) {
		return 0, fmt.Errorf("cannot preserve all Work source identities for record-only deletion")
	}
	return RemoveSelectedWorkRecords(sources, workIDs)
}

func RemoveSelectedWorkRecords(sources []ComicSourceIdentity, emptyWorkIDs []string) (int64, error) {
	return deleteWorkSources(sources, emptyWorkIDs, true)
}

// A subsequent upload at the same path must not be hidden from scans.
func DeleteRemovedWorkComics(sources []ComicSourceIdentity, emptyWorkIDs []string) (int64, error) {
	return deleteWorkSources(sources, emptyWorkIDs, false)
}

func deleteWorkSources(sources []ComicSourceIdentity, emptyWorkIDs []string, ignoreOnScan bool) (int64, error) {
	if len(sources) == 0 {
		return 0, nil
	}
	var deleted int64
	err := runSerializedDBWrite("delete-work-comics", func() error {
		if ignoreOnScan {
			if err := ensureIgnoredContentSchema(); err != nil {
				return err
			}
		}
		tx, err := writeDB.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()

		ids := make([]string, 0, len(sources))
		for _, source := range sources {
			// Do not clear a replacement row's progress if a scan or move
			// changed its source between resolution and database cleanup.
			var found int
			if err := tx.QueryRow(`SELECT 1 FROM "Comic" WHERE "id" = ? AND "libraryId" = ?
				AND COALESCE(NULLIF("relativePath", ''), "filename") = ?`,
				source.ID, source.LibraryID, source.RelativePath).Scan(&found); err != nil {
				return fmt.Errorf("verify Work source %s: %w", source.ID, err)
			}
			if ignoreOnScan {
				// The marker and record must commit or roll back together, without
				// removing any pre-existing marker on a failed delete.
				if _, err := tx.Exec(`INSERT INTO "LibraryIgnoredContent" ("libraryId", "relativePath")
					VALUES (?, ?) ON CONFLICT("libraryId", "relativePath") DO NOTHING`,
					source.LibraryID, source.RelativePath); err != nil {
					return err
				}
			}
			ids = append(ids, source.ID)
		}
		deleted, err = deleteComicsByIDBatches(tx, ids)
		if err != nil {
			return err
		}
		if deleted != int64(len(ids)) {
			return fmt.Errorf("incomplete Work record deletion")
		}
		now := time.Now().UTC()
		for _, workID := range uniqueWorkIDs(emptyWorkIDs) {
			if _, err := tx.Exec(`UPDATE "LogicalWork" SET "missingSince" = ?, "updatedAt" = ?
				WHERE "id" = ? AND "missingSince" IS NULL`, now, now, workID); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}
