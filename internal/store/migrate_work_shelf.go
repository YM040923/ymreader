package store

import (
	"fmt"
	"strings"
)

func init() {
	statements := []string{
		`CREATE INDEX IF NOT EXISTS "Comic_library_types_idx" ON "Comic"("libraryId", "type", "contentType");`,
		`CREATE INDEX IF NOT EXISTS "Comic_resolved_path_idx" ON "Comic"(COALESCE("libraryId", ''), COALESCE(NULLIF("relativePath", ''), "filename"));`,
		`CREATE TABLE IF NOT EXISTS "WorkRevision" (scope TEXT PRIMARY KEY, revision INTEGER NOT NULL);`,
		`INSERT INTO "WorkRevision" VALUES ('', 0) ON CONFLICT DO NOTHING;`,
		`CREATE TABLE IF NOT EXISTS "WorkShelf" (
			workId TEXT PRIMARY KEY, libraryId TEXT NOT NULL, baseTitle TEXT NOT NULL,
			position INTEGER NOT NULL, addedAt TEXT NOT NULL, comicIds TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS "WorkShelf_library_idx" ON "WorkShelf"(libraryId, position);`,
		`CREATE INDEX IF NOT EXISTS "WorkShelf_added_idx" ON "WorkShelf"(libraryId, addedAt DESC, position);`,
		`CREATE TABLE IF NOT EXISTS "WorkShelfState" (
			libraryId TEXT PRIMARY KEY, revision INTEGER NOT NULL DEFAULT 1, ready INTEGER NOT NULL DEFAULT 0
		);`,
		`INSERT INTO "WorkShelfState" (libraryId) SELECT DISTINCT COALESCE(libraryId, '') FROM "Comic" WHERE type = 'comic' ON CONFLICT DO NOTHING;`,
	}
	for _, table := range []string{
		"Comic", "ComicTag", "ComicCategory", "Tag", "Category", "ComicSeries", "ComicSeriesTag",
		"LogicalWork", "LogicalWorkTag", "LogicalWorkCategory", "WorkPreference", "WorkUnitTitle",
		"WorkMembership", "UserComicState", "UserWorkProgress", "Library", "library_root_paths",
	} {
		for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
			body := `UPDATE "WorkRevision" SET revision = revision + 1 WHERE scope = '';`
			if table == "UserComicState" || table == "UserWorkProgress" {
				body = revisionTriggerBody(event, `INSERT INTO "WorkRevision" SELECT 'user:' || %s.userId, 1 WHERE %s ON CONFLICT(scope) DO UPDATE SET revision = revision + 1;`, "userId")
			}
			statements = append(statements, fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS "revision_%s_%s" AFTER %s ON "%s" BEGIN %s END;`, table, event, event, table, body))
		}
	}
	for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
		when := ` WHEN NEW.type = 'comic'`
		switch event {
		case "DELETE":
			when = ` WHEN OLD.type = 'comic'`
		case "UPDATE":
			when = ` WHEN (OLD.type = 'comic' OR NEW.type = 'comic') AND (
				OLD.id IS NOT NEW.id OR OLD.libraryId IS NOT NEW.libraryId OR OLD.type IS NOT NEW.type
				OR OLD.relativePath IS NOT NEW.relativePath OR OLD.filename IS NOT NEW.filename
				OR OLD.title IS NOT NEW.title OR OLD.addedAt IS NOT NEW.addedAt)`
		}
		body := revisionTriggerBody(event, `INSERT INTO "WorkShelfState" (libraryId) SELECT COALESCE(%s.libraryId, '') WHERE %s ON CONFLICT(libraryId) DO UPDATE SET revision = revision + 1, ready = 0;`, "libraryId")
		statements = append(statements, fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS "shelf_%s" AFTER %s ON "Comic"%s BEGIN %s END;`, event, event, when, body))
	}
	Migrations = append(Migrations, Migration{
		Version: 53, Description: "Index automatic Work pages and track committed catalog changes",
		SQL: strings.Join(statements, "\n"),
	}, Migration{
		Version: 60, Description: "Index work directories, chapter text and archive page boundaries",
		SQL: `ALTER TABLE WorkShelf ADD COLUMN directory TEXT NOT NULL DEFAULT '';
		ALTER TABLE WorkShelf ADD COLUMN unitText TEXT NOT NULL DEFAULT '';
		ALTER TABLE WorkShelf ADD COLUMN headingIds TEXT NOT NULL DEFAULT '[]';
		ALTER TABLE WorkShelf ADD COLUMN unitData TEXT NOT NULL DEFAULT '[]';
		CREATE INDEX IF NOT EXISTS WorkShelf_directory_idx ON WorkShelf(libraryId, directory, position);
		CREATE INDEX IF NOT EXISTS Comic_shelf_meta_idx ON Comic(id) WHERE ` + shelfSourceMetadata + `;
		UPDATE WorkShelfState SET ready=0, revision=revision+1;
		CREATE TRIGGER IF NOT EXISTS shelf_archive_stamp AFTER UPDATE ON ComicScanStamp
		WHEN EXISTS (SELECT 1 FROM Comic WHERE id=NEW.comicId AND type='comic' AND lower(substr(filename,-4)) IN ('.zip','.cbz')) BEGIN
			UPDATE WorkShelfState SET ready=0, revision=revision+1 WHERE libraryId=(SELECT libraryId FROM Comic WHERE id=NEW.comicId);
			UPDATE WorkRevision SET revision=revision+1 WHERE scope='';
		END;`,
	})
}

func revisionTriggerBody(event, statement, column string) string {
	switch event {
	case "INSERT":
		return fmt.Sprintf(statement, "NEW", "1")
	case "DELETE":
		return fmt.Sprintf(statement, "OLD", "1")
	default:
		// A move affects both the old and new scopes.
		return fmt.Sprintf(statement, "NEW", "1") + " " + fmt.Sprintf(statement, "OLD", "OLD."+column+" IS NOT NEW."+column)
	}
}
