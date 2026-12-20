package store

import (
	"database/sql"
	"encoding/json"
	"strings"
)

type WorkShelfEntry struct {
	ID         string
	BaseTitle  string
	AddedAt    string
	ComicIDs   []string
	Directory  string
	UnitText   string
	HeadingIDs []string
	Units      []ShelfUnit
}

type ShelfUnit struct {
	ID           string `json:"u"`
	ComicID      string `json:"c"`
	Start        int    `json:"s,omitempty"`
	Pages        int    `json:"p,omitempty"`
	Internal     bool   `json:"i,omitempty"`
	Supplement   bool   `json:"x,omitempty"`
	ArchivePages int    `json:"a,omitempty"`
}

func DirtyWorkShelves(libraryIDs []string) (map[string]int64, error) {
	if !workTableExists("WorkShelfState") {
		return nil, nil
	}
	query := `SELECT libraryId, revision FROM "WorkShelfState" WHERE ready = 0`
	if len(libraryIDs) > 0 {
		query += ` AND libraryId IN (` + placeholders(len(libraryIDs)) + `)`
	}
	rows, err := db.Query(query, anyStrings(libraryIDs)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]int64)
	for rows.Next() {
		var id string
		var revision int64
		if err := rows.Scan(&id, &revision); err != nil {
			return nil, err
		}
		result[id] = revision
	}
	return result, rows.Err()
}

func ReplaceWorkShelf(libraryID string, revision int64, entries []WorkShelfEntry) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Never publish a snapshot if a file moved during the scan.
	res, err := tx.Exec(`UPDATE "WorkShelfState" SET ready = 1 WHERE libraryId = ? AND revision = ? AND ready = 0`, libraryID, revision)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if err := reconcileShelfOwners(tx, libraryID, entries); err != nil {
		return err
	}
	if err := writeShelfEntries(tx, libraryID, entries); err != nil {
		return err
	}
	return tx.Commit()
}

