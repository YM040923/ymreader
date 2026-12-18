package store

import (
	"database/sql/driver"
	"strings"
	"time"

	"modernc.org/sqlite"
)

func shelfSortTime(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	raw, _ := args[0].(string)
	t := parseSQLiteTime(raw)
	if t.IsZero() {
		return "", nil
	}
	if args[1] == int64(1) {
		t = t.UTC()
	}
	return t.Format(time.RFC3339Nano), nil
}

func ShelfReadTime(raw string) *string {
	if raw == "" {
		return nil
	}
	s := strings.TrimSpace(raw)
	if parsed := parseSQLiteTime(s); !parsed.IsZero() {
		s = parsed.UTC().Format(time.RFC3339Nano)
	}
	return &s
}

const shelfSourceMetadata = `author<>'' OR publisher<>'' OR description<>'' OR genre<>'' OR metadataSource<>'' OR year IS NOT NULL OR externalRating IS NOT NULL OR coverImageUrl<>''`

// Tags and categories can change which physical volume wins a metadata tie.
const shelfMetadataSQL = `CASE WHEN EXISTS (
	SELECT 1 FROM json_each(s.comicIds) j CROSS JOIN Comic c INDEXED BY Comic_shelf_meta_idx
	WHERE c.id=j.value AND (` + shelfSourceMetadata + `)
) THEN (
	SELECT json_group_array(json_object('author',c.author,'publisher',c.publisher,'year',c.year,
		'description',c.description,'genre',c.genre,'language',c.language,'metadataSource',c.metadataSource,
		'coverImageUrl',c.coverImageUrl,'externalRating',c.externalRating,
		'hasTags',EXISTS(SELECT 1 FROM ComicTag t WHERE t.comicId=c.id),
		'hasCategories',EXISTS(SELECT 1 FROM ComicCategory k WHERE k.comicId=c.id)))
	FROM json_each(s.comicIds) j CROSS JOIN Comic c WHERE c.id=j.value
) END`

const shelfHeadingSQL = `(SELECT group_concat(t.title, char(10)) FROM json_each(s.headingIds) h
	CROSS JOIN WorkUnitTitle t WHERE t.unitId=h.value AND t.title<>'')`

func shelfReadingExpr(field, user string) (string, []any) {
	var driveFields, driveJoin string
	if field != "lastReadAt" && workTableExists("Drive115File") {
		driveFields = `,'driveSHA1',d.sha1,'driveUnavailable',d.available=0,'driveLayout',d.layout`
		driveJoin = ` LEFT JOIN Drive115File d ON d.comicId=c.id AND d.libraryId=s.libraryId`
	}
	data := `work_shelf_reading(?,s.libraryId,s.unitData,
		(SELECT editionScope FROM LibraryLayout WHERE libraryId=s.libraryId),
		(SELECT json_group_array(json_object('id',c.id,'filename',c.filename,'relativePath',coalesce(nullif(c.relativePath,''),c.filename),
			'author',c.author,'pageCount',c.pageCount,'fileSize',c.fileSize,'groupId',e.groupId,'readingStatus',u.readingStatus,
			'lastReadPage',u.lastReadPage,'readAt',u.lastReadAt` + driveFields + `))
		 FROM json_each(s.comicIds) j CROSS JOIN Comic c ON c.id=j.value` + driveJoin + `
		 LEFT JOIN EditionChoice e ON e.comicId=c.id LEFT JOIN UserComicState u ON u.comicId=c.id AND u.userId=?),
		(SELECT json_object('unitId',p.unitId,'comicId',p.comicId,'relativePage',p.relativePage,'absolutePage',p.absolutePage,'at',p.updatedAt)
		 FROM UserWorkProgress p WHERE p.userId=? AND p.workId=s.workId))`
	args := []any{field, user, user}
	if field == "pageCount" {
		return data, args
	}
	untouched := `NULL`
	if field == "readingStatus" {
		untouched = `'unread'`
	}
	return `CASE WHEN NOT EXISTS(SELECT 1 FROM UserWorkProgress p WHERE p.userId=? AND p.workId=s.workId)
		AND NOT EXISTS(SELECT 1 FROM json_each(s.comicIds) j CROSS JOIN UserComicState u
			WHERE u.userId=? AND u.comicId=j.value AND (u.lastReadAt IS NOT NULL OR u.lastReadPage>0 OR u.readingStatus<>''))
		THEN ` + untouched + ` ELSE ` + data + ` END`, append([]any{user, user}, args...)
}

func shelfDetailFilters(f WorkShelfFilters) (string, []any) {
	var sql string
	var args []any
	if f.DirectorySet {
		if f.Recursive {
			sql += ` AND (s.directory=? OR (s.directory>? AND s.directory<?))`
			args = append(args, f.Directory, f.Directory+"/", f.Directory+"0")
		} else {
			sql += ` AND s.directory=?`
			args = append(args, f.Directory)
		}
	}
	if f.ReadingStatus != "" {
		expr, values := shelfReadingExpr("readingStatus", f.UserID)
		sql += ` AND ` + expr + `=?`
		args = append(append(args, values...), strings.ToLower(f.ReadingStatus))
	}
	if f.Search != "" || f.MetaFilter == "with" || f.MetaFilter == "missing" {
		labels, headings := `NULL`, `NULL`
		if f.Search != "" {
			labels, headings = `s.unitText`, shelfHeadingSQL
		}
		sql += ` AND work_shelf_matches(?,?,` + labels + `,` + headings + `,s.baseTitle,` + shelfMetadataSQL + `,
			(SELECT json_object('title',m.title,'author',m.author,'publisher',m.publisher,'year',m.year,
			'description',m.description,'genre',m.genre,'metadataSource',m.metadataSource,
			'externalRating',m.externalRating,'coverUrl',m.coverUrl) FROM LogicalWork m WHERE m.id=s.workId))`
		args = append(args, strings.ToLower(f.Search), f.MetaFilter)
	}
	return sql, args
}

func shelfSortExpression(q WorkShelfQuery) (string, []any) {
	switch q.SortBy {
	case "addedAt":
		return `s.addedAt`, nil
	case "updatedAt":
		return `max(work_shelf_time(w.updatedAt,0), (SELECT max(work_shelf_time(c.updatedAt,1)) FROM json_each(s.comicIds) j CROSS JOIN Comic c WHERE c.id=j.value))`, nil
	case "custom":
		return `coalesce((SELECT sortOrder FROM WorkPreference WHERE workId=s.workId), (SELECT sortOrder FROM Comic WHERE id=json_extract(s.comicIds,'$[0]')))`, nil
	case "rating":
		return `(SELECT u.rating FROM json_each(s.comicIds) j CROSS JOIN UserComicState u WHERE u.userId=? AND u.comicId=j.value AND u.rating IS NOT NULL ORDER BY j.key LIMIT 1)`, []any{q.Filters.UserID}
	case "fileSize":
		return `(SELECT sum(c.fileSize) FROM json_each(s.comicIds) j CROSS JOIN Comic c WHERE c.id=j.value)`, nil
	case "pageCount", "lastReadAt":
		return shelfReadingExpr(q.SortBy, q.Filters.UserID)
	default:
		return `CASE WHEN TRIM(w.title) != '' THEN w.title ELSE s.baseTitle END COLLATE work_natural`, nil
	}
}
