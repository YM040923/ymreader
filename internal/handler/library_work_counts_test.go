package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestWorkDeletionUpdatesCountsOnlyForFullyRemovedWorks(t *testing.T) {
	r, cookie, root := setupWorkDeleteTest(t)
	createWorkTestComics(t, "books", []workTestComic{
		{ID: "first", Path: "长篇/第001话.cbz", Title: "第001话"},
		{ID: "missing", Path: "长篇/第002话.cbz", Title: "第002话"},
		{ID: "single", Path: "短篇.cbz", Title: "短篇"},
	})
	writeWorkDeleteFile(t, root, "长篇/第001话.cbz")
	writeWorkDeleteFile(t, root, "短篇.cbz")
	ids := workDeleteIDs(t, r, cookie)
	if ids["first"] == "" || ids["first"] != ids["missing"] || ids["single"] == ids["first"] {
		t.Fatalf("expected two works: %v", ids)
	}
	body := map[string]any{"workIds": []string{ids["first"], ids["single"]}, "action": "delete", "deleteFiles": true}
	resp := performAuthedRequest(r, http.MethodPost, "/api/works/batch", body, cookie)
	if resp.Code != http.StatusInternalServerError {
		t.Fatalf("expected partial deletion: %d %s", resp.Code, resp.Body.String())
	}
	check := func(want int) {
		t.Helper()
		works, _, files, err := store.GetLibraryWorkCounts("books")
		if err != nil || works != want || files != want {
			t.Fatalf("works=%d files=%d want=%d err=%v", works, files, want, err)
		}
	}
	check(1)
	resp = performAuthedRequest(r, http.MethodDelete, "/api/works/"+ids["missing"], nil, cookie)
	if resp.Code != http.StatusOK {
		t.Fatalf("record-only delete: %d %s", resp.Code, resp.Body.String())
	}
	check(0)
}

func TestAdminLibraryCountsExposeWorksUnitsAndFilesSeparately(t *testing.T) {
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	cookie := registerAndLogin(t, r)
	createWorkTestLibrary(t, "library-counts-work", "Library counts", "private")
	createWorkTestComics(t, "library-counts-work", []workTestComic{
		{ID: "library-counts-1", Path: "作品/第001话.cbz", Title: "第001话"},
		{ID: "library-counts-2", Path: "作品/第002话.cbz", Title: "第002话"},
	})
	result, err := store.GetAllComics(store.ComicListOptions{
		ContentType: "comic", LibraryIDs: []string{"library-counts-work"}, FilterLibraryIDs: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	works := service.BuildWorksFromComicList(result.Comics, service.WorkBuildOptions{})
	if err := service.PersistAndApplyLogicalWorks(works); err != nil {
		t.Fatal(err)
	}

	response := performAuthedRequest(r, http.MethodGet, "/api/admin/libraries", nil, cookie)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Libraries []struct {
			ID         string `json:"id"`
			ComicCount int    `json:"comicCount"`
			WorkCount  int    `json:"workCount"`
			UnitCount  int    `json:"unitCount"`
			FileCount  int    `json:"fileCount"`
		} `json:"libraries"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	for _, library := range payload.Libraries {
		if library.ID != "library-counts-work" {
			continue
		}
		if library.WorkCount != 1 || library.UnitCount != 2 || library.FileCount != 2 || library.ComicCount != 1 {
			t.Fatalf("unexpected library counts: %#v", library)
		}
		return
	}
	t.Fatal("test library missing from response")
}

func TestAccessibleLibraryCountsExposeLogicalWorks(t *testing.T) {
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	cookie := registerAndLogin(t, r)
	createWorkTestLibrary(t, "accessible-counts-work", "Accessible counts", "private")
	createWorkTestComics(t, "accessible-counts-work", []workTestComic{
		{ID: "accessible-counts-1", Path: "作品/第001话.cbz", Title: "第001话"},
		{ID: "accessible-counts-2", Path: "作品/第002话.cbz", Title: "第002话"},
	})
	result, err := store.GetAllComics(store.ComicListOptions{
		ContentType: "comic", LibraryIDs: []string{"accessible-counts-work"}, FilterLibraryIDs: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	works := service.BuildWorksFromComicList(result.Comics, service.WorkBuildOptions{})
	if err := service.PersistAndApplyLogicalWorks(works); err != nil {
		t.Fatal(err)
	}

	response := performAuthedRequest(r, http.MethodGet, "/api/libraries/accessible", nil, cookie)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Libraries []struct {
			ID         string `json:"id"`
			ComicCount int    `json:"comicCount"`
			WorkCount  int    `json:"workCount"`
			UnitCount  int    `json:"unitCount"`
			FileCount  int    `json:"fileCount"`
		} `json:"libraries"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	for _, library := range payload.Libraries {
		if library.ID != "accessible-counts-work" {
			continue
		}
		if library.WorkCount != 1 || library.ComicCount != 1 ||
			library.UnitCount != 2 || library.FileCount != 2 {
			t.Fatalf("unexpected accessible counts: %#v", library)
		}
		return
	}
	t.Fatal("test library missing from accessible response")
}
