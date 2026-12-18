package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestMultiMountSwitchKeepsProgressAndRechecksOnlySharedLeaves(t *testing.T) {
	primary, secondary := newRefreshLibrary(t), t.TempDir()
	if err := store.SetLibraryRootPaths("updates", []string{secondary}, primary); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const rel = "合集/01.cbz"
	stamp := time.Unix(1700000000, 0)
	for i, root := range []string{primary, secondary} {
		other := []string{"山海", "远山"}[i]
		must(os.Mkdir(filepath.Join(root, other), 0755))
		createTestZip(t, filepath.Join(root, other, "01.cbz"), []string{"1.jpg", "2.jpg"})
		must(os.Mkdir(filepath.Join(root, "合集"), 0755))
		path := filepath.Join(root, rel)
		last := []string{"3.txt", "3.jpg"}[i]
		createTestZip(t, path, []string{"1.jpg", "2.jpg", last})
		must(os.Chtimes(path, stamp, stamp))
	}
	a, b := filepath.Join(primary, rel), filepath.Join(secondary, rel)
	first, err := os.Stat(a)
	must(err)
	second, err := os.Stat(b)
	must(err)
	if first.Size() != second.Size() || !first.ModTime().Equal(second.ModTime()) {
		t.Fatal("expected identical size and mtime")
	}
	if added, removed, err := SyncLibraryByID("updates"); err != nil || added != 3 || removed != 0 {
		t.Fatalf("manual scan: added=%d removed=%d err=%v", added, removed, err)
	}
	id := store.PathToID("updates", rel)
	t.Cleanup(func() { InvalidateContentFileCaches(id, a); InvalidateContentFileCaches(id, b) })
	_, err = store.DB().Exec(`UPDATE Comic SET lastReadPage=1,pageCount=2 WHERE id=?`, id)
	must(err)
	check := func(root string, pages int) {
		t.Helper()
		book, err := store.GetComicByID(id)
		must(err)
		stamps, err := store.ComicScanStamps([]string{id})
		must(err)
		if book == nil || book.LastReadPage != 1 || book.PageCount != pages || stamps[id].Root != root {
			t.Fatalf("wrong source %v or lost progress: %+v", stamps, book)
		}
	}
	check(primary, 2)
	if got := scanLibraries(map[string]bool{}); got.err != nil || got.skippedLeaves != 4 || got.Removed != 0 || got.Updated != 0 {
		t.Fatalf("unchanged: %+v", got)
	}
	must(os.Rename(a, a+".off"))
	if got := scanLibraries(map[string]bool{}); got.err != nil || got.skippedLeaves != 2 || got.Updated != 1 || got.Removed != 0 {
		t.Fatalf("switch: %+v", got)
	}
	check(secondary, 3)
	must(os.Rename(a+".off", a))
	changed, dirty := scanChangedDirectories()
	if !changed || !dirty[filepath.Dir(a)] || !dirty[filepath.Dir(b)] {
		t.Fatalf("missing cross-mount change: %v", dirty)
	}
	if got := scanLibraries(dirty); got.err != nil || got.Updated != 1 || got.Removed != 0 || got.skippedLeaves != 2 {
		t.Fatalf("restore: %+v", got)
	}
	check(primary, 2)
	InvalidateContentFileCaches(id, a)
	offline := filepath.Join(t.TempDir(), "offline")
	must(os.Rename(primary, offline))
	if got := scanLibraries(map[string]bool{}); got.err != nil || got.Removed != 0 {
		t.Fatalf("offline: %+v", got)
	}
	check(secondary, 3)
	if n, err := store.CountComics(); err != nil || n != 3 {
		t.Fatalf("offline lost records: %d %v", n, err)
	}
	must(os.Rename(offline, primary))
	if got := scanLibraries(map[string]bool{}); got.err != nil || got.Removed != 0 || got.Updated != 1 {
		t.Fatalf("remount: %+v", got)
	}
	check(primary, 2)
}

func TestScanDirectoriesReuseAfterRestartAndKeepChanges(t *testing.T) {
	root := newRefreshLibrary(t)
	for _, name := range []string{"山海", "远山"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		createTestZip(t, filepath.Join(dir, "01.cbz"), []string{"01.jpg", "02.jpg"})
	}
	if got := scanLibraries(map[string]bool{}); got.err != nil || got.Added != 2 || got.skippedLeaves != 0 {
		t.Fatalf("initial scan: %+v", got)
	}
	id := store.PathToID("updates", "山海/01.cbz")
	if _, err := store.DB().Exec(`UPDATE Comic SET lastReadPage=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	dbPath := store.GetDBStats().Path
	store.CloseDB()
	ResetScannerDirectorySnapshot()
	if err := store.InitDB(dbPath); err != nil {
		t.Fatal(err)
	}
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	if got := scanLibraries(map[string]bool{}); got.err != nil || got.skippedLeaves != 2 || got.Removed != 0 {
		t.Fatalf("restart scan: %+v", got)
	}
	dir := filepath.Join(root, "远山")
	file := filepath.Join(dir, "01.cbz")
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	createTestZip(t, file, []string{"01.jpg", "02.jpg", "03.jpg"})
	if err := os.Chtimes(dir, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	changed, dirty := scanChangedDirectories()
	if !changed || !dirty[dir] {
		t.Fatal("update inside unchanged directory not detected")
	}
	if got := scanLibraries(dirty); got.err != nil || got.Updated != 1 || got.skippedLeaves != 1 || got.Removed != 0 {
		t.Fatalf("replace: %+v", got)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	createTestZip(t, filepath.Join(dir, "02.cbz"), []string{"01.jpg", "02.jpg"})
	stamp := info.ModTime().Add(time.Minute)
	if err := os.Chtimes(dir, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if !directoriesChanged() {
		t.Fatal("changed leaf was missed")
	}
	if got := scanLibraries(map[string]bool{}); got.err != nil || got.Added != 1 || got.Removed != 1 || got.skippedLeaves != 1 {
		t.Fatalf("move: %+v", got)
	}
	var n int
	if err := store.DB().QueryRow(`SELECT count(*) FROM Comic WHERE id=? AND lastReadPage=1`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("lost skipped progress: %d %v", n, err)
	}
	if got := quickSyncDetailed(); got.err != nil || got.skippedLeaves != 0 || got.Removed != 0 {
		t.Fatalf("forced scan: %+v", got)
	}
}

func TestDirectorySnapshotDoesNotFoldImageFoldersOrIgnoreNewChapters(t *testing.T) {
	root := newRefreshLibrary(t)
	dir := filepath.Join(root, "书")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"1.jpg", "2.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("image"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := quickSyncDetailed(); got.Added != 1 || got.err != nil {
		t.Fatalf("seed: %+v", got)
	}
	if got := scanLibraries(map[string]bool{}); got.skippedLeaves != 0 || got.err != nil {
		t.Fatalf("image folder skipped: %+v", got)
	}
	path := filepath.Join(dir, "01.cbz")
	createTestZip(t, path, []string{"1.jpg", "2.jpg"})
	if got := quickSyncDetailed(); got.Added != 1 || got.err != nil {
		t.Fatalf("convert: %+v", got)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(dir, "02.cbz")
	createTestZip(t, path, []string{"1.jpg", "2.jpg"})
	if err := os.Chtimes(dir, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	noteDirectoryEvent(path)
	if got := scanLibraries(takeDirectoryEvents()); got.Added != 1 || got.skippedLeaves != 0 || got.err != nil {
		t.Fatalf("directory event ignored: %+v", got)
	}
}
