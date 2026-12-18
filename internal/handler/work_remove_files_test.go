package handler

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func selectedFile(unit service.WorkUnit) service.WorkFileSelection {
	return service.WorkFileSelection{ComicID: unit.ComicID, UnitID: unit.ID, RelativePath: unit.RelativePath}
}

func TestRemoveFilesPreservesOtherEditionsAndProgress(t *testing.T) {
	f := newShelfFixture(t)
	paths := []string{"画集/第一卷.cbz", "画集/第一卷.zip", "画集/第二卷.cbz"}
	for _, path := range paths {
		writeWorkDeleteFile(t, f.root, path)
	}
	work := f.books(paths...)[0]
	if len(work.Units) != 2 || len(work.Units[0].Editions) != 2 {
		t.Fatalf("unexpected works: %+v", work)
	}
	keep, remove := work.Units[0].Editions[0], work.Units[0].Editions[1]
	f.read(work.ID, keep, 5)
	endpoint := "works/" + work.ID + "/remove-files"
	body := gin.H{"files": []service.WorkFileSelection{selectedFile(remove)}, "deleteFiles": true}
	reader := f
	reader.cookie = createWorkTestUserSession(t, "viewer", "viewer-session")
	if err := store.SetUserLibraryAccess("viewer", []store.LibraryAccessReq{{LibraryID: "books", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	reader.request("POST", endpoint, body, 403, nil)
	wrong := selectedFile(keep)
	wrong.RelativePath = "other.cbz"
	f.request("POST", endpoint, gin.H{"files": []service.WorkFileSelection{selectedFile(remove), wrong}, "deleteFiles": true}, 409, nil)
	f.request("POST", endpoint, gin.H{"files": body["files"]}, 400, nil)
	if _, err := os.Stat(filepath.Join(f.root, remove.RelativePath)); err != nil {
		t.Fatalf("invalid request deleted a file: %v", err)
	}
	var result struct {
		DeletedCount, DeletedFiles int
		WorkRemoved                bool
	}
	f.request("POST", endpoint, body, 200, &result)
	if result.WorkRemoved || result.DeletedCount != 1 || result.DeletedFiles != 1 {
		t.Fatalf("unexpected edition removal: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(f.root, remove.RelativePath)); !os.IsNotExist(err) {
		t.Fatalf("selected file still exists: %v", err)
	}
	var remaining service.Work
	f.request("GET", "works/"+work.ID, nil, 200, &remaining)
	if remaining.FileCount != 2 || remaining.ContinueComicID != keep.ComicID || remaining.ContinuePage != 5 {
		t.Fatalf("sibling progress lost: %+v", remaining)
	}
	f.request("POST", endpoint, gin.H{"files": []service.WorkFileSelection{selectedFile(keep), selectedFile(work.Units[1])}, "deleteFiles": false}, 200, &result)
	if !result.WorkRemoved || result.DeletedCount != 2 || result.DeletedFiles != 0 {
		t.Fatalf("unexpected record removal: %+v", result)
	}
	for _, file := range []service.WorkUnit{keep, work.Units[1]} {
		if _, err := os.Stat(filepath.Join(f.root, file.RelativePath)); err != nil {
			t.Fatalf("record-only deletion touched disk: %v", err)
		}
	}
	var ignored int
	if err := store.DB().QueryRow(`SELECT count(*) FROM LibraryIgnoredContent WHERE libraryId='books'`).Scan(&ignored); err != nil || ignored != 2 {
		t.Fatalf("expected two ignored files, %d: %v", ignored, err)
	}
}

func TestRemoveFilesRejectsInternalChapter(t *testing.T) {
	f := newShelfFixture(t)
	path := filepath.Join(f.root, "合订本.cbz")
	if err := os.WriteFile(path, createChapterImageCBZ(t), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.InvalidateContentFileCaches("packed", path) })
	createOPDSHandlerComic(t, "packed", "合订本.cbz", "comic", "books")
	f.exec(`UPDATE Comic SET pageCount=4 WHERE id='packed'`)
	work := fetchSingleWorkForTest(t, f.r, f.cookie, "")
	if len(work.Units) != 2 {
		t.Fatal("expected two internal chapters")
	}
	for _, physical := range []bool{false, true} {
		f.request("POST", "works/"+work.ID+"/remove-files", gin.H{"files": []service.WorkFileSelection{selectedFile(work.Units[0])}, "deleteFiles": physical}, 409, nil)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if n, err := store.CountComics(); err != nil || n != 1 {
		t.Fatalf("lost archive: %d %v", n, err)
	}
}

func TestRemoveFilesAcrossDirectoriesRequiresConfirmation(t *testing.T) {
	f := newShelfFixture(t)
	paths := []string{"画集/第一季/01.cbz", "画集/第二季/02.cbz"}
	for _, path := range paths {
		writeWorkDeleteFile(t, f.root, path)
	}
	work := f.books(paths...)[0]
	if len(work.Units) != 2 {
		t.Fatalf("expected grouped chapters: %+v", work)
	}
	endpoint := "works/" + work.ID + "/remove-files"
	body := gin.H{"files": []service.WorkFileSelection{selectedFile(work.Units[0]), selectedFile(work.Units[1])}, "deleteFiles": true}
	f.request("POST", endpoint, body, 409, nil)
	for _, path := range paths {
		if _, err := os.Stat(filepath.Join(f.root, path)); err != nil {
			t.Fatal(err)
		}
	}
	body["confirmExpandedDelete"] = true
	f.request("POST", endpoint, body, 200, nil)
	if _, err := os.Stat(filepath.Join(f.root, "画集")); !os.IsNotExist(err) {
		t.Fatalf("empty seasons and their common parent should be removed: %v", err)
	}
	if _, err := os.Stat(f.root); err != nil {
		t.Fatalf("library root: %v", err)
	}
	if n, err := store.CountComics(); err != nil || n != 0 {
		t.Fatalf("remaining: %d %v", n, err)
	}
}
