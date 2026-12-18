package service

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestDrive115ReservedRootNeverFallsBackToLocalCopy(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("COMICS_DIR", t.TempDir())
	t.Setenv("NOVELS_DIR", t.TempDir())
	root := newRefreshLibrary(t)
	before := getAllLibraryRootPaths()
	const uri = "ym115://books"
	const name = "same.cbz"
	createTestZip(t, filepath.Join(root, name), []string{"1.jpg"})
	// An old/corrupt configuration must fail closed even with an enabled scan
	// flag and a second, accessible root containing a same-named local book.
	lib := &model.Library{ID: "remote", Name: "remote", Type: "comic", Enabled: true, ScanEnabled: true, RootPath: t.TempDir(), RootPaths: []string{root}}
	if err := store.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`UPDATE Library SET rootPath=? WHERE id='remote'`, uri); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO Comic (id, title, filename, relativePath, libraryId, missingSince) VALUES ('remote-book','remote',?,?,'remote','2001-01-01')`, name, name); err != nil {
		t.Fatal(err)
	}
	if roots := getAllLibraryRootPaths(); !slices.Equal(roots, before) || !slices.Contains(roots, root) {
		t.Fatalf("watch roots changed from %v to %v", before, roots)
	}
	if file, err := NewFileResolver().ResolveContentPath("remote-book"); err != ErrDrive115ReadOnly || file.AbsolutePath != "" {
		t.Fatalf("resolved remote book: %+v %v", file, err)
	}
	if _, _, err := SyncLibraryByID("remote"); err == nil || !strings.Contains(err.Error(), "书库管理中手动同步") {
		t.Fatalf("manual scan: %v", err)
	}
	if got := quickSyncDetailed(); got.err != nil || got.Added != 1 || got.Removed != 0 {
		t.Fatalf("local scan: %+v", got)
	}
	if _, err := CleanupInvalidComics(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := store.DB().QueryRow(`SELECT count(*) FROM Comic WHERE id='remote-book' AND missingSince IS NOT NULL AND libraryId='remote'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("remote missing state changed: %d %v", count, err)
	}
	if ids := filterScanRuleTargets([]string{"remote-book"}, nil); len(ids) != 0 {
		t.Fatalf("remote scan rule targets: %v", ids)
	}
	if _, err := fallbackResolve("legacy", uri+"/"+name, false); err != ErrDrive115ReadOnly {
		t.Fatalf("legacy fallback: %v", err)
	}
}
