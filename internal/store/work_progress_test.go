package store

import (
	"database/sql"
	"testing"
)

func setupWorkProgressTest(t *testing.T) {
	t.Helper()
	setupTestDB(t)

	if _, err := DB().Exec(`
		INSERT INTO "User" ("id", "username", "password") VALUES
			('progress-user', 'progress-user', 'password');
		INSERT INTO "Library" ("id", "name", "type", "rootPath") VALUES
			('progress-library', 'Progress', 'comic', '/progress');
		INSERT INTO "Comic" (
			"id", "filename", "title", "pageCount", "libraryId", "relativePath"
		) VALUES
			('progress-comic', '作品.zip', '作品', 200, 'progress-library', '作品.zip'),
			('other-comic', '其他.zip', '其他', 50, 'progress-library', '其他.zip');
		INSERT INTO "LogicalWork" (
			"id", "libraryId", "rootPath", "title", "sortTitle"
		) VALUES
			('work-progress', 'progress-library', '作品.zip', '作品', '作品'),
			('work-other', 'progress-library', '其他.zip', '其他', '其他');
	`); err != nil {
		t.Fatalf("seed work progress data: %v", err)
	}
}

func upsertWorkProgressForTest(t *testing.T, update WorkProgressUpdate) (UserWorkProgress, bool, error) {
	t.Helper()
	tx, err := DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	progress, applied, err := UpsertUserWorkProgressTx(tx, update)
	if err != nil {
		return UserWorkProgress{}, false, err
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return progress, applied, nil
}

func TestWorkProgressLateDeviceOnlyAddsTime(t *testing.T) {
	setupWorkProgressTest(t)
	write := func(session string, seq, page, seconds int, final bool) {
		t.Helper()
		_, err := RecordReadingActivityWithWork(ReadingActivityInput{
			UserID: "progress-user", ComicID: "progress-comic", WorkID: "work-progress", UnitID: "unit-a",
			ClientSessionID: session, Sequence: seq, RelativePage: page, UnitPageCount: 200,
			ActiveSeconds: seconds, TrackProgress: true, Finalize: final,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(page, seconds int) {
		t.Helper()
		cursor, err := GetUserWorkProgress("progress-user", "work-progress")
		if err != nil || cursor == nil || cursor.AbsolutePage != page {
			t.Fatalf("expected work page %d, got %+v, %v", page, cursor, err)
		}
		var saved, duration int
		if err := db.QueryRow(`SELECT lastReadPage,totalReadTime FROM UserComicState WHERE userId='progress-user' AND comicId='progress-comic'`).Scan(&saved, &duration); err != nil || saved != page || duration != seconds {
			t.Fatalf("file position=%d time=%d, want %d/%d: %v", saved, duration, page, seconds, err)
		}
	}
	write("tablet", 2, 10, 8, false)
	write("phone", 1, 50, 4, false)
	write("tablet", 2, 10, 8, false)
	check(50, 12)
	write("tablet", 3, 11, 10, false)
	check(50, 14)
	write("tablet", 4, 11, 12, false)
	check(50, 16)
	write("tablet", 5, 6, 14, false)
	check(6, 18)
	write("phone", 2, 51, 5, true)
	write("phone", 3, 53, 6, true)
	check(6, 20)
	write("tablet", 6, 2, 16, true)
	check(2, 22)
}

func TestOfflineFirstUploadPreservesNewerWorkAndFileAndCountsTimeOnce(t *testing.T) {
	setupWorkProgressTest(t)
	input := ReadingActivityInput{UserID: "progress-user", ComicID: "progress-comic", WorkID: "work-progress", UnitID: "unit-a",
		ClientSessionID: "current", Sequence: 1, RelativePage: 57, UnitPageCount: 200, ActiveSeconds: 10, TrackProgress: true}
	record := func(event ReadingActivityInput) ReadingActivityResult {
		t.Helper()
		result, err := RecordReadingActivityWithWork(event)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	current := record(input)
	old := current.WorkProgress.UpdatedAt.UnixMilli() - 60000
	input.ClientSessionID, input.RelativePage, input.ActiveSeconds = "offline", 4, 20
	input.ReplayAtMs = &old
	for i := 0; i < 2; i++ {
		result := record(input)
		if result.WorkProgress == nil || result.WorkProgress.AbsolutePage != 57 {
			t.Fatalf("stale cursor accepted: %+v", result)
		}
	}
	plain := input
	plain.WorkID, plain.UnitID, plain.ClientSessionID, plain.ActiveSeconds = "", "", "old-file", 3
	record(plain)
	var page, seconds int
	if err := db.QueryRow(`SELECT lastReadPage,totalReadTime FROM UserComicState WHERE userId=? AND comicId=?`, input.UserID, input.ComicID).Scan(&page, &seconds); err != nil || page != 57 || seconds != 33 {
		t.Fatalf("position=%d time=%d: %v", page, seconds, err)
	}
	input.ReplayAtMs, input.Sequence, input.RelativePage = nil, 2, 2
	if got := record(input); got.WorkProgress.AbsolutePage != 2 {
		t.Fatalf("intentional page turn blocked: %+v", got)
	}
}

func TestOfflineFirstReadCanSeedProgress(t *testing.T) {
	setupWorkProgressTest(t)
	at := int64(0)
	got, err := RecordReadingActivityWithWork(ReadingActivityInput{UserID: "progress-user", ComicID: "progress-comic", WorkID: "work-progress", UnitID: "unit-a",
		ClientSessionID: "legacy-outbox", Sequence: 3, RelativePage: 8, UnitPageCount: 200, TrackProgress: true, ReplayAtMs: &at})
	if err != nil || got.WorkProgress == nil || got.WorkProgress.AbsolutePage != 8 {
		t.Fatalf("first read: %+v %v", got, err)
	}
}

func TestWorkProgressPersistsCanonicalCursor(t *testing.T) {
	setupWorkProgressTest(t)

	progress, applied, err := upsertWorkProgressForTest(t, WorkProgressUpdate{
		UserID:          "progress-user",
		WorkID:          "work-progress",
		UnitID:          "unit-21",
		ComicID:         "progress-comic",
		RelativePage:    2,
		UnitStartPage:   120,
		UnitPageCount:   10,
		ClientSessionID: "session-a",
		Sequence:        7,
	})
	if err != nil {
		t.Fatalf("UpsertUserWorkProgressTx failed: %v", err)
	}
	if !applied {
		t.Fatal("first cursor update was not applied")
	}
	if progress.AbsolutePage != 122 || progress.RelativePage != 2 {
		t.Fatalf("canonical cursor = relative:%d absolute:%d, want 2/122", progress.RelativePage, progress.AbsolutePage)
	}

	stored, err := GetUserWorkProgress("progress-user", "work-progress")
	if err != nil {
		t.Fatalf("GetUserWorkProgress failed: %v", err)
	}
	if stored == nil || stored.UnitID != "unit-21" || stored.ComicID != "progress-comic" ||
		stored.RelativePage != 2 || stored.AbsolutePage != 122 ||
		stored.ClientSessionID != "session-a" || stored.LastSequence != 7 {
		t.Fatalf("stored cursor = %#v", stored)
	}
}

func TestWorkProgressAllowsCurrentSequenceRollbackButRejectsOlderSequence(t *testing.T) {
	setupWorkProgressTest(t)

	first := WorkProgressUpdate{
		UserID:          "progress-user",
		WorkID:          "work-progress",
		UnitID:          "unit-21",
		ComicID:         "progress-comic",
		RelativePage:    8,
		UnitStartPage:   120,
		UnitPageCount:   10,
		ClientSessionID: "session-a",
		Sequence:        10,
	}
	if _, applied, err := upsertWorkProgressForTest(t, first); err != nil || !applied {
		t.Fatalf("initial update = applied:%v err:%v", applied, err)
	}

	rollback := first
	rollback.UnitID = "unit-2"
	rollback.RelativePage = 1
	rollback.UnitStartPage = 10
	rollback.Sequence = 11
	if progress, applied, err := upsertWorkProgressForTest(t, rollback); err != nil || !applied {
		t.Fatalf("rollback update = %#v applied:%v err:%v", progress, applied, err)
	}

	late := first
	late.RelativePage = 9
	late.Sequence = 9
	progress, applied, err := upsertWorkProgressForTest(t, late)
	if err != nil {
		t.Fatalf("late update failed: %v", err)
	}
	if applied {
		t.Fatal("older sequence unexpectedly overwrote the current cursor")
	}
	if progress.UnitID != "unit-2" || progress.RelativePage != 1 || progress.AbsolutePage != 11 ||
		progress.LastSequence != 11 {
		t.Fatalf("cursor after late update = %#v", progress)
	}
}

func TestWorkProgressUsesManualMembershipForMergedAndSplitWorks(t *testing.T) {
	setupWorkProgressTest(t)

	if _, err := DB().Exec(`
		INSERT INTO "Comic" (
			"id", "filename", "title", "pageCount", "libraryId", "relativePath"
		) VALUES
			('merged-comic', 'merged/01.cbz', '合并章节', 50, 'progress-library', 'merged/01.cbz'),
			('split-comic', 'split/01.cbz', '拆分章节', 50, 'progress-library', 'split/01.cbz');
		INSERT INTO "LogicalWork" ("id", "libraryId", "rootPath", "title", "sortTitle") VALUES
			('work_manual_split', 'progress-library', '作品.zip` + "\x1f" + `work_manual_split', '拆分作品', '拆分作品');
		INSERT INTO "WorkMembership" ("comicId", "workId", "libraryId") VALUES
			('merged-comic', 'work-progress', 'progress-library'),
			('split-comic', 'work_manual_split', 'progress-library');
	`); err != nil {
		t.Fatalf("seed manual memberships: %v", err)
	}

	// A cross-directory comic merged into an automatic Work.
	if _, applied, err := upsertWorkProgressForTest(t, WorkProgressUpdate{
		UserID: "progress-user", WorkID: "work-progress", UnitID: "unit-merged",
		ComicID: "merged-comic", RelativePage: 4, UnitStartPage: 0, UnitPageCount: 10,
		ClientSessionID: "merged-session", Sequence: 1,
	}); err != nil || !applied {
		t.Fatalf("merged Work cursor = applied:%v err:%v", applied, err)
	}

	// A manual Split Work stores a marker suffix that cannot match its comics.
	if _, applied, err := upsertWorkProgressForTest(t, WorkProgressUpdate{
		UserID: "progress-user", WorkID: "work_manual_split", UnitID: "unit-split",
		ComicID: "split-comic", RelativePage: 5, UnitStartPage: 0, UnitPageCount: 10,
		ClientSessionID: "split-session", Sequence: 1,
	}); err != nil || !applied {
		t.Fatalf("manual Work cursor = applied:%v err:%v", applied, err)
	}
}

func TestWorkSourceFingerprintTracksManualMemberships(t *testing.T) {
	setupWorkProgressTest(t)

	before, err := GetWorkSourceFingerprint("", nil, false)
	if err != nil {
		t.Fatalf("fingerprint before membership: %v", err)
	}
	if _, err := DB().Exec(`
		INSERT INTO "WorkMembership" ("comicId", "workId", "libraryId")
		VALUES ('progress-comic', 'work-progress', 'progress-library')
	`); err != nil {
		t.Fatalf("insert manual membership: %v", err)
	}
	after, err := GetWorkSourceFingerprint("", nil, false)
	if err != nil {
		t.Fatalf("fingerprint after membership: %v", err)
	}
	if before == after {
		t.Fatal("manual membership did not invalidate the Work fingerprint")
	}
}

func TestComicPathBelongsToWorkMatchesArchiveStemRoots(t *testing.T) {
	// Works detected from a single archive are rooted at the file name without
	// its extension, which is what the scanner actually stores in LogicalWork.
	cases := []struct {
		comicPath string
		rootPath  string
		want      bool
	}{
		{"义妹生活.zip", "义妹生活", true},
		{"大奉打更人.ZIP", "大奉打更人", true},
		{"我为邪帝/第010话.cbz", "我为邪帝/第010话", true},
		{"久保同学不放过我/久保同学不放过我 - Vol. 006.cbz", "久保同学不放过我", true},
		{"恶魔X天使/第001话/", "恶魔X天使", true},
		{"作品.zip", "作品.zip", true},
		{"其他.zip", "作品.zip", false},
		{"其他.zip", "作品", false},
		{"国漫/义妹生活.zip", "日漫/义妹生活", false},
		{"义妹生活/readme.txt", "义妹生活", true},
	}
	for _, test := range cases {
		if got := comicPathBelongsToWork(test.comicPath, test.rootPath); got != test.want {
			t.Errorf("comicPathBelongsToWork(%q, %q) = %v, want %v", test.comicPath, test.rootPath, got, test.want)
		}
	}
}

func TestWorkProgressAcceptsSingleArchiveWorkRoot(t *testing.T) {
	setupWorkProgressTest(t)

	// Mirror production: the LogicalWork row carries the archive stem while the
	// Comic row keeps the ".zip" suffix.
	if _, err := DB().Exec(`
		INSERT INTO "Comic" ("id","filename","title","pageCount","libraryId","relativePath")
			VALUES ('archive-comic','义妹生活.zip','义妹生活',539,'progress-library','义妹生活.zip');
		INSERT INTO "LogicalWork" ("id","libraryId","rootPath","title","sortTitle")
			VALUES ('work-archive','progress-library','义妹生活','义妹生活','义妹生活');
	`); err != nil {
		t.Fatalf("seed archive work: %v", err)
	}

	progress, applied, err := upsertWorkProgressForTest(t, WorkProgressUpdate{
		UserID: "progress-user", WorkID: "work-archive", UnitID: "unit-archive-first",
		ComicID: "archive-comic", RelativePage: 0, UnitStartPage: 1, UnitPageCount: 30,
		ClientSessionID: "archive-session", Sequence: 1,
	})
	if err != nil || !applied {
		t.Fatalf("single archive cursor = applied:%v err:%v", applied, err)
	}
	if progress.AbsolutePage != 1 {
		t.Fatalf("absolute page = %d, want 1", progress.AbsolutePage)
	}
}

func TestWorkProgressRejectsInvalidRelationshipsAndPagesWithoutWriting(t *testing.T) {
	setupWorkProgressTest(t)

	tests := []struct {
		name   string
		update WorkProgressUpdate
	}{
		{
			name: "comic outside work root",
			update: WorkProgressUpdate{
				UserID: "progress-user", WorkID: "work-progress", UnitID: "unit-x",
				ComicID: "other-comic", RelativePage: 0, UnitStartPage: 0, UnitPageCount: 10,
				ClientSessionID: "invalid-a", Sequence: 1,
			},
		},
		{
			name: "relative page overflow",
			update: WorkProgressUpdate{
				UserID: "progress-user", WorkID: "work-progress", UnitID: "unit-x",
				ComicID: "progress-comic", RelativePage: 10, UnitStartPage: 120, UnitPageCount: 10,
				ClientSessionID: "invalid-b", Sequence: 1,
			},
		},
		{
			name: "absolute page overflow",
			update: WorkProgressUpdate{
				UserID: "progress-user", WorkID: "work-progress", UnitID: "unit-x",
				ComicID: "progress-comic", RelativePage: 5, UnitStartPage: 198, UnitPageCount: 10,
				ClientSessionID: "invalid-c", Sequence: 1,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := upsertWorkProgressForTest(t, test.update); err == nil {
				t.Fatal("invalid cursor update unexpectedly succeeded")
			}
		})
	}

	var count int
	if err := DB().QueryRow(`SELECT COUNT(*) FROM "UserWorkProgress"`).Scan(&count); err != nil && err != sql.ErrNoRows {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("invalid updates wrote %d cursor rows", count)
	}
}
