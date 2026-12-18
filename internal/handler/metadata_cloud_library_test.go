package handler

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/middleware"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestCloudMetadataReuseScopeAndBlankOnlyWrite(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	cookie := registerAndLogin(t, r)
	viewer := createWorkTestUserSession(t, "scoped-reader", "reader-session")
	const title = "仙子请听我解释"
	createWorkTestLibrary(t, "donor", "Private", "private")
	createWorkTestComics(t, "donor", []workTestComic{{ID: "donor-file", Title: title, Path: title + ".cbz"}})
	works, err := service.LibraryScrapeWorks("donor")
	if err != nil || len(works) != 1 {
		t.Fatalf("local fixture: %v, %v", works, err)
	}
	if err := service.PrepareLibraryScrapeWorks(works); err != nil {
		t.Fatal(err)
	}
	localID := works[0].ID
	author, desc, genre, src, year := "林岚", "同一份作品简介", "仙侠", "bangumi", 2021
	if err := store.UpdateLogicalWorkMetadata(localID, store.LogicalWorkMetadataUpdate{
		Author: &author, Description: &desc, Genre: &genre, MetadataSource: &src, Year: &year,
	}); err != nil {
		t.Fatal(err)
	}
	private := "/api/private/donor-cover"
	if err := store.UpdateLogicalWorkCover(localID, store.LogicalWorkCoverUpdate{CoverURL: &private}); err != nil {
		t.Fatal(err)
	}
	cloudID, err := store.CreateDrive115Library("900001", "101", "101", "115")
	if err != nil {
		t.Fatal(err)
	}
	source := store.Drive115Source{LibraryID: cloudID, Account: "900001", Folder: "101", Enabled: true}
	books := []store.Drive115Book{{Drive115Object: store.Drive115Object{ID: "01", Name: title + ".cbz", Size: 1024, PickCode: "offline"}}}
	if _, err := store.ApplyDrive115Snapshot(context.Background(), source, books); err != nil {
		t.Fatal(err)
	}
	targets, err := cloudLibraryScrapeTargets(cloudID)
	if err != nil || len(targets) != 1 {
		t.Fatalf("cloud fixture: %v %v", targets, err)
	}
	target := targets[0]
	request := func(token, query string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/api/metadata/batch-library/"+cloudID+query, nil)
		c.Request.AddCookie(&http.Cookie{Name: middleware.SessionCookie, Value: token})
		return c
	}
	if refs := metadataReferences(request(viewer, "")); len(refs) != 0 {
		t.Fatal("private reference visible to unrelated reader")
	}
	if refs := metadataReferences(request(cookie, "?libraryIds="+cloudID)); len(refs) != 0 {
		t.Fatal("explicit scope was widened")
	}
	c := request(cookie, "")
	target.userID = getUserID(c)
	target.local = metadataReferences(c)[service.MetadataTitleKey(target.Title)]
	prefs, err := service.LoadMetadataSources()
	if err != nil || len(target.local) != 1 {
		t.Fatalf("authorized reference missing: %d %v", len(target.local), err)
	}
	if _, ok := target.verifiedLocal(prefs, service.ComicMetadata{}); ok {
		t.Fatal("same title alone authorized a transfer")
	}
	if err := store.UpdateLogicalWorkMetadata(target.EntityID, store.LogicalWorkMetadataUpdate{Author: &author, Description: &desc}); err != nil {
		t.Fatal(err)
	}
	before, err := store.GetLogicalWork(target.EntityID)
	if err != nil || before == nil {
		t.Fatal("cloud row unavailable")
	}
	applyScrapeRow(&target, *before)
	if err := store.SetUserLibraryAccess("scoped-reader", []store.LibraryAccessReq{{LibraryID: cloudID, CanView: true}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := target.verifiedLocal(prefs, service.ComicMetadata{}); ok {
		t.Fatal("private data would reach an additional reader")
	}
	if err := store.SetUserLibraryAccess("scoped-reader", nil); err != nil {
		t.Fatal(err)
	}
	patch, ok := target.verifiedLocal(prefs, service.ComicMetadata{})
	if !ok || patch.Genre != genre || patch.Author != "" || patch.Description != "" || patch.CoverURL != "" || patch.Year == nil || *patch.Year != year {
		t.Fatalf("unexpected patch: %+v", patch)
	}
	got, name, err := applyMetadataMatch(context.Background(), target, patch, "zh", false, true, "")
	if err != nil || got != src || name != title {
		t.Fatalf("apply failed: %s %s %v", got, name, err)
	}
	after, err := store.GetLogicalWork(target.EntityID)
	if err != nil || after == nil || after.Author != author || after.Description != desc || after.Genre != genre || after.CoverURL != before.CoverURL || after.CoverComicID != before.CoverComicID || after.MetadataLocked {
		t.Fatalf("unexpected target: %+v %v", after, err)
	}
	unchanged, err := store.GetLogicalWork(localID)
	if err != nil || unchanged == nil || unchanged.CoverURL != private || unchanged.Genre != genre || unchanged.MetadataLocked {
		t.Fatal("source changed")
	}
	applyScrapeRow(&target, *after)
	if _, _, err := applyMetadataMatch(context.Background(), target, patch, "zh", false, true, ""); service.MetadataStatus(err) != "skipped" || !strings.Contains(err.Error(), "没有可写入") {
		t.Fatalf("duplicate apply: %v", err)
	}
}

func TestCloudMetadataPhysicalEditionPartialFallback(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	admin := registerAndLogin(t, r)
	const title = "久保同学不放过我"
	createWorkTestLibrary(t, "local-books", "Books", "private")
	cloud, err := store.CreateDrive115Library("900001", "101", "101", "115")
	if err != nil {
		t.Fatal(err)
	}
	var books []store.Drive115Book
	var files []workTestComic
	for i := 1; i <= 12; i++ {
		id, name := fmt.Sprint(i), fmt.Sprintf("%s/第%02d卷.cbz", title, i)
		files = append(files, workTestComic{ID: id, Title: title, Path: name})
		books = append(books, store.Drive115Book{Drive115Object: store.Drive115Object{ID: id, Name: name, Size: int64(800000 + i), PickCode: "offline"}})
	}
	createWorkTestComics(t, "local-books", files)
	src := store.Drive115Source{LibraryID: cloud, Account: "900001", Folder: "101", Enabled: true}
	if _, err := store.ApplyDrive115Snapshot(context.Background(), src, books); err != nil {
		t.Fatal(err)
	}
	for i, book := range books {
		pages := 178
		if i == 0 {
			pages = 175 // 2133 pages, physical file order is irrelevant
		}
		if _, err := store.DB().Exec(`UPDATE Comic SET fileSize=?, pageCount=? WHERE filename=?`, book.Size, pages, book.Name); err != nil {
			t.Fatal(err)
		}
	}
	works, err := service.LibraryScrapeWorks("local-books")
	if err != nil || len(works) != 1 || works[0].PageCount != 2133 {
		t.Fatalf("local edition: %d %v", len(works), err)
	}
	if err := service.PrepareLibraryScrapeWorks(works); err != nil {
		t.Fatal(err)
	}
	author, genre, source := "雪森寧々", "校园", "bangumi"
	credited := "【雪森宁宁】" + title
	if err := store.UpdateLogicalWorkMetadata(works[0].ID, store.LogicalWorkMetadataUpdate{
		Title: &credited, Author: &author, Genre: &genre, MetadataSource: &source,
	}); err != nil {
		t.Fatal(err)
	}
	targets, err := cloudLibraryScrapeTargets(cloud)
	if err != nil || len(targets) != 1 || targets[0].Work.PageCount != 2133 {
		t.Fatalf("cloud edition: %d %v", len(targets), err)
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/api/metadata/batch", nil)
	c.Request.AddCookie(&http.Cookie{Name: middleware.SessionCookie, Value: admin})
	target := targets[0]
	target.userID = getUserID(c)
	target.local = metadataReferences(c)[service.MetadataTitleKey(target.Title, target.Author)]
	if len(target.local) != 1 {
		t.Fatalf("verified title not indexed: %q (%d)", target.Title, len(target.local))
	}
	resolve := func(hit service.ComicMetadata) (string, error) {
		report := service.MetadataSearchReport{Results: []service.ComicMetadata{hit}}
		src, _, err := resolveMetadataResults(context.Background(), target, report, nil, "zh", false, true)
		return src, err
	}
	sequel := service.ComicMetadata{Source: "mangadex", Title: title + "外传", Author: author, Description: "不可用"}
	if err := store.UpdateComicPageCount("1", 176); err != nil {
		t.Fatal(err)
	}
	if src, err := resolve(sequel); src != "" || service.MetadataStatus(err) != "skipped" {
		t.Fatalf("one-page mismatch accepted: %q %v", src, err)
	}
	if err := store.UpdateComicPageCount("1", 175); err != nil {
		t.Fatal(err)
	}
	if src, err := resolve(sequel); src != source || service.MetadataStatus(err) != "warning" || !strings.Contains(err.Error(), "仍缺：年份、简介") || !strings.Contains(err.Error(), "已核验") {
		t.Fatalf("partial patch lost: %q %v", src, err)
	}
	row, err := store.GetLogicalWork(target.EntityID)
	if err != nil || row == nil || row.Author != author || row.Genre != genre || row.Description != "" || row.Year != nil {
		t.Fatalf("partial row: %+v %v", row, err)
	}
	applyScrapeRow(&target, *row)
	y19, y20 := 2019, 2020
	report := service.MetadataSearchReport{Results: []service.ComicMetadata{
		{Source: "bangumi", Title: title, Author: "不同署名", Year: &y20, Description: "漫画简介"},
		{Source: "mangadex", Title: title, Author: "Yukimori Nene", Year: &y19, Genre: "恋爱"},
	}}
	target.outcome = &metadataOutcome{}
	primary, _, err := resolveMetadataResults(context.Background(), target, report, nil, "zh", false, true)
	if err != nil || primary != "bangumi" || target.outcome.fields["年份"] != primary || target.outcome.fields["简介"] != primary || len(target.outcome.fields) != 2 {
		t.Fatalf("unexpected supplement: %s %+v %v", primary, target.outcome, err)
	}
	row, err = store.GetLogicalWork(target.EntityID)
	if err != nil || row == nil || row.Year == nil || *row.Year != y20 || row.Description != "漫画简介" || row.Genre != genre || row.Author != author {
		t.Fatalf("primary year or existing text lost: %+v %v", row, err)
	}
}

func TestCloudCoverOnlyUpgradesFirstPageAndPreservesMetadata(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	admin := registerAndLogin(t, r)
	viewer := createWorkTestUserSession(t, "reader", "cover-viewer")
	id, err := store.CreateDrive115Library("900001", "101", "101", "115")
	if err != nil {
		t.Fatal(err)
	}
	src := store.Drive115Source{LibraryID: id, Account: "900001", Folder: "101", Enabled: true}
	var books []store.Drive115Book
	for i, title := range []string{"山海手记", "自选封面", "已有在线封面", "手工资料"} {
		books = append(books, store.Drive115Book{Drive115Object: store.Drive115Object{ID: fmt.Sprint(10 + i), Name: title + ".cbz", Size: 1234, PickCode: "offline"}})
	}
	if _, err := store.ApplyDrive115Snapshot(context.Background(), src, books); err != nil {
		t.Fatal(err)
	}
	targets, err := cloudLibraryScrapeTargets(id)
	if err != nil || len(targets) != 4 {
		t.Fatalf("targets=%d err=%v", len(targets), err)
	}
	var workID, fileID string
	for _, target := range targets {
		row := target.LogicalWork
		switch target.Title {
		case "山海手记":
			workID, fileID = row.ID, row.CoverComicID
			if row.CoverSource != "comic" || fileID == "" || row.CoverLocked {
				t.Fatal("missing automatic file cover")
			}
			if _, err := store.DB().Exec(`UPDATE LogicalWork SET author='原作者',description='保留简介',genre='奇幻',year=2021,metadataSource='tencent',externalRating=8 WHERE id=?`, workID); err != nil {
				t.Fatal(err)
			}
			if err := store.AddLogicalWorkAndComicTags([]string{workID}, nil, []string{"原有标签"}); err != nil {
				t.Fatal(err)
			}
		case "自选封面":
			err = store.UpdateWorkCover("work", row.ID, row.CoverComicID, "", 0)
		case "已有在线封面":
			url := "https://example.test/keep.jpg"
			err = store.UpdateLogicalWorkCover(row.ID, store.LogicalWorkCoverUpdate{CoverURL: &url})
		case "手工资料":
			manual := "manual"
			err = store.UpdateLogicalWorkMetadata(row.ID, store.LogicalWorkMetadataUpdate{MetadataSource: &manual})
		default:
			t.Fatal(target.Title)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.SaveThumbnail(archive.ThumbnailCacheName(fileID), []byte("first-page")); err != nil {
		t.Fatal(err)
	}
	prefs, err := service.LoadMetadataSources()
	if err != nil {
		t.Fatal(err)
	}
	for i := range prefs.Global {
		prefs.Global[i].Enabled = prefs.Global[i].ID == "bangumi" || prefs.Global[i].ID == "mangadex" || prefs.Global[i].ID == "kitsu"
	}
	if _, err := service.SaveMetadataSources(id, false, prefs.Global); err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	png := createTestPNG(t)
	var calls []string
	http.DefaultTransport = comicSearchFixture(func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.URL.Host+req.URL.Path)
		var data string
		switch req.URL.Host + req.URL.Path {
		case "api.bgm.tv/search/subject/山海手记":
			data = `{"list":[{"id":101,"name_cn":"山海手记","images":{"large":"https://example.test/bad.jpg"}}]}`
		case "api.bgm.tv/v0/subjects/101":
			data = `{"id":101,"platform":"漫画","tags":[{"name":"校园","count":5}]}`
		case "example.test/bad.jpg":
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
		case "api.mangadex.org/manga":
			data = `{"data":[{"id":"correct","attributes":{"title":{"zh-hans":"山海手记"},"description":{"zh-hans":"新简介"},"year":1999},"relationships":[{"type":"cover_art","attributes":{"fileName":"cover"}},{"type":"author","attributes":{"name":"不同署名"}}]}]}`
		case "uploads.mangadex.org/covers/correct/cover.256.jpg":
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(png))}, nil
		default:
			t.Errorf("unexpected request: %s", req.URL.Host)
			return &http.Response{StatusCode: http.StatusBadRequest, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	path := "/api/metadata/batch-library/" + id
	body := map[string]any{"mode": "covers", "lang": "zh"}
	if res := performAuthedRequest(r, http.MethodPost, path, body, viewer); res.Code != http.StatusForbidden || len(calls) != 0 {
		t.Fatal("viewer initiated a cover update")
	}
	res := performAuthedRequest(r, http.MethodPost, path, body, admin)
	stream := res.Body.String()
	if res.Code != http.StatusOK || !strings.Contains(stream, `"success":1`) || !strings.Contains(stream, `"total":1`) || !strings.Contains(stream, `"封面":"mangadex"`) || !strings.Contains(stream, `"coverOnly":true`) || !strings.Contains(stream, `/api/works/`+workID+`/cover?v=`) || len(calls) != 5 {
		t.Fatal(stream, calls)
	}
	row, err := store.GetLogicalWork(workID)
	if err != nil || row == nil || row.CoverComicID != "" || row.CoverSource != "remote" || row.CoverLocked || row.CoverURL != "https://uploads.mangadex.org/covers/correct/cover.256.jpg" || row.CoverAspectRatio != 1 || row.Author != "原作者" || row.MetadataSource != "tencent" || row.Description != "保留简介" || row.Year == nil || *row.Year != 2021 || row.Genre != "奇幻" || row.ExternalRating == nil || *row.ExternalRating != 8 {
		t.Fatal(row, err)
	}
	if tags, err := store.GetLogicalWorkTags(workID); err != nil || len(tags) != 1 || tags[0].Name != "原有标签" {
		t.Fatal(tags, err)
	}
	if data, err := archive.ReadThumbnail(archive.ThumbnailCacheName(fileID)); err != nil || string(data) != "first-page" {
		t.Fatal("the first page was overwritten", err)
	}
	for _, suffix := range []string{"", "&cached=1"} {
		cover := performAuthedRequest(r, http.MethodGet, store.BuildLogicalWorkCoverURL(workID)+suffix, nil, admin)
		if cover.Code != 200 || !strings.HasPrefix(cover.Header().Get("Content-Type"), "image/") || cover.Body.Len() == 0 || cover.Body.String() == "first-page" {
			t.Fatal("missing work image", suffix, cover.Code)
		}
	}
	if res := performAuthedRequest(r, http.MethodPost, path, body, admin); !strings.Contains(res.Body.String(), `"total":0`) || len(calls) != 5 {
		t.Fatal("repeated fetch", res.Body.String(), calls)
	}
}

func TestCloudLibraryScrape(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	admin := registerAndLogin(t, r)
	viewer := createWorkTestUserSession(t, "viewer", "viewer-session")
	create := func(folder string) store.Drive115Source {
		t.Helper()
		id, err := store.CreateDrive115Library("900001", folder, folder, folder)
		if err != nil {
			t.Fatal(err)
		}
		return store.Drive115Source{LibraryID: id, Account: "900001", Folder: folder, Enabled: true}
	}
	selected, other := create("101"), create("102")
	id := selected.LibraryID
	const prefix = "/api/metadata/batch-library/"
	post := func(path, cookie string, status int) string {
		t.Helper()
		res := performAuthedRequest(r, http.MethodPost, prefix+path, nil, cookie)
		if res.Code != status {
			t.Fatalf("%s: got %d, want %d: %s", path, res.Code, status, res.Body.String())
		}
		return res.Body.String()
	}
	post(id, viewer, http.StatusForbidden)
	post("local", admin, http.StatusBadRequest)
	post(id+","+other.LibraryID, admin, http.StatusForbidden)
	if !strings.Contains(post(id, admin, http.StatusConflict), "首次同步") {
		t.Fatal("unsynced library did not require a first sync")
	}
	apply := func(src store.Drive115Source, names ...string) {
		t.Helper()
		var books []store.Drive115Book
		for _, name := range names {
			books = append(books, store.Drive115Book{Drive115Object: store.Drive115Object{
				ID: name, Name: name + ".cbz", Size: 1024, PickCode: "offline",
			}})
		}
		if _, err := store.ApplyDrive115Snapshot(context.Background(), src, books); err != nil {
			t.Fatal(err)
		}
	}
	apply(other, "Other")
	apply(selected, "Chosen", "Removed", "Manual", "Locked")
	apply(selected, "Chosen", "Manual", "Locked")
	createWorkTestLibrary(t, "local", "Local", "private")
	createWorkTestComics(t, "local", []workTestComic{{ID: "local-one", Title: "Local", Path: "Local.cbz"}})
	works, err := cloudLibraryScrapeTargets(id)
	if err != nil || len(works) != 3 {
		t.Fatalf("available works: %+v, err=%v", works, err)
	}
	for _, target := range works {
		if target.Work.LibraryID != id || target.EntityType != "work" || target.Work.MetadataHostID != target.EntityID {
			t.Fatalf("wrong target: %+v", target)
		}
		var update store.LogicalWorkMetadataUpdate
		switch target.Title {
		case "Manual":
			source := "manual"
			update.MetadataSource = &source
		case "Locked":
			locked := true
			update.MetadataLocked = &locked
		case "Chosen":
			continue
		default:
			t.Fatalf("unexpected title: %q", target.Title)
		}
		if err := store.UpdateLogicalWorkMetadata(target.EntityID, update); err != nil {
			t.Fatal(err)
		}
	}
	works, err = cloudLibraryScrapeTargets(id)
	if err != nil || len(works) != 1 || metadataTargetSearchQuery(works[0]) != "Chosen" {
		t.Fatalf("expected only Chosen: %+v, err=%v", works, err)
	}
	work := *works[0].Work
	if err := service.ApplyWorkMetadataContext(context.Background(), work, true, service.ComicMetadata{Author: "Offline", Source: "test"}); err != nil {
		t.Fatal(err)
	}
	row, err := store.GetLogicalWork(work.ID)
	if err != nil || row == nil || row.LibraryID != id || row.Author != "Offline" {
		t.Fatalf("logical metadata: %+v, err=%v", row, err)
	}
	unlock, ok := service.BeginLibraryScrape(id)
	if !ok {
		t.Fatal("could not claim library")
	}
	post(id, admin, http.StatusConflict)
	unlock()
	apply(selected)
	if remaining, err := cloudLibraryScrapeTargets(id); err != nil || len(remaining) != 0 {
		t.Fatalf("removed works still eligible: %+v, err=%v", remaining, err)
	}
	if body := post(id+"?libraryIds="+other.LibraryID, admin, http.StatusOK); !strings.Contains(body, `"total":0`) || !strings.Contains(body, `"type":"complete"`) {
		t.Fatalf("empty library widened scope: %s", body)
	}
}
