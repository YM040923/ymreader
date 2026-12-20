package store

import (
	"database/sql"
	"strings"
	"time"
)

type ShelfFile struct {
	ID           string      `json:"id"`
	LibraryID    string      `json:"libraryId"`
	Title        string      `json:"title"`
	RelativePath string      `json:"relativePath"`
	Format       string      `json:"format"`
	Type         string      `json:"type"`
	FileSize     int64       `json:"fileSize"`
	PageCount    int         `json:"pageCount"`
	LastReadPage int         `json:"lastReadPage"`
	LastReadAt   *string     `json:"lastReadAt"`
	CoverURL     string      `json:"coverUrl"`
	WorkID       string      `json:"workId,omitempty"`
	UnitID       string      `json:"unitId,omitempty"`
	EditionMode  string      `json:"editionMode"`
	Editions     []ShelfFile `json:"editions,omitempty"`
	Author       string      `json:"author"`
	AddedAt      string      `json:"addedAt"`
	Filename     string      `json:"-"`
	GroupID      sql.NullString `json:"-"`
}

type ShelfFileQuery struct {
	Libraries []string
	UserID, Kind, SortBy, SortOrder, Search, Focus string
	Directory *string
	Page, Size int
}

// The physical view only loads the requested page. Edition groups are paged after folding.
func ListShelfFiles(q ShelfFileQuery) ([]ShelfFile, int, int, error) {
	empty := []ShelfFile{}
	if len(q.Libraries) == 0 {
		return empty, 0, 1, nil
	}
	const rel = `replace(coalesce(nullif(c.relativePath,''), c.filename),'\','/')`
	base := ` FROM Comic c LEFT JOIN UserComicState u ON u.comicId=c.id AND u.userId=?
		LEFT JOIN EditionChoice e ON e.comicId=c.id WHERE c.libraryId IN (`+placeholders(len(q.Libraries))+`)`
	args := append([]any{q.UserID}, anyStrings(q.Libraries)...)
	if q.Kind != "" {
		base += ` AND c.type=?`
		args = append(args, q.Kind)
	}
	if q.Directory != nil {
		prefix := *q.Directory
		if prefix != "" {
			prefix += "/"
		}
		base += ` AND substr(`+rel+`,1,length(?))=? AND instr(substr(rtrim(`+rel+`,'/'),length(?)+1),'/')=0 AND length(rtrim(`+rel+`,'/'))>length(?)`
		args = append(args, prefix, prefix, prefix, prefix)
	}
	for _, term := range strings.Fields(q.Search) {
		base += ` AND instr(lower(c.title||' '||c.author||' '||`+rel+`),lower(?))>0`
		args = append(args, term)
	}
	order := `c.title COLLATE work_natural`
	switch q.SortBy {
	case "fileSize":
		order = `c.fileSize`
	case "addedAt":
		order = `c.addedAt`
	case "updatedAt":
		order = `c.updatedAt`
	case "pageCount":
		order = `c.pageCount`
	case "lastReadAt":
		order = `u.lastReadAt`
	case "path", "filename":
		order = rel + ` COLLATE work_natural`
	case "random":
		order = `random()`
	}
	if q.SortOrder == "desc" {
		order += " DESC"
	}
	order += `, c.id`
	page, total := max(q.Page, 1), 0
	if q.Size > 0 {
		if err := db.QueryRow(`SELECT count(*)`+base, args...).Scan(&total); err != nil {
			return nil, 0, 0, err
		}
		if q.Focus != "" && q.SortBy != "random" {
			var row int
			err := db.QueryRow(`SELECT n FROM (SELECT c.id,row_number() OVER (ORDER BY `+order+`) AS n`+base+`) WHERE id=?`, append(args, q.Focus)...).Scan(&row)
			if err == nil {
				page = 1 + (row-1)/q.Size
			} else if err != sql.ErrNoRows {
				return nil, 0, 0, err
			}
		}
		page = min(page, 1+max(0, total-1)/q.Size)
	}
	query := `SELECT c.id,c.libraryId,c.title,`+rel+`,c.filename,c.type,c.fileSize,c.pageCount,c.author,
		coalesce(u.lastReadPage,0),u.lastReadAt,e.groupId,c.addedAt`+base+` ORDER BY `+order
	if q.Size > 0 {
		query += ` LIMIT ? OFFSET ?`
		args = append(args, q.Size, (page-1)*q.Size)
	}
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	files := empty
	for rows.Next() {
		var file ShelfFile
		var read sql.NullTime
		var added time.Time
		if err := rows.Scan(&file.ID, &file.LibraryID, &file.Title, &file.RelativePath, &file.Filename, &file.Type, &file.FileSize, &file.PageCount, &file.Author, &file.LastReadPage, &read, &file.GroupID, &added); err != nil {
			return nil, 0, 0, err
		}
		file.AddedAt = added.UTC().Format(time.RFC3339Nano)
		if read.Valid {
			s := read.Time.UTC().Format(time.RFC3339Nano)
			file.LastReadAt = &s
		}
		files = append(files, file)
	}
	if q.Size == 0 {
		total = len(files)
	}
	return files, total, page, rows.Err()
}
