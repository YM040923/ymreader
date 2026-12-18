package handler

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestReadingUpdatedFileCorrectsNonzeroPageCount(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	admin := registerAndLogin(t, r)
	root := t.TempDir()
	if err := store.CreateLibrary(&model.Library{ID: "readfile", Name: "Read file", Type: "comic", RootPath: root, Enabled: true, ScanEnabled: true}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "Book.cbz")
	data := createChapterImageCBZ(t)
	if err := os.WriteFile(file, data, 0644); err != nil {
		t.Fatal(err)
	}
	createWorkTestComics(t, "readfile", []workTestComic{{ID: "old-count", Path: "Book.cbz", Title: "Book"}})
	if err := store.UpdateComicPageCount("old-count", 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.InvalidateContentFileCaches("old-count", file) })
	res := performAuthedRequest(r, http.MethodGet, "/api/comics/old-count/pages", nil, admin)
	comic, err := store.GetComicByID("old-count")
	if res.Code != 200 || err != nil || comic == nil || comic.PageCount != 4 || comic.FileSize != int64(len(data)) {
		t.Fatalf("pages %d, stored=%+v err=%v", res.Code, comic, err)
	}
}

func TestRefreshWorkFiles(t *testing.T) {
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	admin := registerAndLogin(t, r)
	root := t.TempDir()
	if err := store.CreateLibrary(&model.Library{ID: "refresh", Name: "Refresh", RootPath: root, Type: "comic", Enabled: true, ScanEnabled: true, DefaultAccess: "read"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Work.cbz"), createChapterImageCBZ(t), 0644); err != nil {
		t.Fatal(err)
	}
	createWorkTestComics(t, "refresh", []workTestComic{{ID: "source", Path: "Work.cbz", Title: "Work"}})
	response := performAuthedRequest(r, http.MethodGet, "/api/works", nil, admin)
	var list struct{ Works []service.Work }
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || len(list.Works) != 1 || len(list.Works[0].Units) != 2 {
		t.Fatalf("work list: %s", response.Body.String())
	}
	url := "/api/works/" + list.Works[0].ID + "/refresh-files"
	reader := createWorkTestUserSession(t, "read-only", "refresh-test")
	denied := performAuthedRequest(r, http.MethodPost, url, nil, reader)
	if denied.Code != http.StatusForbidden && denied.Code != http.StatusNotFound {
		t.Fatalf("read-only status: %d", denied.Code)
	}
	response = performAuthedRequest(r, http.MethodPost, url, nil, admin)
	var result struct{ Refreshed, Updated, Failed int }
	if err := json.Unmarshal(response.Body.Bytes(), &result); response.Code != 200 || err != nil || result.Refreshed != 1 || result.Updated != 1 || result.Failed != 0 {
		t.Fatalf("expected one physical source: %d %s", response.Code, response.Body.String())
	}
	response = performAuthedRequest(r, http.MethodPost, "/api/comics/source/refresh-file", nil, admin)
	var file service.FileRefreshResult
	if err := json.Unmarshal(response.Body.Bytes(), &file); response.Code != 200 || err != nil || file.Changed || file.PageCount != 4 {
		t.Fatalf("unchanged source: %d %s", response.Code, response.Body.String())
	}
	if err := os.WriteFile(filepath.Join(root, "Work.cbz"), []byte("unfinished"), 0644); err != nil {
		t.Fatal(err)
	}
	response = performAuthedRequest(r, http.MethodPost, url, nil, admin)
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unreadable file: %d %s", response.Code, response.Body.String())
	}
	if comic, err := store.GetComicByID("source"); err != nil || comic == nil || comic.PageCount != 4 {
		t.Fatalf("failed refresh lost previous count: %+v %v", comic, err)
	}
}
