package store

func init() {
	Migrations = append(Migrations, Migration{
		Version:     64,
		Description: "Per-user chapter positions for multi-chapter archives",
		SQL: `CREATE TABLE IF NOT EXISTS UserChapterProgress (
			userId TEXT NOT NULL REFERENCES User(id) ON DELETE CASCADE ON UPDATE CASCADE,
			comicId TEXT NOT NULL REFERENCES Comic(id) ON DELETE CASCADE ON UPDATE CASCADE,
			unitId TEXT NOT NULL,
			startPage INTEGER NOT NULL CHECK(startPage >= 0),
			pageCount INTEGER NOT NULL CHECK(pageCount > 0),
			relativePage INTEGER NOT NULL CHECK(relativePage >= -1 AND relativePage < pageCount),
			lastReadAt DATETIME,
			PRIMARY KEY(userId, comicId, unitId)
		);`,
	})
}
