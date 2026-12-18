package store

import (
	"fmt"
	"strings"
)

func init() {
	Migrations = append(Migrations, Migration{
		Version:     54,
		Description: "Track library count revisions for physical files and manual work membership",
		SQL: `CREATE TABLE IF NOT EXISTS "LibraryCountRevision" (
			"libraryId" TEXT NOT NULL PRIMARY KEY,
			"revision" INTEGER NOT NULL
		);` + libraryCountTriggers("Comic", "libraryId", "id", "relativePath", "filename", "type", "contentType") +
			libraryCountTriggers("WorkMembership", "libraryId", "comicId", "workId"),
	})
}

func libraryCountTriggers(table string, columns ...string) string {
	changed := make([]string, len(columns))
	for i, column := range columns {
		changed[i] = fmt.Sprintf(`OLD."%[1]s" IS NOT NEW."%[1]s"`, column)
	}
	return fmt.Sprintf(`
		CREATE TRIGGER IF NOT EXISTS "%[1]s_count_insert" AFTER INSERT ON "%[1]s" WHEN NEW."libraryId" IS NOT NULL BEGIN
			INSERT INTO "LibraryCountRevision" VALUES (NEW."libraryId", 1)
			ON CONFLICT("libraryId") DO UPDATE SET "revision" = "revision" + 1;
		END;
		CREATE TRIGGER IF NOT EXISTS "%[1]s_count_delete" AFTER DELETE ON "%[1]s" WHEN OLD."libraryId" IS NOT NULL BEGIN
			INSERT INTO "LibraryCountRevision" VALUES (OLD."libraryId", 1)
			ON CONFLICT("libraryId") DO UPDATE SET "revision" = "revision" + 1;
		END;
		CREATE TRIGGER IF NOT EXISTS "%[1]s_count_update" AFTER UPDATE OF %[2]s ON "%[1]s"
		WHEN %[3]s BEGIN
			INSERT INTO "LibraryCountRevision" SELECT OLD."libraryId", 1
			WHERE OLD."libraryId" IS NOT NULL AND OLD."libraryId" IS NOT NEW."libraryId"
			ON CONFLICT("libraryId") DO UPDATE SET "revision" = "revision" + 1;
			INSERT INTO "LibraryCountRevision" SELECT NEW."libraryId", 1 WHERE NEW."libraryId" IS NOT NULL
			ON CONFLICT("libraryId") DO UPDATE SET "revision" = "revision" + 1;
		END;
	`, table, strings.Join(columns, ", "), strings.Join(changed, " OR "))
}
