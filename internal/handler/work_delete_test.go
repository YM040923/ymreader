package handler

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func setupWorkDeleteTest(t *testing.T) (*gin.Engine, string, string) {
	t.Helper()
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	cookie := registerAndLogin(t, r)
	root := t.TempDir()
	createWorkDeleteLibrary(t, "books", root)
	return r, cookie, root
}

func createWorkDeleteLibrary(t *testing.T, id, root string, extra ...string) {
	t.Helper()
	if err := store.CreateLibrary(&model.Library{
		ID: id, Name: id, Type: "comic", Enabled: true, DefaultAccess: "private",
		RootPath: root, RootPaths: extra, ScanEnabled: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func writeWorkDeleteFile(t *testing.T, root, relative string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("book"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func workDeleteIDs(t *testing.T, r *gin.Engine, cookie string) map[string]string {
	t.Helper()
	ids := make(map[string]string)
	for _, work := range fetchWorksForTest(t, r, cookie, "") {
		for _, unit := range work.Units {
			ids[unit.ComicID] = work.ID
		}
	}
	return ids
}

type workDeleteResponse struct {
	Success       bool     `json:"success"`
	Code          string   `json:"code"`
	Error         string   `json:"error"`
	DeletedFiles  int      `json:"deletedFiles"`
	DeletedCount  int      `json:"deletedCount"`
	FailedCount   int      `json:"failedCount"`
	AffectedWorks int      `json:"affectedWorks"`
	FileErrors    []string `json:"fileErrors"`
}

func postWorkDelete(t *testing.T, r *gin.Engine, cookie string, body gin.H, status int) workDeleteResponse {
	t.Helper()
	response := performAuthedRequest(r, http.MethodPost, "/api/works/batch", body, cookie)
	var result workDeleteResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || response.Code != status ||
		result.Success != (status == http.StatusOK) || (!result.Success && result.Error == "") {
		t.Fatalf("delete status=%d want=%d body=%s err=%v", response.Code, status, response.Body.String(), err)
	}
	return result
}

func TestWorkDeleteManualPartialPreservesMembershipAndProgress(t *testing.T) {
	r, cookie, root := setupWorkDeleteTest(t)
	createOPDSHandlerComic(t, "a", "A/01.cbz", "comic", "books")
	createOPDSHandlerComic(t, "b", "B/02.cbz", "comic", "books")
	createOPDSHandlerComic(t, "other", "Other/03.cbz", "comic", "books")
	a := writeWorkDeleteFile(t, root, "A/01.cbz")
	other := writeWorkDeleteFile(t, root, "Other/03.cbz")
	ids := workDeleteIDs(t, r, cookie)
	merge := performAuthedRequest(r, http.MethodPost, "/api/works/merge", gin.H{
		"workIds": []string{ids["a"], ids["b"]},
	}, cookie)
	if merge.Code != http.StatusOK {
		t.Fatalf("merge: %d %s", merge.Code, merge.Body.String())
	}
	userID := storeTestAdminUserID(t)
	if _, err := store.DB().Exec(`INSERT INTO "UserComicState" ("userId", "comicId", "lastReadPage")
		SELECT ?, "id", 7 FROM "Comic"`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO "ReadingSession" ("userId", "comicId", "duration")
		SELECT ?, "id", 42 FROM "Comic"`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO "UserWorkProgress" ("userId", "workId", "unitId", "comicId", "relativePage", "absolutePage")
		VALUES (?, ?, 'unit-b', 'b', 7, 7)`, userID, ids["a"]); err != nil {
		t.Fatal(err)
	}
	checkRecords := func(wantA int) {
		t.Helper()
		for id, want := range map[string]int{"a": wantA, "b": 1, "other": 1} {
			var rows int
			err := store.DB().QueryRow(`SELECT COUNT(*) FROM "Comic" c
				JOIN "UserComicState" s ON c."id" = s."comicId"
				JOIN "ReadingSession" r ON c."id" = r."comicId"
				WHERE c."id" = ? AND s."lastReadPage" = 7 AND r."duration" = 42`, id).Scan(&rows)
			if err != nil || rows != want {
				t.Fatalf("book %s with reading state: rows=%d want=%d err=%v", id, rows, want, err)
			}
		}
		cursor := mustSingleRow(t, readProgressRows(t))
		if cursor.WorkID != ids["a"] || cursor.ComicID != "b" || cursor.RelativePage != 7 {
			t.Fatalf("changed cursor: %+v", cursor)
		}
		members, err := store.GetWorkMemberships(nil, false)
		if err != nil || len(members) != wantA+1 || members["b"] != ids["a"] || (wantA == 1 && members["a"] != ids["a"]) {
			t.Fatalf("changed membership: %v err=%v", members, err)
		}
	}

	// The missing member must still count toward the cross-directory warning.
	body := gin.H{"action": "delete", "workIds": []string{ids["a"], ids["a"]}, "deleteFiles": true}
	blocked := postWorkDelete(t, r, cookie, body, http.StatusConflict)
	if blocked.Code != "delete_scope_expanded" {
		t.Fatalf("missing confirmation: %+v", blocked)
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal(err)
	}
	checkRecords(1)

	body["confirmExpandedDelete"] = true
	partial := postWorkDelete(t, r, cookie, body, http.StatusInternalServerError)
	if partial.Code != "work_delete_partial" || partial.DeletedFiles != 1 || partial.DeletedCount != 1 ||
		partial.FailedCount != 1 || partial.AffectedWorks != 1 || len(partial.FileErrors) != 1 || !strings.HasPrefix(partial.FileErrors[0], "b:") {
		t.Fatalf("wrong partial result: %+v", partial)
	}
	checkRecords(0)
	if _, err := os.Stat(a); !os.IsNotExist(err) {
		t.Fatalf("removed book still on disk: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(a)); err != nil {
		t.Fatalf("empty parent should remain: %v", err)
	}
	if got := workDeleteIDs(t, r, cookie); len(got) != 2 || got["b"] != ids["a"] || got["other"] != ids["other"] {
		t.Fatalf("wrong catalog after partial deletion: %v", got)
	}

	b := writeWorkDeleteFile(t, root, "B/02.cbz")
	retry := postWorkDelete(t, r, cookie, body, http.StatusOK)
	if retry.DeletedCount != 1 || retry.DeletedFiles != 1 || retry.FailedCount != 0 || retry.AffectedWorks != 1 {
		t.Fatalf("retry result: %+v", retry)
	}
	if _, err := os.Stat(b); !os.IsNotExist(err) {
		t.Fatalf("retry did not delete b: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(b)); !os.IsNotExist(err) {
		t.Fatalf("successful retry left its empty parent: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(a)); err != nil {
		t.Fatalf("retry touched the unrelated empty parent: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("unselected file: %v", err)
	}
	var ignored int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM "LibraryIgnoredContent"`).Scan(&ignored); err != nil || ignored != 0 {
		t.Fatalf("physical delete created %d tombstones: %v", ignored, err)
	}
}

func TestWorkDeleteRefusesUnsafeOfflineAndAmbiguousSources(t *testing.T) {
	r, cookie, root := setupWorkDeleteTest(t)
	createWorkDeleteLibrary(t, "child", filepath.Join(root, "Nested"))
	createWorkDeleteLibrary(t, "offline", filepath.Join(t.TempDir(), "unmounted"))
	first, second := t.TempDir(), t.TempDir()
	createWorkDeleteLibrary(t, "multiple", first, second)
	createOPDSHandlerComic(t, "nested", "Nested/01.cbz", "comic", "books")
	createOPDSHandlerComic(t, "folder", "Series/02.cbz", "comic", "books")
	createOPDSHandlerComic(t, "mismatch", "Series/03.cbz", "comic", "books")
	createOPDSHandlerComic(t, "offline", "Series/04.cbz", "comic", "offline")
	createOPDSHandlerComic(t, "duplicate", "Series/05.cbz", "comic", "multiple")
	createOPDSHandlerComic(t, "shared", "Series/06.cbz", "comic", "books")
	// A legacy filename-only row can bypass the unique library/path index.
	if _, err := store.DB().Exec(`INSERT INTO "Comic" ("id", "filename", "title", "type", "libraryId")
		VALUES ('legacy', 'Series/06.cbz', 'legacy', 'novel', 'books')`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`UPDATE "Comic" SET "filename" = 'Other/03.cbz' WHERE "id" = 'mismatch'`); err != nil {
		t.Fatal(err)
	}
	keep := []string{
		writeWorkDeleteFile(t, root, "Nested/01.cbz"),
		writeWorkDeleteFile(t, root, "Series/02.cbz/unrelated.txt"),
		writeWorkDeleteFile(t, root, "Other/03.cbz"),
		writeWorkDeleteFile(t, first, "Series/05.cbz"),
		writeWorkDeleteFile(t, second, "Series/05.cbz"),
		writeWorkDeleteFile(t, root, "Series/06.cbz"),
	}
	result := postWorkDelete(t, r, cookie, gin.H{
		"action": "delete", "deleteFiles": true,
		"comicIds": []string{"nested", "folder", "mismatch", "offline", "duplicate", "shared"},
	}, http.StatusInternalServerError)
	if result.Code != "work_delete_failed" || result.DeletedCount != 0 || result.DeletedFiles != 0 ||
		result.AffectedWorks != 0 || result.FailedCount != 6 || len(result.FileErrors) != 6 {
		t.Fatalf("wrong failures: %+v", result)
	}
	for _, path := range keep {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unsafe delete touched %s: %v", path, err)
		}
	}
	if count, err := store.CountComics(); err != nil || count != 7 {
		t.Fatalf("lost records: count=%d err=%v", count, err)
	}
}

func TestWorkDeleteLockedFileKeepsOnlyFailedRecord(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("an open reader on Windows prevents unlinking")
	}
	r, cookie, root := setupWorkDeleteTest(t)
	createWorkTestComics(t, "books", []workTestComic{
		{ID: "one", Path: "作品/第一话.cbz", Title: "第一话"},
		{ID: "two", Path: "作品/第二话.cbz", Title: "第二话"},
	})
	one := writeWorkDeleteFile(t, root, "作品/第一话.cbz")
	two := writeWorkDeleteFile(t, root, "作品/第二话.cbz")
	file, err := os.Open(two)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	work := fetchSingleWorkForTest(t, r, cookie, "")
	result := postWorkDelete(t, r, cookie, gin.H{
		"action": "delete", "workIds": []string{work.ID}, "deleteFiles": true,
	}, http.StatusInternalServerError)
	if result.DeletedCount != 1 || result.FailedCount != 1 || len(result.FileErrors) != 1 || !strings.HasPrefix(result.FileErrors[0], "two:") {
		t.Fatalf("locked result: %+v", result)
	}
	if _, err := os.Stat(one); !os.IsNotExist(err) {
		t.Fatalf("unlocked file: %v", err)
	}
	if _, err := os.Stat(two); err != nil {
		t.Fatalf("locked file: %v", err)
	}
	if got := workDeleteIDs(t, r, cookie); len(got) != 1 || got["two"] == "" {
		t.Fatalf("wrong remaining books: %v", got)
	}
}

func TestWorkDeleteIndexOnlyBlocksRescan(t *testing.T) {
	r, cookie, root := setupWorkDeleteTest(t)
	createOPDSHandlerComic(t, "batch", "A/01.cbz", "comic", "books")
	createOPDSHandlerComic(t, "single", "B/02.cbz", "comic", "books")
	a := writeWorkDeleteFile(t, root, "A/01.cbz")
	b := writeWorkDeleteFile(t, root, "B/02.cbz")
	ids := workDeleteIDs(t, r, cookie)
	result := postWorkDelete(t, r, cookie, gin.H{"action": "delete", "workIds": []string{ids["batch"]}}, http.StatusOK)
	if result.DeletedCount != 1 || result.FailedCount != 0 || result.DeletedFiles != 0 {
		t.Fatalf("index result: %+v", result)
	}
	response := performAuthedRequest(r, http.MethodDelete, "/api/works/"+ids["single"], nil, cookie)
	if response.Code != http.StatusOK {
		t.Fatalf("single: %d %s", response.Code, response.Body.String())
	}
	for _, path := range []string{a, b} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("index delete touched %s: %v", path, err)
		}
	}
	// Use the scanner's insert path with new IDs, without running a scan.
	createWorkTestComics(t, "books", []workTestComic{
		{ID: "again-a", Path: "A/01.cbz"}, {ID: "again-b", Path: "B/02.cbz"}, {ID: "new", Path: "A/03.cbz"},
	})
	createWorkDeleteLibrary(t, "other", t.TempDir())
	createWorkTestComics(t, "other", []workTestComic{{ID: "other-book", Path: "A/01.cbz"}})
	if got := workDeleteIDs(t, r, cookie); len(got) != 2 || got["new"] == "" || got["other-book"] == "" {
		t.Fatalf("unexpected records after rescan: %v", got)
	}
}

func TestWorkDeleteDatabaseFailureRollsBackMarkersAndReportsRemovedFiles(t *testing.T) {
	r, cookie, root := setupWorkDeleteTest(t)
	createOPDSHandlerComic(t, "book", "A/01.cbz", "comic", "books")
	path := writeWorkDeleteFile(t, root, "A/01.cbz")
	work := fetchSingleWorkForTest(t, r, cookie, "")
	if _, err := store.DB().Exec(`CREATE TRIGGER deny_delete BEFORE DELETE ON "Comic"
		BEGIN SELECT RAISE(ABORT, 'test cleanup failure'); END`); err != nil {
		t.Fatal(err)
	}
	body := gin.H{"action": "delete", "workIds": []string{work.ID}, "deleteFiles": false}
	postWorkDelete(t, r, cookie, body, http.StatusInternalServerError)
	var ignored int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM "LibraryIgnoredContent"`).Scan(&ignored); err != nil || ignored != 0 {
		t.Fatalf("marker left after rollback: %d err=%v", ignored, err)
	}
	body["deleteFiles"] = true
	result := postWorkDelete(t, r, cookie, body, http.StatusInternalServerError)
	if result.Code != "work_delete_cleanup_failed" || result.DeletedFiles != 1 || result.DeletedCount != 0 || result.FailedCount != 1 || result.AffectedWorks != 0 {
		t.Fatalf("wrong cleanup failure: %+v", result)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("physical delete should precede database cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		t.Fatalf("database failure must preserve the empty parent: %v", err)
	}
	if book, err := store.GetComicByID("book"); err != nil || book == nil {
		t.Fatalf("missing record after rollback: %+v err=%v", book, err)
	}
}

func TestWorkDeletePrunesOnlySourceAncestorsOnActualMount(t *testing.T) {
	r, cookie, parent := setupWorkDeleteTest(t)
	primary, extra := t.TempDir(), filepath.Join(parent, "child")
	createWorkDeleteLibrary(t, "multiple", primary, extra)
	const relative = "series/volume/01.cbz"
	createOPDSHandlerComic(t, "book", relative, "comic", "multiple")
	writeWorkDeleteFile(t, extra, relative)
	unrelated := filepath.Join(primary, "series", "volume")
	if err := os.MkdirAll(unrelated, 0o755); err != nil {
		t.Fatal(err)
	}
	postWorkDelete(t, r, cookie, gin.H{
		"action": "delete", "comicIds": []string{"book"}, "deleteFiles": true,
	}, http.StatusOK)
	if _, err := os.Stat(filepath.Join(extra, "series")); !os.IsNotExist(err) {
		t.Fatalf("nested source parents should be gone: %v", err)
	}
	for _, dir := range []string{extra, parent, unrelated} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("protected directory %s: %v", dir, err)
		}
	}
}
