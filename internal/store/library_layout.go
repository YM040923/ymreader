package store

import (
	"database/sql"
	"errors"
	"maps"
	"strings"
)

func init() {
	Migrations = append(Migrations, Migration{
		Version: 56, Description: "Library grouping policies, layout snapshots and file edition choices",
		SQL: `CREATE TABLE IF NOT EXISTS LibraryLayout (
			libraryId TEXT PRIMARY KEY REFERENCES Library(id) ON DELETE CASCADE ON UPDATE CASCADE,
			depth INTEGER NOT NULL CHECK(depth BETWEEN 0 AND 8),
			editionScope TEXT NOT NULL CHECK(editionScope IN ('directory','library','global'))
		);
		CREATE TABLE IF NOT EXISTS LayoutSnapshot (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			libraryId TEXT NOT NULL REFERENCES Library(id) ON DELETE CASCADE ON UPDATE CASCADE,
			createdAt TEXT NOT NULL, depth INTEGER NOT NULL, editionScope TEXT NOT NULL,
			workCount INTEGER NOT NULL, fileCount INTEGER NOT NULL, payload TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS LayoutSnapshot_library ON LayoutSnapshot(libraryId, id DESC);
		CREATE TABLE IF NOT EXISTS EditionChoice (
			comicId TEXT PRIMARY KEY REFERENCES Comic(id) ON DELETE CASCADE ON UPDATE CASCADE,
			groupId TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS EditionChoice_group ON EditionChoice(groupId);
		CREATE TRIGGER IF NOT EXISTS edition_author AFTER UPDATE OF author ON Comic
		WHEN OLD.author IS NOT NEW.author AND NEW.libraryId IS NOT NULL BEGIN
			INSERT INTO LibraryCountRevision VALUES(NEW.libraryId,1) ON CONFLICT(libraryId) DO UPDATE SET revision=revision+1;
		END;
		CREATE TRIGGER IF NOT EXISTS edition_insert AFTER INSERT ON EditionChoice BEGIN
			UPDATE WorkRevision SET revision=revision+1 WHERE scope='';
		END;
		CREATE TRIGGER IF NOT EXISTS edition_update AFTER UPDATE ON EditionChoice BEGIN
			UPDATE WorkRevision SET revision=revision+1 WHERE scope='';
		END;
		CREATE TRIGGER IF NOT EXISTS edition_delete AFTER DELETE ON EditionChoice BEGIN
			UPDATE WorkRevision SET revision=revision+1 WHERE scope='';
		END;`,
	}, Migration{
		Version: 63, Description: "Per-folder comic grouping and refreshed work index",
		SQL: `CREATE TABLE IF NOT EXISTS FolderGrouping (
			libraryId TEXT NOT NULL REFERENCES Library(id) ON DELETE CASCADE ON UPDATE CASCADE,
			path TEXT NOT NULL, mode TEXT NOT NULL CHECK(mode IN ('single','separate')),
			PRIMARY KEY(libraryId,path)
		);
		UPDATE WorkShelfState SET ready=0, revision=revision+1;
		UPDATE LibraryCountRevision SET revision=revision+1;
		UPDATE WorkRevision SET revision=revision+1 WHERE scope='';`,
	})
}

type LibraryLayout struct {
	Depth        int               `json:"depth"`
	EditionScope string            `json:"editionScope"`
	FolderRules  map[string]string `json:"folderRules,omitempty"`
}

func (layout LibraryLayout) SameGrouping(other LibraryLayout) bool {
	return layout.Depth == other.Depth && maps.Equal(layout.FolderRules, other.FolderRules)
}

func (layout LibraryLayout) Valid() bool {
	return layout.Depth >= 0 && layout.Depth <= 8 &&
		(layout.EditionScope == "directory" || layout.EditionScope == "library" || layout.EditionScope == "global")
}

type layoutDB interface {
	Query(string, ...any) (*sql.Rows, error)
}

func libraryLayouts(q layoutDB) (map[string]LibraryLayout, error) {
	out := make(map[string]LibraryLayout)
	rows, err := q.Query(`SELECT libraryId, depth, editionScope FROM LibraryLayout`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table: LibraryLayout") {
			return out, nil
		}
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var l LibraryLayout
		if err := rows.Scan(&id, &l.Depth, &l.EditionScope); err != nil {
			return nil, err
		}
		out[id] = l
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rules, err := q.Query(`SELECT libraryId,path,mode FROM FolderGrouping`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table: FolderGrouping") {
			return out, nil
		}
		return nil, err
	}
	defer rules.Close()
	for rules.Next() {
		var id, path, mode string
		if err := rules.Scan(&id, &path, &mode); err != nil {
			return nil, err
		}
		l := out[id]
		if l.FolderRules == nil {
			l.FolderRules = make(map[string]string)
		}
		l.FolderRules[path] = mode
		out[id] = l
	}
	return out, rules.Err()
}

func LibraryLayouts() (map[string]LibraryLayout, error) {
	return libraryLayouts(db)
}

func EditionChoices(ids []string) (map[string]string, error) {
	if len(ids) == 0 || !workTableExists("EditionChoice") {
		return nil, nil
	}
	return queryWorkValues[string](ids, `SELECT comicId,groupId FROM EditionChoice WHERE comicId IN `)
}

func LayoutRevision() (int64, error) {
	var revision int64
	err := db.QueryRow(`SELECT revision FROM WorkRevision WHERE scope=''`).Scan(&revision)
	return revision, err
}

var ErrLayoutChanged = errors.New("书库结构已变化，请重新预览")

func SetEditionChoices(libraryID string, ids []string, group *string, revision int64) error {
	return runSerializedDBWrite("file-editions", func() error {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		res, err := tx.Exec(`UPDATE WorkRevision SET revision=revision WHERE scope='' AND revision=?`, revision)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return ErrLayoutChanged
		}
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM Comic WHERE libraryId=? AND id IN (`+placeholders(len(ids))+`)`, append([]any{libraryID}, anyStrings(ids)...)...).Scan(&count); err != nil {
			return err
		}
		if count != len(ids) {
			return ErrLayoutChanged
		}
		for _, id := range ids {
			if group == nil {
				_, err = tx.Exec(`DELETE FROM EditionChoice WHERE comicId=?`, id)
			} else {
				_, err = tx.Exec(`INSERT INTO EditionChoice (comicId,groupId) VALUES (?,?) ON CONFLICT(comicId) DO UPDATE SET groupId=excluded.groupId`, id, *group)
			}
			if err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`INSERT INTO LibraryCountRevision VALUES(?,1) ON CONFLICT(libraryId) DO UPDATE SET revision=revision+1`, libraryID); err != nil {
			return err
		}
		return tx.Commit()
	})
}
