package handler

import (
	"archive/zip"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestDeletePhysicalEpubClosesPooledReader(t *testing.T) {
	r := setupTestRouter(t)
	cookie := registerAndLogin(t, r)

	root := t.TempDir()
	const filename = "Robinson Crusoe.epub"
	filePath := filepath.Join(root, filename)
	writeMinimalEpub(t, filePath)

	library := &model.Library{
		ID:            "physical-delete-library",
		Name:          "Physical Delete Library",
		Type:          "novel",
		RootPath:      root,
		Enabled:       true,
		DefaultAccess: "private",
		ScanEnabled:   true,
	}
	if err := store.CreateLibrary(library); err != nil {
		t.Fatalf("CreateLibrary failed: %v", err)
	}

	comicID := store.PathToID(library.ID, filename)
	if _, err := store.DB().Exec(`
		INSERT INTO "Comic" ("id", "filename", "title", "type", "libraryId", "relativePath")
		VALUES (?, ?, 'Robinson Crusoe', 'novel', ?, ?)
	`, comicID, filename, library.ID, filename); err != nil {
		t.Fatalf("insert comic: %v", err)
	}

	// Opening the book populates the service reader pool. On Windows the
	// underlying zip.ReadCloser keeps the EPUB locked until explicitly closed.
	pages, err := service.GetComicPagesEx(comicID)
	if err != nil {
		t.Fatalf("GetComicPagesEx failed: %v", err)
	}
	if len(pages.Entries) != 1 {
		t.Fatalf("chapter count = %d, want 1", len(pages.Entries))
	}

	w := performAuthedRequest(r, http.MethodDelete, "/api/comics/"+comicID+"?deleteFiles=true", nil, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("physical delete: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Fatalf("physical EPUB still exists after delete: %v", err)
	}
	comic, err := store.GetComicByID(comicID)
	if err != nil {
		t.Fatalf("GetComicByID failed: %v", err)
	}
	if comic != nil {
		t.Fatal("database row still exists after physical delete")
	}
}

func TestDeletePhysicalSinglePrunesOnlyResolvedCopy(t *testing.T) {
	r, cookie, _ := setupWorkDeleteTest(t)
	first, second := t.TempDir(), t.TempDir()
	createWorkDeleteLibrary(t, "multiple", first, second)
	const relative = "series/season/01.cbz"
	createOPDSHandlerComic(t, "book", relative, "comic", "multiple")
	writeWorkDeleteFile(t, first, relative)
	other := writeWorkDeleteFile(t, second, relative)
	w := performAuthedRequest(r, http.MethodDelete, "/api/comics/book?deleteFiles=true", nil, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("single delete: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(first, "series")); !os.IsNotExist(err) {
		t.Fatalf("empty parent chain: %v", err)
	}
	for _, path := range []string{first, other} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("single delete touched %s: %v", path, err)
		}
	}
}

func TestDeletePhysicalBatchStopsAtNonEmptyAndReservedDirectories(t *testing.T) {
	r, cookie, root := setupWorkDeleteTest(t)
	reserved := filepath.Join(root, "reserved")
	if err := store.CreateLibrary(&model.Library{
		ID: "disabled", Name: "disabled", Type: "comic", RootPath: reserved, Enabled: false,
	}); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"nested": "series/empty/01.cbz", "sibling": "series/empty/02.cbz",
		"other": "other/03.cbz", "child": "reserved/04.cbz",
	}
	var ids []string
	for id, path := range paths {
		createOPDSHandlerComic(t, id, path, "comic", "books")
		writeWorkDeleteFile(t, root, path)
		ids = append(ids, id)
	}
	hidden := writeWorkDeleteFile(t, root, "series/.keep")
	unrelated := filepath.Join(root, "other", "already-empty")
	if err := os.Mkdir(unrelated, 0o755); err != nil {
		t.Fatal(err)
	}
	w := performAuthedRequest(r, http.MethodPost, "/api/comics/batch", map[string]any{
		"action": "delete", "comicIds": ids, "deleteFiles": true,
	}, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("batch delete: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"series/empty", paths["other"], paths["child"]} {
		if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed: %v", path, err)
		}
	}
	for _, path := range []string{hidden, unrelated, reserved} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("protected path %s: %v", path, err)
		}
	}
}

