package store

import (
	"strings"
	"unicode/utf8"
)

const comicSearchSchema = `CREATE VIRTUAL TABLE ComicFTS USING fts5(
	title, author, filename, description, seriesName, genre,
	content='Comic', content_rowid='rowid', tokenize='trigram'
)`

const comicSearchTriggers = `
CREATE TRIGGER IF NOT EXISTS Comic_ai_fts AFTER INSERT ON Comic BEGIN
	INSERT INTO ComicFTS(rowid,title,author,filename,description,seriesName,genre)
	VALUES(new.rowid,new.title,new.author,new.filename,new.description,new.seriesName,new.genre);
END;
CREATE TRIGGER IF NOT EXISTS Comic_ad_fts AFTER DELETE ON Comic BEGIN
	INSERT INTO ComicFTS(ComicFTS,rowid,title,author,filename,description,seriesName,genre)
	VALUES('delete',old.rowid,old.title,old.author,old.filename,old.description,old.seriesName,old.genre);
END;
CREATE TRIGGER IF NOT EXISTS Comic_au_fts AFTER UPDATE OF title,author,filename,description,seriesName,genre ON Comic
WHEN old.title IS NOT new.title OR old.author IS NOT new.author OR old.filename IS NOT new.filename
 OR old.description IS NOT new.description OR old.seriesName IS NOT new.seriesName OR old.genre IS NOT new.genre BEGIN
	INSERT INTO ComicFTS(ComicFTS,rowid,title,author,filename,description,seriesName,genre)
	VALUES('delete',old.rowid,old.title,old.author,old.filename,old.description,old.seriesName,old.genre);
	INSERT INTO ComicFTS(rowid,title,author,filename,description,seriesName,genre)
	VALUES(new.rowid,new.title,new.author,new.filename,new.description,new.seriesName,new.genre);
END;`

func hasComicTrigramIndex() bool {
	var sqlText string
	return db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='ComicFTS'`).Scan(&sqlText) == nil && strings.Contains(sqlText, "tokenize='trigram'")
}

// External-content FTS reports the source count even when its postings are empty.
func EnsureComicSearchIndex() (bool, error) {
	current := hasComicTrigramIndex()
	if current {
		var healthy bool
		err := db.QueryRow(`SELECT (SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name IN ('Comic_ai_fts','Comic_ad_fts','Comic_au_fts'))=3
			AND (SELECT count(*) FROM ComicFTS_docsize)=(SELECT count(*) FROM Comic)`).Scan(&healthy)
		if err == nil && healthy {
			return false, nil
		}
	}
	err := runSerializedDBWrite("comic-search-index", func() error {
		tx, err := writeDB.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, statement := range []string{
			`DROP TRIGGER IF EXISTS Comic_ai_fts`, `DROP TRIGGER IF EXISTS Comic_ad_fts`, `DROP TRIGGER IF EXISTS Comic_au_fts`,
			`DROP TABLE IF EXISTS ComicFTS`, comicSearchSchema, comicSearchTriggers,
			`INSERT INTO ComicFTS(ComicFTS) VALUES('rebuild')`,
		} {
			if _, err := tx.Exec(statement); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
	return err == nil, err
}

func comicSearchConditions(terms []string) ([]string, []any) {
	const fields = `lower(c.title||char(10)||c.author||char(10)||c.filename||char(10)||c.description||char(10)||c.seriesName||char(10)||c.genre)`
	var clauses, indexed []string
	var args []any
	ready := hasComicTrigramIndex()
	seen := make(map[string]bool)
	for _, term := range terms {
		term = strings.ToLower(term)
		if seen[term] {
			continue
		}
		seen[term] = true
		if strings.ContainsRune(term, 0) || len(seen) > 64 {
			return []string{"1=0"}, nil
		}
		if ready && utf8.RuneCountInString(term) >= 3 {
			indexed = append(indexed, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
		} else {
			clauses = append(clauses, `instr(`+fields+`,?)>0`)
			args = append(args, term)
		}
	}
	if len(indexed) > 0 {
		clauses = append(clauses, `c.rowid IN (SELECT rowid FROM ComicFTS WHERE ComicFTS MATCH ?)`)
		args = append(args, strings.Join(indexed, " AND "))
	}
	return clauses, args
}
