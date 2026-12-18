package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestMetadataSourceSettingsAdminOnly(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	admin := registerAndLogin(t, r)
	viewer := createWorkTestUserSession(t, "viewer", "viewer-sources")
	const path = "/api/metadata/sources"
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		if res := performAuthedRequest(r, method, path, nil, viewer); res.Code != http.StatusForbidden {
			t.Fatalf("viewer %s: %d", method, res.Code)
		}
	}
	res := performAuthedRequest(r, http.MethodGet, path, nil, admin)
	var prefs service.MetadataSourcePreferences
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &prefs) != nil || len(prefs.Global) != 7 || prefs.Configured {
		t.Fatal(res.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "metadata-sources.json")); !os.IsNotExist(err) {
		t.Fatal("GET wrote preferences")
	}
	createWorkTestLibrary(t, "sources", "Sources", "private")
	prefs.Global[0], prefs.Global[6] = prefs.Global[6], prefs.Global[0]
	prefs.Global[0].Enabled = true
	res = performAuthedRequest(r, http.MethodPut, path, map[string]interface{}{"libraryId": "sources", "sources": prefs.Global}, admin)
	if res.Code != http.StatusOK {
		t.Fatal(res.Body.String())
	}
	saved, err := service.LoadMetadataSources()
	if err != nil || len(saved.Libraries["sources"]) != 7 || saved.Libraries["sources"][0].ID != "bilibili" || saved.Global[6].Enabled {
		t.Fatalf("unexpected scopes: %+v, %v", saved, err)
	}
}

func TestWorkScrapeSelectionAndProtectedSync(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	admin := registerAndLogin(t, r)
	createWorkTestLibrary(t, "apply", "Apply", "private")
	createWorkTestComics(t, "apply", []workTestComic{
		{ID: "first", Path: "山海手记/第001话.cbz", Title: "第001话"},
		{ID: "second", Path: "山海手记/第002话.cbz", Title: "第002话"},
	})
	works, err := service.LibraryScrapeWorks("apply")
	if err != nil || len(works) != 1 {
		t.Fatalf("works: %+v %v", works, err)
	}
	if err := service.PrepareLibraryScrapeWorks(works); err != nil {
		t.Fatal(err)
	}
	work := works[0]
	resetWorkCatalogCache()
	path := "/api/works/" + work.ID + "/apply-metadata"
	post := func(body map[string]interface{}, code int) string {
		t.Helper()
		res := performAuthedRequest(r, http.MethodPost, path, body, admin)
		if res.Code != code {
			t.Fatalf("got %d: %s", res.Code, res.Body.String())
		}
		return res.Body.String()
	}
	body := map[string]interface{}{
		"metadata": map[string]interface{}{"source": "ai_recognize", "author": "林岚", "tags": "日常，冒险,日常", "externalRating": 9, "coverUrl": ":bad"},
		"fields":   []string{}, "syncToVolumes": true, "syncRating": true, "syncTags": true,
	}
	post(body, http.StatusBadRequest)
	body["fields"] = []string{"unknown"}
	post(body, http.StatusBadRequest)
	delete(body, "fields")
	post(body, http.StatusBadRequest)
	if _, err := store.DB().Exec(`UPDATE LogicalWork SET externalRating=7, coverUrl='old', coverSource='uploaded' WHERE id=?`, work.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateComicFields("first", map[string]interface{}{"externalRating": 6}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateComicFields("second", map[string]interface{}{"metadataSource": "manual"}); err != nil {
		t.Fatal(err)
	}
	body["fields"] = []string{"tags"}
	if got := post(body, http.StatusOK); !strings.Contains(got, `"status":"success"`) {
		t.Fatal(got)
	}
	row, err := store.GetLogicalWork(work.ID)
	if err != nil || row == nil || row.Author != "" || row.MetadataLocked {
		t.Fatalf("tags-only changed metadata: %+v %v", row, err)
	}
	if got := post(body, http.StatusOK); !strings.Contains(got, `"status":"skipped"`) {
		t.Fatalf("duplicate tags counted as success: %s", got)
	}
	delete(body, "fields")
	body["applyAll"] = true
	if got := post(body, http.StatusOK); !strings.Contains(got, `"syncSuccess":1`) {
		t.Fatal(got)
	}
	row, err = store.GetLogicalWork(work.ID)
	if err != nil || row == nil || row.Author != "林岚" || row.CoverURL != "old" || row.ExternalRating == nil || *row.ExternalRating != 7 {
		t.Fatalf("incorrect apply-all: %+v %v", row, err)
	}
	first, _ := store.GetComicByID("first")
	second, _ := store.GetComicByID("second")
	if first == nil || first.ExternalRating == nil || *first.ExternalRating != 6 || len(first.Tags) != 2 || first.Author != "林岚" ||
		second == nil || second.Author != "" || len(second.Tags) != 0 {
		t.Fatalf("incorrect sync: %+v %+v", first, second)
	}
	body["overwrite"] = true
	if got := post(body, http.StatusOK); !strings.Contains(got, `"status":"skipped"`) {
		t.Fatal("locked Work was not skipped: " + got)
	}
	if _, failed, err := syncScrapedVolumes([]string{"absent"}, service.ComicMetadata{Author: "x"}, nil, false, false); failed != 1 || err == nil {
		t.Fatal("missing unit reported as a successful sync")
	}
	prefs, err := service.LoadMetadataSources()
	if err != nil {
		t.Fatal(err)
	}
	for i := range prefs.Global {
		prefs.Global[i].Enabled = false
	}
	if _, err := service.SaveMetadataSources("", false, prefs.Global); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"/api/metadata/batch-library/apply", "/api/metadata/batch-selected", "/api/metadata/batch"} {
		res := performAuthedRequest(r, http.MethodPost, endpoint, map[string]interface{}{
			"targets": []map[string]string{{"entityType": "work", "id": work.ID}}, "mode": "all",
		}, admin)
		want := `"skipped":1`
		if strings.Contains(endpoint, "batch-library") {
			want = `"total":0`
		}
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), want) {
			t.Fatalf("%s: %s", endpoint, res.Body.String())
		}
	}
}

