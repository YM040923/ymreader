package store

import (
	"database/sql"
	"sort"
)

// Rebuild only derived ownership. Physical favorites, bookmarks and session history stay on the original comic.
func reconcileShelfOwners(tx *sql.Tx, libraryID string, entries []WorkShelfEntry) error {
	owners := make(map[string]string)
	for _, entry := range entries {
		for _, id := range entry.ComicIDs {
			owners[id] = entry.ID
		}
	}
	if len(owners) == 0 {
		return nil
	}
	manual := map[string]bool{}
	rows, err := tx.Query(`SELECT comicId,workId FROM WorkMembership WHERE libraryId=?`, libraryID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, owner string
		if err := rows.Scan(&id, &owner); err != nil {
			rows.Close()
			return err
		}
		manual[id] = true
		owners[id] = owner
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = tx.Query(`SELECT s.workId,j.value FROM WorkShelf s,json_each(s.comicIds) j WHERE s.libraryId=?`, libraryID)
	if err != nil {
		return err
	}
	prior := map[string]map[string]bool{}
	for rows.Next() {
		var from, comic string
		if err := rows.Scan(&from, &comic); err != nil {
			rows.Close()
			return err
		}
		to := owners[comic]
		if manual[comic] || to == "" || from == to {
			continue
		}
		if prior[to] == nil {
			prior[to] = map[string]bool{}
		}
		prior[to][from] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for to, sources := range prior {
		ids := make([]string, 0, len(sources))
		for from := range sources {
			ids = append(ids, from)
		}
		sort.Strings(ids)
		if err := carryWorkMetadata(tx, libraryID, to, ids, owners); err != nil {
			return err
		}
	}
	return relocateLayoutProgress(tx, libraryID, owners, entries)
}

// Never overwrite an edited destination or choose between competing metadata records.
func carryWorkMetadata(tx *sql.Tx, libraryID, to string, sources []string, owners map[string]string) error {
	const authored = `(metadataLocked=1 OR metadataSource<>'' OR author<>'' OR publisher<>'' OR description<>'' OR externalRating IS NOT NULL OR coverLocked=1 OR coverUrl<>'')`
	var source string
	conflict := false
	for _, from := range sources {
		var edited bool
		err := tx.QueryRow(`SELECT `+authored+` FROM LogicalWork WHERE id=? AND libraryId=?`, from, libraryID).Scan(&edited)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return err
		}
		if edited {
			if source != "" {
				conflict = true
			}
			source = from
		}
		for _, statement := range []string{
			`INSERT OR IGNORE INTO LogicalWorkTag(workId,tagId) SELECT ?,tagId FROM LogicalWorkTag WHERE workId=?`,
			`INSERT OR IGNORE INTO LogicalWorkCategory(workId,categoryId) SELECT ?,categoryId FROM LogicalWorkCategory WHERE workId=?`,
		} {
			_, err = tx.Exec(statement, to, from)
			if err != nil {
				return err
			}
		}
		if _, err = tx.Exec(`INSERT OR IGNORE INTO WorkPreference(workId,sortOrder,updatedAt) SELECT ?,sortOrder,updatedAt FROM WorkPreference WHERE workId=?`, to, from); err != nil {
			return err
		}
	}
	if conflict || source == "" {
		return nil
	}
	var cover string
	if err := tx.QueryRow(`SELECT COALESCE(coverComicId,'') FROM LogicalWork WHERE id=?`, source).Scan(&cover); err != nil {
		return err
	}
	fields := `author,publisher,year,description,language,genre,status,metadataSource,metadataLocked,externalRating,externalRatingMax,externalRatingSource,externalRatingUpdatedAt,scrapeStatus,lastScrapedAt,scrapeError`
	if cover == "" || owners[cover] == to {
		fields += `,coverSource,coverComicId,coverPage,coverUrl,coverAspectRatio,coverLocked`
	}
	_, err := tx.Exec(`UPDATE LogicalWork AS dest SET (`+fields+`,title,sortTitle)=(SELECT `+fields+`,CASE WHEN metadataLocked OR metadataSource<>'' THEN title ELSE dest.title END,CASE WHEN metadataLocked OR metadataSource<>'' THEN sortTitle ELSE dest.sortTitle END FROM LogicalWork WHERE id=?) WHERE dest.id=? AND dest.libraryId=? AND NOT `+authored, source, to, libraryID)
	return err
}
