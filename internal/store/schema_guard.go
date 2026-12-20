package store

import (
	"database/sql"
	"fmt"
	"os"
)

// Check before enabling WAL, creating base tables, repairing indexes or applying migrations.
func CheckDatabase(path string) error {
	if path == ":memory:" {
		return nil
	}
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return nil
	}
	source, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer source.Close()
	return checkSchemaFamily(source)
}

func checkSchemaFamily(source *sql.DB) error {
	rows, err := source.Query(`SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		tables[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	const stop = "请为 YMReader 使用独立数据目录，保留原库并在备份副本上转换，不要直接更换镜像或修改迁移编号"
	for _, name := range []string{"UserBookmark", "UserHighlight", "UserReaderPreference", "LibraryDirSnapshot", "ComicSeriesCategory"} {
		if tables[name] {
			return fmt.Errorf("检测到 Nowen Reader 专用表 %s；%s", name, stop)
		}
	}
	if tables["_migrations"] {
		expected := make(map[int]string, len(Migrations))
		for _, m := range Migrations {
			expected[m.Version] = m.Description
		}
		history, err := source.Query(`SELECT version,description FROM _migrations WHERE version >= 40 ORDER BY version`)
		if err != nil {
			return err
		}
		defer history.Close()
		required := map[int]string{42: "WorkPreference", 44: "LogicalWork", 45: "UserWorkProgress", 49: "WorkMembership", 53: "WorkShelf", 54: "LibraryCountRevision", 55: "ReaderMark", 56: "LayoutSnapshot", 61: "Drive115Library", 63: "FolderGrouping", 64: "UserChapterProgress"}
		for history.Next() {
			var version int
			var description string
			if err := history.Scan(&version, &description); err != nil {
				return err
			}
			want, known := expected[version]
			if !known || version <= 54 && description != want {
				return fmt.Errorf("数据库迁移 %d 与当前 YMReader 版本不兼容；%s", version, stop)
			}
			if name := required[version]; name != "" && !tables[name] {
				return fmt.Errorf("数据库迁移 %d 缺少 %s；%s", version, name, stop)
			}
			if version == 53 && (!tables["WorkRevision"] || !tables["WorkShelfState"]) {
				return fmt.Errorf("数据库缺少作品索引状态；%s", stop)
			}
		}
		if err := history.Err(); err != nil {
			return err
		}
	}
	// Migration 41 removes these legacy collections; never run it over live records.
	for _, name := range []string{"ComicGroup", "ComicGroupItem", "ComicGroupSeries", "ComicGroupTag", "GroupCategory"} {
		if !tables[name] {
			continue
		}
		var populated bool
		if err := source.QueryRow(`SELECT EXISTS(SELECT 1 FROM "` + name + `")`).Scan(&populated); err != nil {
			return err
		}
		if populated {
			return fmt.Errorf("检测到旧版漫画合集，继续升级会丢失合集关系；%s", stop)
		}
	}
	return nil
}
