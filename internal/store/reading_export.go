package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// ReadingExport 固定一次下载的账号与可见书库。按实际文件导出，不折叠作品或版本。
type ReadingExport struct {
	userID     string
	libraryIDs []string
}

func NewReadingExport(userID string) (*ReadingExport, error) {
	if userID == "" {
		return nil, errors.New("reading export requires a user")
	}
	ids, err := GetUserAccessibleLibraryIDs(userID)
	if err != nil {
		return nil, err
	}
	return &ReadingExport{userID: userID, libraryIDs: ids}, nil
}

// 每个查询都从可见的 Comic c 出发；无书库权限不是全库查询。
func (e *ReadingExport) scope() (string, []any) {
	if len(e.libraryIDs) == 0 {
		return "1=0", nil
	}
	return `c.libraryId IN (` + placeholders(len(e.libraryIDs)) + `)`, anyStrings(e.libraryIDs)
}

func walkExportRows(query string, args []any, visit func(*sql.Rows) error) error {
	rows, err := db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := visit(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Comics 按标题索引续查，关闭游标后再复用列表查询批量加载个人字段及关联。
func (e *ReadingExport) Comics(visit func(ComicListItem) error) error {
	opts := ComicListOptions{UserID: e.userID, LibraryIDs: e.libraryIDs, FilterLibraryIDs: true}
	var sortKey, title, id string
	for {
		where, args := e.scope()
		if id != "" {
			where += ` AND (c.titleSortKey, c.title, c.id) > (?, ?, ?)`
			args = append(args, sortKey, title, id)
		}
		ids := make([]string, 0, batchSize)
		positions := make(map[string]*float64)
		err := walkExportRows(`SELECT c.titleSortKey, c.title, c.id, u.positionRatio
			FROM Comic c LEFT JOIN UserComicState u ON u.comicId=c.id AND u.userId=?
			WHERE `+where+` `+TitleSortOrderSQL("c", "asc")+` LIMIT ?`,
			append(append([]any{e.userID}, args...), batchSize), func(rows *sql.Rows) error {
				var ratio *float64
				if err := rows.Scan(&sortKey, &title, &id, &ratio); err != nil {
					return err
				}
				ids = append(ids, id)
				if ratio != nil {
					positions[id] = ratio
				}
				return nil
			})
		if err != nil {
			return err
		}
		items, err := GetWorkPageComics(opts, ids)
		if err != nil {
			return err
		}
		for _, item := range items {
			item.PositionRatio = positions[item.ID]
			if err := visit(item); err != nil {
				return err
			}
		}
		if len(ids) < batchSize {
			return nil
		}
	}
}

func (e *ReadingExport) Tags(visit func(TagWithCount) error) error {
	where, args := e.scope()
	return walkExportRows(`SELECT t.id, t.name, t.color, COUNT(*) FROM Comic c
		JOIN ComicTag ct ON ct.comicId=c.id JOIN Tag t ON t.id=ct.tagId
		WHERE `+where+` GROUP BY t.id ORDER BY t.name`, args, func(rows *sql.Rows) error {
		var t TagWithCount
		if err := rows.Scan(&t.ID, &t.Name, &t.Color, &t.Count); err != nil {
			return err
		}
		return visit(t)
	})
}

func (e *ReadingExport) Categories(visit func(CategoryWithCount) error) error {
	where, args := e.scope()
	return walkExportRows(`SELECT cat.id, cat.name, cat.slug, cat.icon, COUNT(*) FROM Comic c
		JOIN ComicCategory cc ON cc.comicId=c.id JOIN Category cat ON cat.id=cc.categoryId
		WHERE `+where+` GROUP BY cat.id ORDER BY cat.sortOrder, cat.id`, args, func(rows *sql.Rows) error {
		var cat CategoryWithCount
		if err := rows.Scan(&cat.ID, &cat.Name, &cat.Slug, &cat.Icon, &cat.Count); err != nil {
			return err
		}
		return visit(cat)
	})
}

type ExportBookmark struct {
	ComicID  string          `json:"comicId"`
	Bookmark json.RawMessage `json:"bookmark"`
}

func (e *ReadingExport) Bookmarks(visit func(ExportBookmark) error) error {
	if !workTableExists("ReaderMark") {
		return nil
	}
	where, args := e.scope()
	return walkExportRows(`SELECT m.comicId, m.payload FROM ReaderMark m JOIN Comic c ON c.id=m.comicId
		WHERE `+where+` AND m.userId=? AND m.kind='comic' AND c.type='comic' AND m.payload IS NOT NULL
		ORDER BY m.comicId, m.id`, append(args, e.userID), func(rows *sql.Rows) error {
		var id string
		var payload []byte
		if err := rows.Scan(&id, &payload); err != nil {
			return err
		}
		return visit(ExportBookmark{ComicID: id, Bookmark: payload})
	})
}

func (e *ReadingExport) sessionScope() (string, []any) {
	where, args := e.scope()
	return ` FROM ReadingSession rs JOIN Comic c ON c.id=rs.comicId WHERE ` + where + ` AND rs.userId=?`, append(args, e.userID)
}

// Sessions 明细也包含尚未结束或时长为零的会话，不受统计摘要的限制。
func (e *ReadingExport) Sessions(visit func(RecentSessionItem) error) error {
	from, args := e.sessionScope()
	return walkExportRows(`SELECT rs.id, rs.comicId, c.title, rs.startedAt, rs.endedAt,
		rs.duration, rs.startPage, rs.endPage`+from+` ORDER BY `+normalizedSQLiteDateTimeExpr("rs.startedAt")+` DESC, rs.id DESC`, args, func(rows *sql.Rows) error {
		var s RecentSessionItem
		var start time.Time
		var end sql.NullTime
		if err := rows.Scan(&s.ID, &s.ComicID, &s.ComicTitle, &start, &end, &s.Duration, &s.StartPage, &s.EndPage); err != nil {
			return err
		}
		s.StartedAt = start.UTC().Format(time.RFC3339Nano)
		if end.Valid {
			v := end.Time.UTC().Format(time.RFC3339Nano)
			s.EndedAt = &v
		}
		return visit(s)
	})
}
