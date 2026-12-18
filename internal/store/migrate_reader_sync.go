package store

func init() {
	Migrations = append(Migrations, Migration{
		Version:     55,
		Description: "Account reader preferences, bookmarks and within-chapter progress",
		SQL: `ALTER TABLE "UserComicState" ADD COLUMN "positionRatio" REAL;
		CREATE TRIGGER IF NOT EXISTS "UserComicState_clearPosition" AFTER UPDATE OF "lastReadPage", "lastReadAt" ON "UserComicState"
		WHEN NEW."positionRatio" IS NOT NULL AND (NEW."lastReadPage" != OLD."lastReadPage" OR NEW."lastReadAt" IS NULL) BEGIN
			UPDATE "UserComicState" SET "positionRatio" = NULL WHERE "userId" = NEW."userId" AND "comicId" = NEW."comicId";
		END;
		CREATE TABLE IF NOT EXISTS "ReaderMark" (
			"userId" TEXT NOT NULL REFERENCES "User"("id") ON DELETE CASCADE ON UPDATE CASCADE,
			"comicId" TEXT NOT NULL REFERENCES "Comic"("id") ON DELETE CASCADE ON UPDATE CASCADE,
			"kind" TEXT NOT NULL, "id" TEXT NOT NULL, "payload" TEXT, "updatedAt" INTEGER NOT NULL,
			PRIMARY KEY ("userId", "comicId", "kind", "id")
		);
		CREATE TABLE IF NOT EXISTS "ReaderPreferences" (
			"userId" TEXT NOT NULL REFERENCES "User"("id") ON DELETE CASCADE ON UPDATE CASCADE,
			"kind" TEXT NOT NULL, "scope" TEXT NOT NULL, "payload" TEXT NOT NULL,
			PRIMARY KEY ("userId", "kind", "scope")
		);`,
	})
}