func writeShelfEntries(tx *sql.Tx, libraryID string, entries []WorkShelfEntry) error {
	if _, err := tx.Exec(`DELETE FROM "WorkShelf" WHERE libraryId = ?`, libraryID); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO WorkShelf(workId,libraryId,baseTitle,addedAt,comicIds,position,directory,unitText,headingIds,unitData) VALUES (?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for position, entry := range entries {
		ids, err := json.Marshal(entry.ComicIDs)
		if err != nil {
			return err
		}
		headings, err := json.Marshal(entry.HeadingIDs)
		if err != nil {
			return err
		}
		units, err := json.Marshal(entry.Units)
		if err != nil {
			return err
		}
		if _, err := stmt.Exec(entry.ID, libraryID, entry.BaseTitle, entry.AddedAt, string(ids), position, entry.Directory, entry.UnitText, string(headings), string(units)); err != nil {
			return err
		}
	}
	return nil
}

type WorkShelfFilters struct {
	UserID        string
	Search        string
	ReadingStatus string
	MetaFilter    string
	Directory     string
	DirectorySet  bool
	Recursive     bool
	FavoriteUser  string
	Tags          []string
	Untagged      bool
	Category      string
	Uncategorized bool
}

type WorkShelfQuery struct {
	LibraryIDs []string
	WorkID     string
	SortBy     string
	Descending bool
	Offset     int
	Limit      int
	Filters    WorkShelfFilters
	After      *WorkShelfCursor
}

// Only reuse a cursor from the same scoped query and source fingerprint.
// Position is unique within the library (assigned by writeShelfEntries).
type WorkShelfCursor struct {
	LibraryID string
	Position  int
	AddedAt   string
	Offset    int
	Total     int
}

type WorkShelfPage struct {
	Total    int
	WorkIDs  []string
	ComicIDs []string
	Next     *WorkShelfCursor
}

// Position is the stable base order, before a user renames a Work.
func shelfOrder(q WorkShelfQuery) (string, error) {
	if len(q.LibraryIDs) != 1 {
		return "", nil
	}
	if q.SortBy == "addedAt" {
		if q.Descending {
			return `addedAt DESC, position`, nil
		}
		return `addedAt, position`, nil
	}
	if q.Descending || q.SortBy != "title" && q.SortBy != "" {
		return "", nil
	}
	// A validated continuation already established that no title was renamed.
	if q.After != nil {
		return `position`, nil
	}
	var renamed bool
	err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM WorkShelf s JOIN LogicalWork w ON w.id = s.workId
		WHERE s.libraryId = ? AND w.title != s.baseTitle AND TRIM(w.title) != '')`, q.LibraryIDs[0]).Scan(&renamed)
	if err != nil || renamed {
		return "", err
	}
	return `position`, nil
}

// Resolve names in Go: SQLite's built-in lower/NOCASE doesn't implement the
// Unicode matching used by workHasAnyTag and workHasCategory.
func shelfRelationFilter(f WorkShelfFilters, tags bool) (string, []any, error) {
	kind, column := "Category", "categoryId"
	lookup := `SELECT id, name, slug FROM Category`
	empty := f.Uncategorized
	wanted := make(map[string]bool, len(f.Tags))
	if tags {
		kind, column = "Tag", "tagId"
		lookup = `SELECT id, name, '' FROM Tag`
		empty = f.Untagged
		for _, tag := range f.Tags {
			wanted[strings.ToLower(strings.TrimSpace(tag))] = true
		}
		if empty && len(wanted) > 0 {
			return ` AND 0`, nil, nil
		}
	}
	logical := `SELECT 1 FROM LogicalWork` + kind + ` r WHERE r.workId = s.workId`
	physical := `SELECT 1 FROM json_each(s.comicIds) j CROSS JOIN Comic` + kind + ` r WHERE r.comicId = j.value`
	if empty && !tags {
		return ` AND NOT EXISTS (` + logical + `) AND NOT EXISTS (` + physical + `)`, nil, nil
	}
	rows, err := db.Query(lookup)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var ids []any
	category := strings.ToLower(f.Category)
	for rows.Next() {
		var id int64
		var name, slug string
		if err := rows.Scan(&id, &name, &slug); err != nil {
			return "", nil, err
		}
		if tags {
			name = strings.ToLower(strings.TrimSpace(name))
			// mergeTags drops blank physical names, but logical rows override as-is.
			if (empty && name == "") || wanted[name] {
				ids = append(ids, id)
			}
		} else if strings.EqualFold(name, category) || strings.EqualFold(slug, category) {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	if empty {
		if len(ids) > 0 {
			physical += ` AND r.tagId NOT IN (` + placeholders(len(ids)) + `)`
		}
		return ` AND NOT EXISTS (` + logical + `) AND NOT EXISTS (` + physical + `)`, ids, nil
	}
	if len(ids) == 0 {
		return ` AND 0`, nil, nil
	}
	match := ` AND r.` + column + ` IN (` + placeholders(len(ids)) + `)`
	// ApplyLogicalWorkMetadata replaces the physical union only if rows exist.
	return ` AND CASE WHEN EXISTS (` + logical + `) THEN EXISTS (` + logical + match +
		`) ELSE EXISTS (` + physical + match + `) END`, append(ids, ids...), nil
}

func shelfFilters(f WorkShelfFilters) (string, []any, error) {
	var filter string
	var args []any
	if f.FavoriteUser != "" {
		filter = ` AND EXISTS (SELECT 1 FROM json_each(s.comicIds) j CROSS JOIN UserComicState u
			WHERE u.userId = ? AND u.comicId = j.value AND u.isFavorite != 0)`
		args = append(args, f.FavoriteUser)
	}
	for _, tags := range []bool{true, false} {
		if tags && !f.Untagged && len(f.Tags) == 0 || !tags && !f.Uncategorized && f.Category == "" {
			continue
		}
		clause, values, err := shelfRelationFilter(f, tags)
		if err != nil {
			return "", nil, err
		}
		filter += clause
		args = append(args, values...)
	}
	detail, values := shelfDetailFilters(f)
	return filter + detail, append(args, values...), nil
}

// A nil page means the scope needs runtime grouping, not that the shelf is empty.
func GetWorkShelfPage(q WorkShelfQuery) (*WorkShelfPage, error) {
	if !workTableExists("WorkShelfState") {
		return nil, nil
	}
	filter := ""
	args := anyStrings(q.LibraryIDs)
	if len(args) > 0 {
		filter = ` AND libraryId IN (` + placeholders(len(args)) + `)`
	}
	var unavailable bool
	err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM "WorkShelfState" WHERE ready = 0`+filter+`)
		OR EXISTS (SELECT 1 FROM "WorkMembership" WHERE 1=1`+filter+`)`, append(args, args...)...).Scan(&unavailable)
	if err != nil || unavailable {
		return nil, err
	}
	if len(args) == 0 && q.WorkID == "" {
		var first, last string
		err := db.QueryRow(`SELECT COALESCE((SELECT MIN(libraryId) FROM WorkShelf), ''),
			COALESCE((SELECT MAX(libraryId) FROM WorkShelf), '')`).Scan(&first, &last)
		if err != nil {
			return nil, err
		}
		if first == last {
			q.LibraryIDs = []string{first}
			args = []any{first}
			filter = ` AND libraryId = ?`
		}
	}
	clause, values, err := shelfFilters(q.Filters)
	if err != nil {
		return nil, err
	}
	filter += clause
	args = append(args, values...)
	page := &WorkShelfPage{}
	if q.WorkID != "" {
		filter += ` AND workId = ?`
		args = append(args, q.WorkID)
	}
	if a := q.After; a != nil && (len(q.LibraryIDs) != 1 || a.LibraryID != q.LibraryIDs[0] ||
		q.WorkID != "" || a.Offset != q.Offset || a.Offset <= 0 || a.Offset >= a.Total) {
		q.After = nil
	}
	from := ` FROM WorkShelf s WHERE 1=1` + filter
	if q.After != nil {
		page.Total = q.After.Total
	} else if err := db.QueryRow(`SELECT COUNT(*)`+from, args...).Scan(&page.Total); err != nil {
		return nil, err
	}
	if q.Offset >= page.Total {
		return page, nil
	}
	order := ""
	seekable := false
	if q.WorkID == "" {
		order, err = shelfOrder(q)
		if err != nil {
			return nil, err
		}
		seekable = order != ""
		if !seekable {
			order, values = shelfSortExpression(q)
			args = append(args, values...)
			if q.Descending {
				order += ` DESC`
			}
			order += `, s.baseTitle COLLATE work_natural, s.workId`
			from = ` FROM (SELECT *` + from + `) s LEFT JOIN LogicalWork w ON w.id = s.workId`
		}
		order = ` ORDER BY ` + order
	}
	query := `SELECT s.workId, s.comicIds, s.position, s.addedAt` + from
	last := WorkShelfCursor{Total: page.Total}
	if a := q.After; a != nil && seekable {
		// Separate ranges keep the (libraryId, addedAt DESC, position) index
		// seekable even when thousands of files share a scan timestamp.
		boundary, value := ` AND position > ?`, any(a.Position)
		if q.SortBy == "addedAt" {
			same := query + ` AND addedAt = ? AND position > ? ORDER BY position LIMIT ?`
			if err := page.readRows(&last, same, append(args, a.AddedAt, a.Position, q.Limit)...); err != nil {
				return nil, err
			}
			boundary, value = ` AND addedAt > ?`, a.AddedAt
			if q.Descending {
				boundary = ` AND addedAt < ?`
			}
		}
		if remaining := q.Limit - len(page.WorkIDs); remaining > 0 {
			err = page.readRows(&last, query+boundary+order+` LIMIT ?`, append(args, value, remaining)...)
		}
	} else {
		err = page.readRows(&last, query+order+` LIMIT ? OFFSET ?`, append(args, q.Limit, q.Offset)...)
	}
	if err != nil {
		return nil, err
	}
	if seekable && len(page.WorkIDs) == q.Limit && q.Limit > 0 && q.Limit < page.Total-q.Offset {
		last.LibraryID, last.Offset = q.LibraryIDs[0], q.Offset+q.Limit
		page.Next = &last
	}
	return page, nil
}

