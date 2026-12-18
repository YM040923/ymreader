package store

import (
	"database/sql"
	"time"
)

// A first-ever upload has no session sequence to compare against other devices.
func acceptOfflinePosition(tx *sql.Tx, input ReadingActivityInput) (bool, error) {
	at := *input.ReplayAtMs
	var fileTime sql.NullTime
	err := tx.QueryRow(`SELECT lastReadAt FROM UserComicState WHERE userId=? AND comicId=?`, input.UserID, input.ComicID).Scan(&fileTime)
	if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	valid := at > 0 && at <= time.Now().UnixMilli()
	if fileTime.Valid && (!valid || fileTime.Time.UnixMilli() >= at) {
		return false, nil
	}
	if input.WorkID != "" {
		current, err := getUserWorkProgressTx(tx, input.UserID, input.WorkID)
		if err != nil && err != sql.ErrNoRows {
			return false, err
		}
		if err == nil && (!valid || current.UpdatedAt.UnixMilli() >= at) {
			return false, nil
		}
	}
	return true, nil
}

func supersededWorkCursorForSessionTx(tx *sql.Tx, current UserWorkProgress, update WorkProgressUpdate) (bool, error) {
	if current.ClientSessionID == update.ClientSessionID {
		return update.Sequence <= current.LastSequence, nil
	}
	var active sql.NullTime
	var previousPage, sequence int
	var ended bool
	err := tx.QueryRow(`SELECT lastActiveAt, endPage, lastSequence, endedAt IS NOT NULL
		FROM ReadingSession WHERE userId=? AND clientSessionId=?`, update.UserID, update.ClientSessionID).
		Scan(&active, &previousPage, &sequence, &ended)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// A superseded reader must first reconnect, then actually turn a page to take over again.
	return ended || update.Sequence <= sequence || !active.Valid || current.UpdatedAt.After(active.Time) ||
		previousPage == update.UnitStartPage+update.RelativePage, nil
}