func TestDeletePhysicalRequiresActualUnlinkAndDatabaseSuccess(t *testing.T) {
	r, cookie, root := setupWorkDeleteTest(t)
	for _, id := range []string{"record", "missing", "absent", "actual", "failed", "ignored"} {
		createOPDSHandlerComic(t, id, id+"/01.cbz", "comic", "books")
		if err := os.Mkdir(filepath.Join(root, id), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"actual", "failed", "ignored"} {
		writeWorkDeleteFile(t, root, id+"/01.cbz")
	}
	if _, err := store.DB().Exec(`CREATE TRIGGER refuse_delete BEFORE DELETE ON "Comic" WHEN OLD.id='failed'
		BEGIN SELECT RAISE(ABORT, 'failed'); END;
		CREATE TRIGGER ignore_delete BEFORE DELETE ON "Comic" WHEN OLD.id='ignored'
		BEGIN SELECT RAISE(IGNORE); END;`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		url  string
		code int
	}{
		{"record", http.StatusOK},
		{"missing?deleteFiles=true", http.StatusOK},
		{"failed?deleteFiles=true", http.StatusInternalServerError},
		{"ignored?deleteFiles=true", http.StatusOK},
	} {
		w := performAuthedRequest(r, http.MethodDelete, "/api/comics/"+tc.url, nil, cookie)
		if w.Code != tc.code {
			t.Fatalf("delete %s: %d %s", tc.url, w.Code, w.Body.String())
		}
	}
	// Missing files still permit stale record removal, but not pruning any
	// directory in the same request, including the successfully unlinked one.
	w := performAuthedRequest(r, http.MethodPost, "/api/comics/batch", map[string]any{
		"action": "delete", "comicIds": []string{"actual", "absent"}, "deleteFiles": true,
	}, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("batch: %d %s", w.Code, w.Body.String())
	}
	for _, dir := range []string{"record", "missing", "absent", "actual", "failed", "ignored"} {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil || len(entries) != 0 {
			t.Fatalf("expected empty directory %s: %v, %v", dir, entries, err)
		}
	}
	if n, err := store.CountComics(); err != nil || n != 2 {
		t.Fatalf("expected failed and ignored rows only: %d, %v", n, err)
	}
}

func TestDeletePhysicalLeavesRedirectedDirectories(t *testing.T) {
	r, cookie, root := setupWorkDeleteTest(t)
	outside := t.TempDir()
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("cannot create directory symlink: %v", err)
	}
	createOPDSHandlerComic(t, "linked", "link/series/01.cbz", "comic", "books")
	writeWorkDeleteFile(t, outside, "series/01.cbz")
	w := performAuthedRequest(r, http.MethodDelete, "/api/comics/linked?deleteFiles=true", nil, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{link, filepath.Join(outside, "series")} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("redirected directory %s: %v", path, err)
		}
	}
}

func TestDeletePhysicalRechecksParentsAfterUnlink(t *testing.T) {
	_, _, root := setupWorkDeleteTest(t)
	ids := []string{"replaced", "reserved", "unchanged"}
	cleanup := service.NewSourceDirCleanup()
	for _, id := range ids {
		relative := id + "/01.cbz"
		createOPDSHandlerComic(t, id, relative, "comic", "books")
		writeWorkDeleteFile(t, root, relative)
		file, err := service.GlobalFileResolver.ResolveContentPath(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := cleanup.RemoveResolvedFile(id, file); err != nil {
			t.Fatal(err)
		}
	}
	// Neither a replacement directory nor a newly configured mount is ours.
	parent, moved := filepath.Join(root, "replaced"), filepath.Join(root, "moved")
	if err := os.Rename(parent, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	reserved := filepath.Join(root, "reserved")
	createWorkDeleteLibrary(t, "new", t.TempDir(), reserved)
	if _, err := store.BatchDeleteComics(ids); err != nil {
		t.Fatal(err)
	}
	cleanup.PruneAfterDelete(ids)
	for _, dir := range []string{parent, moved, reserved} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("changed directory %s: %v", dir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "unchanged")); !os.IsNotExist(err) {
		t.Fatalf("unchanged directory should be pruned: %v", err)
	}
}

func writeMinimalEpub(t *testing.T, target string) {
	t.Helper()
	file, err := os.Create(target)
	if err != nil {
		t.Fatalf("create epub: %v", err)
	}
	writer := zip.NewWriter(file)

	writeEntry := func(name, content string) {
		t.Helper()
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create epub entry %s: %v", name, err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatalf("write epub entry %s: %v", name, err)
		}
	}

	writeEntry("mimetype", "application/epub+zip")
	writeEntry("META-INF/container.xml", `<?xml version="1.0"?>
<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`)
	writeEntry("OEBPS/content.opf", `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Robinson Crusoe</dc:title></metadata>
  <manifest><item id="chapter1" href="chapter1.xhtml" media-type="application/xhtml+xml"/></manifest>
  <spine><itemref idref="chapter1"/></spine>
</package>`)
	writeEntry("OEBPS/chapter1.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Chapter 1</title></head><body><h1>Chapter 1</h1><p>Content</p></body></html>`)

	if err := writer.Close(); err != nil {
		file.Close()
		t.Fatalf("close epub writer: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close epub file: %v", err)
	}
}