func TestManualReplacementTwiceIncludesLockedCoverAndTags(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	admin := registerAndLogin(t, r)
	createWorkTestLibrary(t, "manual-apply", "手选", "private")
	createWorkTestComics(t, "manual-apply", []workTestComic{{ID: "unit-a", Title: "旧名", Path: "旧名.cbz"}})
	work := fetchSingleWorkForTest(t, r, admin, "")
	if err := service.PrepareLibraryScrapeWorks([]service.Work{work}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`UPDATE LogicalWork SET metadataSource='manual',metadataLocked=1,coverSource='page',coverLocked=1,coverPage=0,publisher='旧出版社',coverUrl='old',author='旧署名' WHERE id=?`, work.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceLogicalWorkAndComicTags(work.ID, []string{"unit-a"}, []string{"旧标签"}); err != nil {
		t.Fatal(err)
	}
	key := archive.WorkCoverCacheName(work.ID)
	if err := archive.SaveThumbnail(key, []byte("old")); err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	png := createTestPNG(t)
	calls := 0
	http.DefaultTransport = comicSearchFixture(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "covers.invalid" || req.URL.Path == "/bad" {
			return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(png)))}, nil
	})
	post := func(meta map[string]any, replace bool, want string) {
		t.Helper()
		body := map[string]any{"applyAll": true, "metadata": meta, "overwrite": replace, "syncTags": true}
		res := performAuthedRequest(r, http.MethodPost, "/api/works/"+work.ID+"/apply-metadata", body, admin)
		if res.Code != 200 || !strings.Contains(res.Body.String(), `"status":"`+want+`"`) {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	prevURL := ""
	for _, source := range []string{"bilibili", "tencent"} {
		url := "https://covers.invalid/" + source
		meta := map[string]any{"source": source, "title": source + "标题", "author": source, "genre": source, "description": source + "简介", "coverUrl": url, "year": 2022, "externalRating": 8.5, "externalRatingMax": 10, "externalRatingSource": source}
		post(meta, false, "skipped")
		post(meta, true, "success")
		row, err := store.GetLogicalWork(work.ID)
		if err != nil || row == nil || row.MetadataSource != source || !row.MetadataLocked || !row.CoverLocked || row.CoverURL != url || row.CoverComicID != "" || row.CoverPage != nil || row.CoverSource != "remote" || row.Author != source || row.Title != source+"标题" || row.Description != source+"简介" || row.Publisher != "旧出版社" || row.ExternalRatingSource != source {
			t.Fatalf("replacement mismatch %#v %v", row, err)
		}
		tags, err := store.GetLogicalWorkTags(work.ID)
		file, fileErr := store.GetComicByID("unit-a")
		if err != nil || fileErr != nil || file == nil || file.Title != "旧名" || len(tags) != 1 || tags[0].Name != source || len(file.Tags) != 1 || file.Tags[0].Name != source {
			t.Fatal("tags or original unit", tags, err, fileErr)
		}
		displayed := fetchSingleWorkForTest(t, r, admin, "")
		if displayed.Title != row.Title || displayed.CoverURL == prevURL || !strings.Contains(displayed.CoverURL, "/cover?v=") || displayed.Author != source {
			t.Fatal("stale shelf metadata", displayed.Title, displayed.CoverURL)
		}
		prevURL = displayed.CoverURL
		res := performAuthedRequest(r, http.MethodGet, prevURL, nil, admin)
		if res.Code != 200 || res.Body.Len() <= 3 || !strings.HasPrefix(res.Header().Get("Content-Type"), "image/") {
			t.Fatal("stale thumbnail", res.Code)
		}
	}
	if calls != 2 {
		t.Fatal("protected request fetched cover", calls)
	}
	post(map[string]any{"author": "第三署名", "source": "bangumi", "coverUrl": "https://covers.invalid/bad"}, true, "warning")
	row, err := store.GetLogicalWork(work.ID)
	if err != nil || row.Author != "第三署名" || row.CoverURL != "https://covers.invalid/tencent" || store.BuildLogicalWorkCoverURL(work.ID) != prevURL {
		t.Fatal("bad cover discarded prior selection", err)
	}
	if err := service.ApplyWorkMetadataContext(context.Background(), work, false, service.ComicMetadata{Source: "anilist", Author: "自动", CoverURL: "https://covers.invalid/auto"}); !errors.Is(err, service.ErrMetadataProtected) || calls != 3 {
		t.Fatal("automatic write bypassed manual lock", err, calls)
	}
}

func TestMetadataCloudQueryAndProtectedAI(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	work := service.Work{ID: "work", Title: "山海手记", LibraryID: "d115_scope", RepresentativeComicID: "c115_book", CoverURL: "/thumbnail"}
	target := metadataTarget{Work: &work, EntityID: work.ID, EntityType: "work", Title: work.Title, Author: "林岚", Filename: "目录/第1卷.cbz"}
	if !target.cloud() || metadataTargetSearchQuery(target) != work.Title {
		t.Fatal("cloud search must only use the Work title")
	}
	progress := metadataProgressEvent(target, 1, 1)
	if progress["libraryId"] != work.LibraryID || progress["coverUrl"] != nil {
		t.Fatal("cloud progress exposed a thumbnail fetch")
	}
	prefs, err := service.LoadMetadataSources()
	if err != nil {
		t.Fatal(err)
	}
	for i := range prefs.Global {
		prefs.Global[i].Enabled = false
	}
	if _, err := service.SaveMetadataSources(work.LibraryID, false, prefs.Global); err != nil {
		t.Fatal(err)
	}
	if _, _, err := executeAIMetadataTarget(context.Background(), target, service.AIConfig{}, "zh", false, false); !errors.Is(err, service.ErrNoMetadataSources) {
		t.Fatalf("cloud AI ignored disabled library sources: %v", err)
	}
	target.LogicalWork = &store.LogicalWork{ID: work.ID, LibraryID: work.LibraryID, MetadataLocked: true}
	if _, _, err := executeAIMetadataTarget(context.Background(), target, service.AIConfig{}, "zh", true, false); !errors.Is(err, service.ErrMetadataProtected) {
		t.Fatalf("AI did not skip locked work: %v", err)
	}
}

func TestMetadataPartialCoverAndNoChanges(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	createWorkTestLibrary(t, "partial", "Partial", "private")
	createWorkTestComics(t, "partial", []workTestComic{{ID: "unit", Path: "山海手记.cbz", Title: "山海手记"}})
	works, err := service.LibraryScrapeWorks("partial")
	if err != nil || len(works) != 1 {
		t.Fatalf("works: %+v %v", works, err)
	}
	if err := service.PrepareLibraryScrapeWorks(works); err != nil {
		t.Fatal(err)
	}
	empty := ""
	if err := store.UpdateLogicalWorkCover(works[0].ID, store.LogicalWorkCoverUpdate{CoverComicID: &empty}); err != nil {
		t.Fatal(err)
	}
	meta := service.ComicMetadata{Source: "test", Author: "林岚", CoverURL: ":invalid"} // rejected before transport
	if err := service.ApplyWorkMetadataContext(context.Background(), works[0], false, meta); !errors.Is(err, service.ErrMetadataPartial) {
		t.Fatalf("expected partial: %v", err)
	}
	row, err := store.GetLogicalWork(works[0].ID)
	if err != nil || row == nil || row.CoverURL != "" || row.Author != meta.Author {
		t.Fatalf("failed cover persisted: %+v %v", row, err)
	}
	if err := service.ApplyWorkMetadataContext(context.Background(), works[0], true, meta); !errors.Is(err, service.ErrMetadataUnchanged) {
		t.Fatalf("no-op reported as successful: %v", err)
	}
	target := metadataTarget{EntityType: "work", EntityID: row.ID, Work: &works[0], Title: works[0].Title, ContentType: "comic"}
	applyScrapeRow(&target, *row)
	report := service.MetadataSearchReport{Results: []service.ComicMetadata{
		{Title: target.Title, Author: meta.Author, Genre: "日常", Source: "bangumi"},
		{Title: target.Title, Author: "不同作者", Description: "后源简介", Source: "mangadex"},
	}}
	target.outcome = &metadataOutcome{}
	source, title, err := resolveMetadataResults(context.Background(), target, report, nil, "zh", false, true)
	if err != nil || source != "bangumi" || title != target.Title || target.outcome.fields["简介"] != "mangadex" || target.outcome.fields["题材"] != "bangumi" || target.outcome.fields["作者"] != "" {
		t.Fatalf("missing field provenance: %s %s %v %+v", source, title, err, target.outcome)
	}
	row, err = store.GetLogicalWork(target.EntityID)
	if err != nil || row.Author != meta.Author || row.Description != "后源简介" || row.Genre != "日常" || row.Year != nil {
		t.Fatalf("wrong fields: %+v %v", row, err)
	}
	if _, _, err = resolveMetadataResults(context.Background(), target, report, nil, "zh", false, true); !errors.Is(err, service.ErrMetadataUnchanged) {
		t.Fatalf("no-op was not skipped: %v", err)
	}
}
