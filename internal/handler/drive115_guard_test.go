package handler

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestDrive115RejectLocalLibraryPaths(t *testing.T) {
	r, cookie, root := setupWorkDeleteTest(t)
	const api = "/api/admin/libraries"
	for _, body := range []gin.H{
		{"name": "bad", "type": "comic", "rootPath": " ym115://books "},
		{"name": "bad", "type": "comic", "rootPaths": []string{root, "ym115://extra"}},
	} {
		for method, url := range map[string]string{http.MethodPost: api, http.MethodPut: api + "/books"} {
			w := performAuthedRequest(r, method, url, body, cookie)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "115") {
				t.Fatalf("%s %s: %d %s", method, url, w.Code, w.Body.String())
			}
		}
	}
	lib, err := store.GetLibraryByID("books")
	if err != nil || lib == nil || lib.RootPath != root || len(lib.RootPaths) != 1 {
		t.Fatalf("local roots changed: %+v %v", lib, err)
	}
}

func TestDrive115MixedDeletePreservesBothSources(t *testing.T) {
	r, cookie, root := setupWorkDeleteTest(t)
	// Simulate a legacy row with only the reserved URI as a source marker.
	createWorkDeleteLibrary(t, "remote", t.TempDir(), root)
	if _, err := store.DB().Exec(`UPDATE Library SET rootPath='ym115://books' WHERE id='remote'`); err != nil {
		t.Fatal(err)
	}
	createOPDSHandlerComic(t, "local-book", "local.cbz", "comic", "books")
	createOPDSHandlerComic(t, "remote-book", "remote.cbz", "comic", "remote")
	local := writeWorkDeleteFile(t, root, "local.cbz")
	shadow := writeWorkDeleteFile(t, root, "remote.cbz")
	for _, physical := range []bool{true, false} {
		body := gin.H{"action": "delete", "comicIds": []string{"local-book", "remote-book"}, "deleteFiles": physical, "confirmExpandedDelete": true}
		for _, url := range []string{"/api/comics/batch", "/api/works/batch"} {
			w := performAuthedRequest(r, http.MethodPost, url, body, cookie)
			if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "115") {
				t.Fatalf("%s: %d %s", url, w.Code, w.Body.String())
			}
		}
	}
	for _, id := range []string{"local-book", "remote-book"} {
		if comic, err := store.GetComicByID(id); err != nil || comic == nil {
			t.Fatalf("lost %s: %v", id, err)
		}
	}
	for _, path := range []string{local, shadow} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("touched %s: %v", path, err)
		}
	}
}
