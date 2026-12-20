package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestScannerRestoredRootGetsRecursiveWatch(t *testing.T) {
	root := filepath.Join(t.TempDir(), "mounted")
	roots := []string{root}
	mounted := map[string]os.FileInfo{}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	if watchMountedRoots(watcher, roots, mounted, nil) {
		t.Fatal("unavailable root was marked online")
	}
	child := filepath.Join(root, "series")
	if err := os.MkdirAll(child, 0755); err != nil {
		t.Fatal(err)
	}
	if !watchMountedRoots(watcher, roots, mounted, nil) || watchMountedRoots(watcher, roots, mounted, nil) {
		t.Fatal("root recovery must trigger a scan exactly once")
	}
	path := filepath.Join(child, "new.cbz")
	if err := os.WriteFile(path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-watcher.Events:
		if event.Name != path {
			t.Fatalf("unexpected event: %v", event)
		}
	case err := <-watcher.Errors:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("no notification in restored subdirectory")
	}
}

func TestScannerEmptyReplacementAndCleanupKeepBooks(t *testing.T) {
	root := newRefreshLibrary(t)
	name := "画集.cbz"
	createTestZip(t, filepath.Join(root, name), []string{"1.jpg", "2.jpg"})
	if added, _, err := SyncLibraryByID("updates"); err != nil || added != 1 {
		t.Fatalf("seed: %d %v", added, err)
	}
	id := store.PathToID("updates", name)
	if _, err := store.DB().Exec(`UPDATE Comic SET missingSince='2001-01-01',lastReadPage=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	offline := filepath.Join(t.TempDir(), "offline")
	if err := os.Rename(root, offline); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	if _, removed := quickSync(); removed != 0 {
		t.Fatalf("quick scan removed %d", removed)
	}
	if _, removed, err := SyncLibraryByID("updates"); err != nil || removed != 0 {
		t.Fatalf("manual scan removed %d: %v", removed, err)
	}
	if removed, err := CleanupInvalidComics(); err != nil || removed != 0 {
		t.Fatalf("cleanup removed %d: %v", removed, err)
	}
	var count int
	if err := store.DB().QueryRow(`SELECT count(*) FROM Comic WHERE id=? AND missingSince IS NULL AND lastReadPage=1`, id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("lost original state: %d %v", count, err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if _, removed, err := SyncLibraryByID("updates"); err != nil || removed != 0 {
		t.Fatalf("unavailable root: %d %v", removed, err)
	}
	if err := os.Rename(offline, root); err != nil {
		t.Fatal(err)
	}
	if added, removed, err := SyncLibraryByID("updates"); err != nil || added != 0 || removed != 0 {
		t.Fatalf("remount: %d %d %v", added, removed, err)
	}
}

func TestScannerSameSizeArchiveRetryAndManualRefresh(t *testing.T) {
	root := newRefreshLibrary(t)
	file := filepath.Join(root, "山海.zip")
	createTestZip(t, file, []string{"01.jpg", "02.jpg"})
	if got := quickSyncDetailed(); got.err != nil || got.Added != 1 {
		t.Fatalf("seed: %+v", got)
	}
	id := store.PathToID("updates", "山海.zip")
	t.Cleanup(func() { InvalidateContentFileCaches(id, file) })
	initial, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	write := func(names []string, offset time.Duration) {
		t.Helper()
		createTestZip(t, file, names)
		stamp := initial.ModTime().Add(offset)
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(file)
		if err != nil || info.Size() != initial.Size() {
			t.Fatal("expected an equal-size replacement")
		}
	}
	if _, err := store.DB().Exec(`UPDATE Comic SET pageCount=2,md5Hash='stale' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	write([]string{"03.jpg", "04.jpg"}, time.Minute)
	if !pollScanFiles() {
		t.Fatal("poll missed equal size update")
	}
	if got := quickSyncDetailed(); got.err != nil || got.Updated != 1 || len(got.changedIDs) != 1 || got.changedIDs[0] != id {
		t.Fatalf("replacement: %+v", got)
	}
	if pollScanFiles() {
		t.Fatal("unchanged file selected again")
	}
	var hash string
	if err := store.DB().QueryRow(`SELECT md5Hash FROM Comic WHERE id=?`, id).Scan(&hash); err != nil || hash != "" {
		t.Fatalf("stale hash: %s %v", hash, err)
	}
	write([]string{"05.jpg", "06.jpg"}, 2*time.Minute)
	if _, _, err := SyncLibraryByID("updates"); err != nil || pollScanFiles() {
		t.Fatalf("manual refresh: %v", err)
	}
	if err := os.WriteFile(file, make([]byte, initial.Size()), 0644); err != nil {
		t.Fatal(err)
	}
	if got := quickSyncDetailed(); got.Updated != 0 || !pollScanFiles() {
		t.Fatalf("failed decode recorded as success: %+v", got)
	}
	write([]string{"07.jpg", "08.jpg"}, 3*time.Minute)
	if got := quickSyncDetailed(); got.err != nil || got.Updated != 1 || pollScanFiles() {
		t.Fatalf("retry: %+v", got)
	}
}