func (page *WorkShelfPage) readRows(last *WorkShelfCursor, query string, args ...any) error {
	rows, err := db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, encoded string
		if err := rows.Scan(&id, &encoded, &last.Position, &last.AddedAt); err != nil {
			return err
		}
		var ids []string
		if err := json.Unmarshal([]byte(encoded), &ids); err != nil {
			return err
		}
		page.WorkIDs = append(page.WorkIDs, id)
		page.ComicIDs = append(page.ComicIDs, ids...)
	}
	return rows.Err()
}

type WorkShelfDirectory struct {
	Name         string
	WorkCount    int
	HasChildren  bool
	CoverURL     string
	CoverComicID string
}

type WorkDirectoryPage struct {
	Parent      string
	Page, Total int
	Directories []WorkShelfDirectory
}

func GetWorkDirectoryPage(libraryID, parent string, page, size int) (*WorkDirectoryPage, error) {
	if !workTableExists("WorkShelfState") {
		return nil, nil
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var ready bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM WorkShelfState WHERE libraryId=? AND ready=1)
		AND NOT EXISTS(SELECT 1 FROM WorkMembership WHERE libraryId=?)`, libraryID, libraryID).Scan(&ready)
	if err != nil || !ready {
		return nil, err
	}
	// Under binary collation '/' immediately precedes '0'; this range treats '%' and '_' literally.
	for parent != "" {
		var found bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM WorkShelf WHERE libraryId=? AND directory=?)
			OR EXISTS(SELECT 1 FROM WorkShelf WHERE libraryId=? AND directory>=? AND directory<?)`,
			libraryID, parent, libraryID, parent+"/", parent+"0").Scan(&found)
		if err != nil {
			return nil, err
		}
		if found {
			break
		}
		parent, page = parent[:max(0, strings.LastIndexByte(parent, '/'))], 1
	}
	result := &WorkDirectoryPage{Parent: parent}
	prefix, bounds := "", `directory>''`
	args := []any{libraryID}
	if parent != "" {
		prefix, bounds = parent+"/", `directory>=? AND directory<?`
		args = append(args, prefix, parent+"0")
	}
	args = append([]any{prefix}, args...)
	grouped := `WITH descendants AS (
		SELECT substr(directory,length(?)+1) AS rest, position FROM WorkShelf WHERE libraryId=? AND ` + bounds + `
	), children AS (
		SELECT substr(rest,1,instr(rest||'/','/')-1) AS name, count(*) AS works,
			max(instr(rest,'/')>0) AS nested, min(position) AS firstPos FROM descendants GROUP BY name
	) `
	if err := tx.QueryRow(grouped+`SELECT count(*) FROM children`, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.Page = min(page, 1+max(0, result.Total-1)/size)
	if result.Total == 0 {
		return result, nil
	}
	rows, err := tx.Query(grouped+`SELECT d.name,d.works,d.nested,s.workId,coalesce(w.coverUrl,'')<>'',
		coalesce(nullif(w.coverComicId,''),
			(SELECT c.id FROM json_each(s.comicIds) j CROSS JOIN Comic c WHERE c.id=j.value AND trim(c.coverImageUrl)<>'' ORDER BY j.key LIMIT 1),
			json_extract(s.unitData,'$[0].c'),'')
		FROM (SELECT * FROM children ORDER BY name COLLATE work_natural, name LIMIT ? OFFSET ?) d
		CROSS JOIN WorkShelf s ON s.libraryId=? AND s.position=d.firstPos
		LEFT JOIN LogicalWork w ON w.id=s.workId ORDER BY d.name COLLATE work_natural, d.name`,
		append(args, size, (result.Page-1)*size, libraryID)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d WorkShelfDirectory
		var workID string
		var customCover bool
		if err := rows.Scan(&d.Name, &d.WorkCount, &d.HasChildren, &workID, &customCover, &d.CoverComicID); err != nil {
			return nil, err
		}
		if customCover {
			d.CoverURL = BuildLogicalWorkCoverURL(workID)
		} else if d.CoverComicID != "" {
			d.CoverURL = BuildComicCoverURL(d.CoverComicID)
		}
		result.Directories = append(result.Directories, d)
	}
	return result, rows.Err()
}

// Start with the requested IDs, otherwise SQLite may scan every row of the same type.
func workPageSource(n int) string {
	return `(VALUES (?)` + strings.Repeat(`,(?)`, n-1) + `) AS page CROSS JOIN "Comic" c ON c."id" = page.column1`
}

func GetWorkPageComics(opts ComicListOptions, ids []string) ([]ComicListItem, error) {
	opts.Page, opts.PageSize = 0, 0
	items := make([]ComicListItem, 0, len(ids))
	for start := 0; start < len(ids); start += batchSize {
		opts.comicIDs = ids[start:min(start+batchSize, len(ids))]
		result, err := GetAllComics(opts)
		if err != nil {
			return nil, err
		}
		items = append(items, result.Comics...)
	}
	return items, nil
}

func GetWorkUnitTitles(ids []string) (map[string]string, error) {
	return queryWorkValues[string](ids, `SELECT unitId, title FROM "WorkUnitTitle" WHERE title != '' AND unitId IN `)
}
