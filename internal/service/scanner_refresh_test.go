package service

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func newRefreshLibrary(t *testing.T) string {
	t.Helper()
	setupScannerTestDB(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := store.CreateLibrary(&model.Library{ID: "updates", Name: "Updates", Type: "comic", RootPath: root, Enabled: true, ScanEnabled: true}); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestScanPathIDsMatchLegacyLookupAcrossBatches(t *testing.T) {
	newRefreshLibrary(t)
	paths := make([]string, 805)
	for i := range paths {
		paths[i] = "散本/" + strconv.Itoa(i) + ".cbz"
	}
	paths[0], paths[399], paths[400], paths[804] = "第一卷.cbz", "旧目录/同名.cbz", "新目录/同名.cbz", "图集/"
	for _, i := range []int{0, 399, 804} {
		legacy := store.PathToID("", filepath.Base(paths[i]))
		if _, err := store.DB().Exec(`INSERT INTO Comic (id, title, filename, libraryId, relativePath) VALUES (?, 'old', ?, 'updates', ?)`, legacy, paths[i], paths[i]); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := store.ScannedPathIDs("updates", paths)
	if err != nil {
		t.Fatal(err)
	}
	for i, path := range paths {
		if want := store.PathToID("updates", path); ids[i] != want {
			t.Fatalf("%s: got %s want %s", path, ids[i], want)
		}
	}
}

func TestRepeatedWritesCoalesced(t *testing.T) {
	root := newRefreshLibrary(t)
	path := filepath.Join(root, "重复写入.cbz")
	createTestZip(t, path, []string{"1.jpg", "2.jpg"})
	if added, _ := quickSync(); added != 1 {
		t.Fatal(added)
	}
	id := store.PathToID("updates", filepath.Base(path))
	if _, err := store.DB().Exec(`CREATE TABLE refresh_events (pages INTEGER);
		CREATE TRIGGER count_refresh AFTER UPDATE OF pageCount ON Comic
		BEGIN INSERT INTO refresh_events VALUES (NEW.pageCount); END`); err != nil {
		t.Fatal(err)
	}
	q := newFileRefreshQueue()
	defer q.stop()
	for i := 0; i < 10; i++ {
		q.schedule(path, time.Minute)
	}
	q.schedule(path, 0)
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("queued write did not refresh pages")
		case <-tick.C:
			comic, err := store.GetComicByID(id)
			if err != nil || comic == nil {
				t.Fatalf("comic disappeared: %v", err)
			}
			if comic.PageCount == 2 {
				var writes int
				if err := store.DB().QueryRow(`SELECT COUNT(*) FROM refresh_events`).Scan(&writes); err != nil || writes != 1 {
					t.Fatalf("refreshes=%d err=%v", writes, err)
				}
				return
			}
		}
	}
}

func TestRefreshTXTWithSelectedRule(t *testing.T) {
	setupScannerTestDB(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := store.CreateLibrary(&model.Library{ID: "text", Name: "Novels", Type: "novel", RootPath: root, Enabled: true, ScanEnabled: true}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "new.txt")
	book := "篇A\n第一段文字\n篇B\n第二段文字\n"
	if err := os.WriteFile(path, []byte(book), 0644); err != nil {
		t.Fatal(err)
	}
	if added, _ := quickSync(); added != 1 {
		t.Fatal(added)
	}
	id := store.PathToID("text", "new.txt")
	rule, err := store.CreateNovelChapterRule("自定义标题", `^篇[A-Z]$`)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetComicChapterRuleSelection(id, rule.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { InvalidateConfiguredTxtCache(id) })
	if result, err := RefreshComicFile(id); err != nil || result.PageCount != 2 {
		t.Fatalf("initial TXT: %+v %v", result, err)
	}
	if err := os.WriteFile(path, []byte(book+"篇C\n第三段文字\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if result := ForceSyncComicsToDatabase(); result.Failed || result.Updated != 1 {
		t.Fatalf("sync result: %+v", result)
	}
	if comic, err := store.GetComicByID(id); err != nil || comic == nil || comic.PageCount != 3 {
		t.Fatalf("custom chapter rule lost: %+v %v", comic, err)
	}
}

func TestScanNestedBooksAndPureImageTree(t *testing.T) {
	root := newRefreshLibrary(t)
	for _, name := range []string{
		"漫画/封面.jpg", "漫画/封底.jpg", "漫画/第一季/01.cbz", "漫画/第二季/02.pdf",
		"小说/封面.jpg", "小说/封底.jpg", "小说/合集/长篇.txt",
		"散图/01.jpg", "散图/02.jpg", "散图/附录/03.png", "散图/附录/04.png",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	files, complete := walkDirRecursive("updates", root, true, nil, nil)
	want := map[string]int64{"漫画/第一季/01.cbz": 1, "漫画/第二季/02.pdf": 1, "小说/合集/长篇.txt": 1, "散图/": 4}
	if !complete || len(files) != len(want) {
		t.Fatalf("complete=%v files=%v", complete, files)
	}
	for _, file := range files {
		if want[file.Filename] != file.FileSize {
			t.Fatalf("unexpected file: %+v", file)
		}
		delete(want, file.Filename)
	}
	matcher, err := CompileScanExclusion(`^散图/附录$`)
	if err != nil {
		t.Fatal(err)
	}
	files, complete = walkDirRecursive("updates", root, true, nil, matcher)
	if !complete || len(files) != 3 {
		t.Fatalf("folder reader must not cross excluded subtrees: %v", files)
	}
}

func TestQuickSyncFailedInsertRetainsPreviousFolder(t *testing.T) {
	root := newRefreshLibrary(t)
	dir := filepath.Join(root, "test")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"01.jpg", "02.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("test"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if added, _ := quickSync(); added != 1 {
		t.Fatal(added)
	}
	id := store.PathToID("updates", "test/")
	if err := os.WriteFile(filepath.Join(dir, "book.txt"), []byte("test"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`CREATE TRIGGER fail_insert BEFORE INSERT ON Comic BEGIN SELECT RAISE(ABORT, 'read only'); END`); err != nil {
		t.Fatal(err)
	}
	if result := ForceSyncComicsToDatabase(); !result.Failed || result.Removed != 0 || result.Added != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if comic, err := store.GetComicByID(id); err != nil || comic == nil {
		t.Fatalf("original record lost: %v", err)
	}
}

func TestQuickScanOnlyPersistsChangedLibraries(t *testing.T) {
	root, stable := newRefreshLibrary(t), t.TempDir()
	if err := store.CreateLibrary(&model.Library{ID: "stable", Name: "Stable", Type: "comic", RootPath: stable, Enabled: true, ScanEnabled: true}); err != nil {
		t.Fatal(err)
	}
	for library, dir := range map[string]string{"updates": root, "stable": stable} {
		name := library + ".cbz"
		file := filepath.Join(dir, name)
		createTestZip(t, file, []string{"Ch001/01.jpg", "Ch002/01.jpg"})
		t.Cleanup(func() { InvalidateContentFileCaches(store.PathToID(library, name), file) })
	}
	if got := quickSyncDetailed(); got.err != nil || got.Added != 2 {
		t.Fatalf("initial scan: %+v", got)
	}
	persist := func() {
		t.Helper()
		if err := persistWorkShelves(nil, true); err != nil {
			t.Fatal(err)
		}
		if dirty, err := store.DirtyWorkShelves(nil); err != nil || len(dirty) != 0 {
			t.Fatalf("unpublished shelves: %v %v", dirty, err)
		}
	}
	persist()
	var count int
	if err := store.DB().QueryRow(`SELECT count(*) FROM LogicalWork WHERE libraryId IN ('updates','stable')`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("initial works: %d %v", count, err)
	}
	before, err := store.LayoutRevision()
	if err != nil {
		t.Fatal(err)
	}
	persist()
	if after, err := store.LayoutRevision(); err != nil || after != before {
		t.Fatalf("idle persistence changed revision %d to %d: %v", before, after, err)
	}
	if _, err := store.DB().Exec(`CREATE TRIGGER reject_stable_write BEFORE UPDATE ON LogicalWork
		WHEN OLD.libraryId='stable' BEGIN SELECT RAISE(ABORT,'unchanged library rewritten'); END`); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "updates.cbz")
	createTestZip(t, file, []string{"Ch001/01.jpg", "Ch007/01.jpg", "Ch008/01.jpg"})
	if err := refreshWrittenFile(file); err != nil {
		t.Fatal(err)
	}
	persist()
	page, err := store.GetWorkShelfPage(store.WorkShelfQuery{Filters: store.WorkShelfFilters{Search: "第8话"}, Limit: 1})
	if err != nil || page == nil || page.Total != 1 || len(page.ComicIDs) != 1 || page.ComicIDs[0] != store.PathToID("updates", "updates.cbz") {
		t.Fatalf("refreshed chapters: %+v %v", page, err)
	}
}

func TestShelfUncountedArchiveAndReplacement(t *testing.T) {
	root := newRefreshLibrary(t)
	file := filepath.Join(root, "A.cbz")
	other := filepath.Join(root, "B.cbz")
	id, otherID := store.PathToID("updates", "A.cbz"), store.PathToID("updates", "B.cbz")
	t.Cleanup(func() {
		InvalidateContentFileCaches(id, file)
		InvalidateContentFileCaches(otherID, other)
	})
	createTestZip(t, file, []string{"cover.jpg", "Ch001/01.jpg", "Ch002/01.jpg"})
	createTestZip(t, other, []string{"01.jpg", "02.jpg"})
	if _, _, err := SyncLibraryByID("updates"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`UPDATE Comic SET pageCount=CASE WHEN id=? THEN 0 ELSE 2 END WHERE libraryId='updates'`, id); err != nil {
		t.Fatal(err)
	}
	query := store.WorkShelfQuery{LibraryIDs: []string{"updates"}, Limit: 1, SortBy: "pageCount"}
	page, err := store.GetWorkShelfPage(query)
	if err != nil || page == nil || page.Total != 2 || len(page.ComicIDs) != 1 {
		t.Fatalf("archive shelf: %+v, %v", page, err)
	}
	if page.ComicIDs[0] != otherID {
		t.Errorf("three-page archive with separate cover sorted before two-page book: %+v", page)
	}
	query.SortBy = "title"
	check := func(term string, want int) {
		t.Helper()
		query.Filters.Search = term
		page, err := store.GetWorkShelfPage(query)
		if err != nil || page == nil || page.Total != want {
			t.Fatalf("chapter %s: want %d, got %+v, %v", term, want, page, err)
		}
	}
	check("第2话", 1)
	if _, err := store.DB().Exec(`UPDATE Comic SET pageCount=3 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	InvalidateContentFileCaches(id, file)
	createTestZip(t, file, []string{"cover.jpg", "Ch001/01.jpg", "Ch009/01.jpg"})
	if err := os.Chtimes(file, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(file); err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("replacement must have identical size and mtime")
	}
	if err := refreshWrittenFile(file); err != nil {
		t.Fatal(err)
	}
	if err := PersistDetectedWorksForLibraries([]string{"updates"}); err != nil {
		t.Fatal(err)
	}
	check("第9话", 1)
	check("第2话", 0)
}

func TestRefreshModifiedArchivePreservesState(t *testing.T) {
	root := newRefreshLibrary(t)
	path := filepath.Join(root, "单本 漫画.zip")
	names := []string{"第001话/01.jpg", "第002话/01.jpg"}
	createTestZip(t, path, names)
	if added, _ := quickSync(); added != 1 {
		t.Fatal(added)
	}
	id := store.PathToID("updates", filepath.Base(path))
	if _, err := store.DB().Exec(`UPDATE Comic SET pageCount=2, lastReadPage=1, isFavorite=1, md5Hash='old', coverImageUrl='custom' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if got := len(ProbeArchiveChapterUnits(path)); got != 2 {
		t.Fatalf("initial chapters=%d", got)
	}
	names = append(names, "第003话/01.jpg")
	createTestZip(t, path, names)
	if err := refreshWrittenFile(path); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		comic, err := store.GetComicByID(id)
		if err != nil || comic == nil || comic.PageCount != want || comic.LastReadPage != 1 || !comic.IsFavorite || comic.CoverImageURL != "custom" {
			t.Fatalf("want %d pages with original state: %+v err=%v", want, comic, err)
		}
		if got := len(ProbeArchiveChapterUnits(path)); got != want {
			t.Fatalf("chapters=%d want=%d", got, want)
		}
		var hash string
		if err := store.DB().QueryRow(`SELECT md5Hash FROM Comic WHERE id=?`, id).Scan(&hash); err != nil || hash != "" {
			t.Fatalf("stale hash: %s, %v", hash, err)
		}
	}
	check(3)
	names = append(names, "第004话/01.jpg")
	createTestZip(t, path, names)
	if result := quickSyncDetailed(); result.err != nil || result.Updated != 1 || result.Added != 0 || result.Removed != 0 {
		t.Fatalf("expected one modified file: %+v", result)
	}
	check(4)
	createTestZip(t, path, append(names, "第005话/01.jpg"))
	if added, removed, err := SyncLibraryByID("updates"); err != nil || added != 0 || removed != 0 {
		t.Fatalf("added %d removed %d err %v", added, removed, err)
	}
	check(5)
}
