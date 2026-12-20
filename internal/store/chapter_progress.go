package store

import (
	"database/sql"
	"fmt"
	"time"
)

type ChapterWindow struct {
	UnitID    string
	StartPage int
	PageCount int
}

// A negative relative page is explicitly unread, not an inferred earlier chapter.
type ChapterProgress struct {
	ChapterWindow
	RelativePage int
	LastReadAt   sql.NullTime
}

// Load in the same batches as the catalog, before work grouping and edition selection.
func loadChapterProgress(userID string, comics []ComicListItem, ids []string, idx map[string]int) error {
	if userID == "" || !workTableExists("UserChapterProgress") {
		return nil
	}
	for start := 0; start < len(ids); start += batchSize {
		batch := ids[start:min(start+batchSize, len(ids))]
		rows, err := db.Query(`SELECT comicId, unitId, startPage, pageCount, relativePage, lastReadAt
			FROM UserChapterProgress WHERE userId=? AND comicId IN (`+placeholders(len(batch))+`)`,
			append([]any{userID}, anyStrings(batch)...)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var p ChapterProgress
			if err := rows.Scan(&id, &p.UnitID, &p.StartPage, &p.PageCount, &p.RelativePage, &p.LastReadAt); err != nil {
				rows.Close()
				return err
			}
			item := &comics[idx[id]]
			if item.ChapterProgress == nil {
				item.ChapterProgress = make(map[string]ChapterProgress)
			}
			item.ChapterProgress[p.UnitID] = p
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// A Web whole-file reset/finish supersedes both the chapter exceptions and
// the old explicit cursor. Other files in the same work are not affected.
func resetUnitPositionsTx(tx *sql.Tx, userID string, comicID *string) error {
	if userID == "" {
		return nil
	}
	tables, err := existingTables(tx, []string{"UserChapterProgress", "UserWorkProgress"})
	if err != nil {
		return err
	}
	for _, table := range tables {
		query := `DELETE FROM UserChapterProgress WHERE userId=?`
		if table == "UserWorkProgress" {
			query = `DELETE FROM UserWorkProgress WHERE userId=?`
		}
		args := []any{userID}
		if comicID != nil {
			query += ` AND comicId=?`
			args = append(args, *comicID)
		}
		if _, err := tx.Exec(query, args...); err != nil {
			return err
		}
	}
	return nil
}

// Import the legacy file projection only once, from the transaction, never from
// the potentially stale HTTP catalog. Explicit completion does not read skipped books.
func prepareChaptersTx(tx *sql.Tx, input ReadingActivityInput) error {
	if input.TrackProgress && !input.CompleteUnit {
		// A pre-64 database can still accept the original ordinary page PATCH.
		// Never use that fallback for explicit completion or chapter deletion.
		tables, err := existingTables(tx, []string{"UserChapterProgress"})
		if err != nil || len(tables) == 0 {
			return err
		}
	}
	if input.WorkID == "" || input.UnitID == "" {
		return fmt.Errorf("missing chapter work cursor")
	}
	// Avoid re-inserting an entire long archive on every page turn. Refuse to
	// apply old offsets after a re-split instead of silently clearing another unit.
	windows := make(map[string]ChapterWindow, len(input.Chapters))
	for _, ch := range input.Chapters {
		windows[ch.UnitID] = ch
	}
	rows, err := tx.Query(`SELECT unitId, startPage, pageCount FROM UserChapterProgress WHERE userId=? AND comicId=?`, input.UserID, input.ComicID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ch ChapterWindow
		if err := rows.Scan(&ch.UnitID, &ch.StartPage, &ch.PageCount); err != nil {
			return err
		}
		if windows[ch.UnitID] != ch {
			return fmt.Errorf("archive chapter layout changed")
		}
		delete(windows, ch.UnitID)
	}
	if err := rows.Err(); err != nil || len(windows) == 0 {
		return err
	}
	var page int
	var readAt sql.NullTime
	var status string
	err = tx.QueryRow(`SELECT lastReadPage, lastReadAt, readingStatus FROM UserComicState
		WHERE userId=? AND comicId=?`, input.UserID, input.ComicID).Scan(&page, &readAt, &status)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO UserChapterProgress
		(userId, comicId, unitId, startPage, pageCount, relativePage, lastReadAt) VALUES (?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, ch := range windows {
		relative := -1
		var at sql.NullTime
		switch {
		case status == "finished" || readAt.Valid && page >= ch.StartPage+ch.PageCount-1:
			relative, at = ch.PageCount-1, readAt
		case readAt.Valid && page >= ch.StartPage:
			relative, at = page-ch.StartPage, readAt
		case input.TrackProgress && !input.CompleteUnit && input.Page >= ch.StartPage+ch.PageCount:
			// Retain the ordinary page PATCH's legacy forward projection.
			relative = ch.PageCount - 1
		}
		if _, err := stmt.Exec(input.UserID, input.ComicID, ch.UnitID, ch.StartPage, ch.PageCount, relative, at); err != nil {
			return err
		}
	}
	return nil
}

// Called only for accepted positions. File-only readers can also revisit a
// previously cleared chapter. An unread hole prevents whole-file completion.
func syncChapterPositionTx(tx *sql.Tx, comicID, userID string, page int, now time.Time, status string, workContext bool) (string, error) {
	tables, err := existingTables(tx, []string{"UserChapterProgress"})
	if err != nil || len(tables) == 0 {
		return status, err
	}
	result, err := tx.Exec(`UPDATE UserChapterProgress SET relativePage=?-startPage, lastReadAt=?
		WHERE userId=? AND comicId=? AND startPage<=? AND ?<startPage+pageCount`, page, now, userID, comicID, page, page)
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return status, err
	}
	if n != 1 {
		return "", fmt.Errorf("ambiguous chapter position")
	}
	if !workContext {
		// A file-only client has no work ID. Let the catalog derive its cursor
		// rather than replaying an obsolete explicit position in this archive.
		if _, err := tx.Exec(`DELETE FROM UserWorkProgress WHERE userId=? AND comicId=?`, userID, comicID); err != nil {
			return "", err
		}
	}
	var incomplete bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM UserChapterProgress
		WHERE userId=? AND comicId=? AND relativePage<pageCount-1)`, userID, comicID).Scan(&incomplete)
	if incomplete {
		return "reading", err
	}
	return "finished", err
}

// ClearReaderUnit removes just the requested chapter. Keep the existing cursor
// when it belongs to another book; otherwise resume the latest surviving page.
func ClearReaderUnit(input ReadingActivityInput) error {
	tx, err := writeDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	uid, cid := input.UserID, input.ComicID
	if uid == "" || cid == "" {
		return fmt.Errorf("missing progress owner")
	}
	var fallback ChapterProgress
	fallback.RelativePage = -1
	current := true
	if len(input.Chapters) > 0 {
		if err := prepareChaptersTx(tx, input); err != nil {
			return err
		}
		result, err := tx.Exec(`UPDATE UserChapterProgress SET relativePage=-1, lastReadAt=NULL
			WHERE userId=? AND comicId=? AND unitId=? AND startPage=? AND pageCount=?`,
			uid, cid, input.UnitID, input.UnitStartPage, input.UnitPageCount)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("chapter window not found")
		}
		err = tx.QueryRow(`SELECT lastReadPage>=? AND lastReadPage<? FROM UserComicState WHERE userId=? AND comicId=?`,
			input.UnitStartPage, input.UnitStartPage+input.UnitPageCount, uid, cid).Scan(&current)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		err = tx.QueryRow(`SELECT unitId, startPage, pageCount, relativePage, lastReadAt FROM UserChapterProgress
			WHERE userId=? AND comicId=? AND relativePage>=0 ORDER BY lastReadAt DESC, startPage DESC LIMIT 1`, uid, cid).
			Scan(&fallback.UnitID, &fallback.StartPage, &fallback.PageCount, &fallback.RelativePage, &fallback.LastReadAt)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
	}
	if current {
		page, status := 0, ""
		if fallback.RelativePage >= 0 {
			page, status = fallback.StartPage+fallback.RelativePage, "reading"
		}
		if _, err := tx.Exec(`UPDATE UserComicState SET lastReadPage=?, lastReadAt=?, readingStatus=? WHERE userId=? AND comicId=?`,
			page, fallback.LastReadAt, status, uid, cid); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE Comic SET lastReadPage=?, lastReadAt=?, readingStatus=? WHERE id=?`,
			page, fallback.LastReadAt, status, cid); err != nil {
			return err
		}
	} else {
		// Also invalidates the per-user catalog revision for a non-current DELETE.
		if _, err := tx.Exec(`UPDATE UserComicState SET readingStatus=CASE WHEN readingStatus='finished' THEN 'reading' ELSE readingStatus END
			WHERE userId=? AND comicId=?`, uid, cid); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE Comic SET readingStatus='reading' WHERE id=? AND readingStatus='finished'`, cid); err != nil {
			return err
		}
	}
	if input.WorkID != "" {
		result, err := tx.Exec(`DELETE FROM UserWorkProgress WHERE userId=? AND workId=? AND comicId=? AND unitId=?`,
			uid, input.WorkID, cid, input.UnitID)
		if err != nil {
			return err
		}
		removed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		resume := removed > 0
		if !resume && current && fallback.RelativePage >= 0 {
			// A file-only reader can have a position without an explicit work row.
			// Do not replace another volume's active cursor.
			_, err := getUserWorkProgressTx(tx, uid, input.WorkID)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
			resume = err == sql.ErrNoRows
		}
		if resume && fallback.RelativePage >= 0 {
			_, accepted, err := UpsertUserWorkProgressTx(tx, WorkProgressUpdate{
				UserID: uid, WorkID: input.WorkID, ComicID: cid, UnitID: fallback.UnitID,
				RelativePage: fallback.RelativePage, UnitStartPage: fallback.StartPage, UnitPageCount: fallback.PageCount,
				ClientSessionID: input.ClientSessionID, Sequence: input.Sequence,
			})
			if err != nil {
				return err
			}
			if !accepted {
				return fmt.Errorf("superseded resume position")
			}
		}
	}
	return tx.Commit()
}
