package handler

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func (f shelfFixture) android(method, path string, body any, status int, dest any) *httptest.ResponseRecorder {
	f.t.Helper()
	r := performAuthedRequest(f.r, method, "/upstream/api/"+path, body, f.cookie)
	if r.Code != status || (dest != nil && json.Unmarshal(r.Body.Bytes(), dest) != nil) {
		f.t.Fatalf("%s %s: got %d want %d: %.450s", method, path, r.Code, status, r.Body.String())
	}
	return r
}

func newUpstreamArchive(t *testing.T) (shelfFixture, service.Work) {
	t.Helper()
	f := newShelfFixture(t)
	file := filepath.Join(f.root, "山海.cbz")
	if err := os.WriteFile(file, createChapterImageCBZ(t), 0600); err != nil {
		t.Fatal(err)
	}
	id := store.PathToID("books", "山海.cbz")
	t.Cleanup(func() { service.InvalidateContentFileCaches(id, file) })
	createOPDSHandlerComic(t, id, "山海.cbz", "comic", "books")
	f.exec(`UPDATE Comic SET pageCount=4,title='山海' WHERE id=?`, id)
	if err := service.PersistDetectedWorksForLibraries([]string{"books"}); err != nil {
		t.Fatal(err)
	}
	w := fetchSingleWorkForTest(t, f.r, f.cookie, "?libraryIds=books&pageSize=1")
	if len(w.Units) != 2 || w.Units[1].StartPage != 2 {
		t.Fatal("expected two archive chapters")
	}
	return f, w
}

type androidList struct {
	Comics                            []upstreamComic
	Total, TotalPages, Page, PageSize int
	HasMore                           bool
}

type androidSeriesItem struct {
	SortIndex    int
	DisplayLabel string
	Comic        upstreamComic
	Editions     []struct{ ComicID, Format string }
}

type androidSeries struct {
	Series struct {
		ID, LibraryID, RootRelativePath, CoverURL   string
		ItemCount, CompletedItemCount, SectionCount int
	}
	Unsectioned []androidSeriesItem
	Sections    []struct {
		Title, RelativePath string
		Items               []androidSeriesItem
	}
}

func TestUpstreamAndroidShelfAndArchive(t *testing.T) {
	f, work := newUpstreamArchive(t)
	anon := f
	anon.cookie = ""
	anon.android("HEAD", "health", nil, 200, nil)
	anon.android("GET", "health", nil, 200, nil)
	anon.android("GET", "comics?seriesView=true", nil, 401, nil)
	anon.android("GET", "series/"+work.ID, nil, 401, nil)
	login := anon.android("POST", "auth/login", gin.H{"username": "admin", "password": "password123"}, 200, nil)
	if len(login.Result().Cookies()) == 0 {
		t.Fatal("missing login cookie")
	}
	var me struct{ User struct{ Username string } }
	f.android("GET", "auth/me", nil, 200, &me)
	if me.User.Username != "admin" {
		t.Fatalf("unexpected reader: %+v", me)
	}
	var list androidList
	f.android("GET", "comics?seriesView=true&page=1&pageSize=20&libraryIds=books", nil, 200, &list)
	if list.Total != 1 || len(list.Comics) != 1 || list.Comics[0].ID != "series-"+work.ID || list.Comics[0].Filename != "__series__.cbz" || list.Comics[0].ComicCount != 2 {
		t.Fatalf("shelf mismatch: %+v", list)
	}
	var native struct{ Comics []service.Work }
	f.request("GET", "comics?seriesView=true&page=1&pageSize=20&libraryIds=books", nil, 200, &native)
	if len(native.Comics) != 1 || native.Comics[0].ID != work.ID || len(native.Comics[0].Units) != 2 {
		t.Fatal("the native protocol changed")
	}
	var detail androidSeries
	f.android("GET", "series/"+work.ID, nil, 200, &detail)
	if detail.Series.ItemCount != 2 || detail.Series.ID != work.ID || len(detail.Unsectioned) != 2 || detail.Series.CoverURL != list.Comics[0].CoverURL {
		t.Fatalf("invalid series: %+v", detail)
	}
	if detail.Unsectioned[0].Comic.ID == detail.Unsectioned[1].Comic.ID {
		t.Fatal("two chapters collapsed into one physical ID")
	}
	for i, item := range detail.Unsectioned {
		id := item.Comic.ID
		base := "comics/" + id
		var book upstreamComic
		f.android("GET", base, nil, 200, &book)
		if book.ID != id || item.SortIndex != i || book.PageCount != 2 || !strings.HasPrefix(book.RelativePath, detail.Series.RootRelativePath+"/") || !book.CanDownload {
			t.Fatalf("chapter %d: %+v", i, book)
		}
		var pages struct {
			ComicID    string
			TotalPages int
			Pages      []struct{ URL string }
		}
		f.android("GET", base+"/pages", nil, 200, &pages)
		if pages.ComicID != id || pages.TotalPages != 2 || len(pages.Pages) != 2 || pages.Pages[0].URL != "/api/"+base+"/page/0" {
			t.Fatalf("wrong page list: %+v", pages)
		}
		first := f.android("GET", base+"/page/0", nil, 200, nil)
		physical := f.request("GET", "comics/"+work.Units[i].ComicID+"/page/"+[]string{"0", "2"}[i], nil, 200, nil)
		thumb := f.android("GET", base+"/thumbnail", nil, 200, nil)
		if first.Body.Len() == 0 || !bytes.Equal(first.Body.Bytes(), physical.Body.Bytes()) || !bytes.Equal(thumb.Body.Bytes(), physical.Body.Bytes()) {
			t.Fatalf("wrong pixels for chapter %d", i)
		}
		f.android("GET", base+"/page/2", nil, 404, nil)
		f.android("GET", base+"/page/-1", nil, 404, nil)
		r := f.android("GET", base+"/download", nil, 200, nil)
		z, err := zip.NewReader(bytes.NewReader(r.Body.Bytes()), int64(r.Body.Len()))
		if err != nil || len(z.File) != 2 {
			t.Fatalf("chapter download returned the wrong archive: %v", err)
		}
	}
}

func TestUpstreamAndroidBidirectionalProgress(t *testing.T) {
	f, work := newUpstreamArchive(t)
	id := upstreamUnitID(work, work.Units[1])
	first := upstreamUnitID(work, work.Units[0])
	f.android("PUT", "comics/"+id+"/progress", gin.H{"page": 2}, 400, nil)
	if len(readProgressRows(t)) != 0 {
		t.Fatal("out-of-range position changed reading state")
	}
	body := gin.H{"clientSessionId": "android-chapter", "page": 0, "totalPages": 2, "activeSeconds": 7, "sequence": 1}
	var result struct {
		Page, TotalPages int
		PositionAccepted bool
	}
	f.android("POST", "reading/"+id+"/activity", body, 200, &result)
	if result.Page != 0 || result.TotalPages != 2 || !result.PositionAccepted {
		t.Fatalf("response must be chapter relative: %+v", result)
	}
	body["page"] = 1
	f.android("POST", "reading/"+id+"/activity", body, 200, &result)
	if result.PositionAccepted {
		t.Fatal("duplicate sequence overwrote position")
	}
	var got service.Work
	f.request("GET", "works/"+work.ID, nil, 200, &got)
	if got.ContinueUnitID != work.Units[1].ID || got.ContinuePage != 2 || got.TotalReadTime != 7 || got.ReadingStatus != "reading" {
		t.Fatalf("native continuation: %+v", got)
	}
	f.read(work.ID, work.Units[1], 3)
	var book upstreamComic
	f.android("GET", "comics/"+id, nil, 200, &book)
	if book.LastReadPage != 1 || book.ReadingStatus != "finished" {
		t.Fatalf("Android continuation: %+v", book)
	}
	f.android("PUT", "comics/"+first+"/progress", gin.H{"page": 1}, 200, nil)
	f.request("GET", "works/"+work.ID, nil, 200, &got)
	if got.ContinuePage != 1 || got.ContinueUnitID != work.Units[0].ID || got.ReadingStatus == "finished" {
		t.Fatalf("first chapter finished entire file: %+v", got)
	}
	var count int
	if err := store.DB().QueryRow(`SELECT count(*) FROM ReadingSession`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("unexpected session count: %d %v", count, err)
	}
	body["clientSessionId"], body["replayAtMs"] = "late-offline", 1
	f.android("POST", "reading/"+id+"/activity", body, 200, &result)
	if result.PositionAccepted {
		t.Fatal("late replay replaced newer position")
	}
	f.android("PUT", "comics/"+work.Units[1].ComicID+"/progress", gin.H{"page": 2}, 200, nil)
	f.request("GET", "works/"+work.ID, nil, 200, &got)
	if got.ContinuePage != 2 || got.ContinueUnitID != work.Units[1].ID {
		t.Fatal("file progress did not select its archive chapter")
	}
}

func TestUpstreamAndroidSectionsAndDirectories(t *testing.T) {
	f := newShelfFixture(t)
	f.books("丛书/作者/海风/第一季/第1话.cbz", "丛书/作者/海风/第一季/第2话.cbz", "丛书/作者/海风/第二季/第3话.cbz", "丛书外/作者/独册.pdf")
	request := gin.H{"depth": 3, "editionScope": "directory"}
	f.preview(request)
	f.request("POST", layoutURL+"/apply", request, 200, nil)
	var directory struct {
		SeriesDepth, MaxDirectoryDepth int
		Directories                    []workDirectoryNode
	}
	f.android("GET", "libraries/books/directories?parent="+url.QueryEscape("丛书"), nil, 200, &directory)
	if directory.SeriesDepth != 3 || directory.MaxDirectoryDepth != 2 || len(directory.Directories) != 1 || directory.Directories[0].Depth != 2 || directory.Directories[0].Path != "丛书/作者" {
		t.Fatalf("directory projection: %+v", directory)
	}
	query := "comics?libraryIds=books&directoryPath=" + url.QueryEscape("丛书")
	var list androidList
	f.android("GET", query+"&pageSize=2&sortBy=pageCount", nil, 200, &list)
	if list.Total != 3 || len(list.Comics) != 2 || !list.HasMore {
		t.Fatalf("file descendants: %+v", list)
	}
	for _, size := range []string{"", "&pageSize=1"} {
		f.android("GET", query+"&seriesView=true"+size, nil, 200, &list)
		if list.Total != 1 || len(list.Comics) != 1 || list.Comics[0].ComicCount != 3 {
			t.Fatalf("series descendants: %+v", list)
		}
	}
	var direct struct{ Total int }
	f.request("GET", "works?libraryIds=books&pageSize=1&dir="+url.QueryEscape("丛书"), nil, 200, &direct)
	if direct.Total != 0 {
		t.Fatal("native directory started including grandchildren")
	}
	seriesPath := "series/" + strings.TrimPrefix(list.Comics[0].ID, "series-")
	f.android("PUT", "comics/book0/favorite", nil, 200, nil)
	f.android("PUT", "comics/book0/rating", gin.H{"rating": 3}, 200, nil)
	var detail androidSeries
	f.android("GET", seriesPath, nil, 200, &detail)
	if detail.Series.SectionCount != 2 || len(detail.Sections) != 2 || len(detail.Unsectioned) != 0 {
		t.Fatalf("series grouping: %+v", detail)
	}
	for _, section := range detail.Sections {
		if !strings.HasPrefix(section.RelativePath, "丛书/作者/海风/") || len(section.Items) == 0 {
			t.Fatalf("section: %+v", section)
		}
		for _, item := range section.Items {
			book := item.Comic
			if book.IsFavorite != (book.ID == "book0") || (book.Rating != nil) != book.IsFavorite || (book.Rating != nil && *book.Rating != 3) {
				t.Fatalf("per-volume state: %+v", book)
			}
		}
	}
}

func TestUpstreamAndroidBasePath(t *testing.T) {
	f, work := newUpstreamArchive(t)
	const base = "/library/reader"
	t.Setenv("BASE_PATH", base+"/")
	r := gin.New()
	SetupRoutes(r)
	NewSPAHandlerFromDir(t.TempDir()).RegisterRoutes(r)
	get := func(path string, status int, out any) *httptest.ResponseRecorder {
		t.Helper()
		response := performAuthedRequest(r, "GET", base+"/upstream"+path, nil, f.cookie)
		if response.Code != status || out != nil && json.Unmarshal(response.Body.Bytes(), out) != nil {
			t.Fatalf("%s returned %d: %.180s", path, response.Code, response.Body.String())
		}
		return response
	}
	get("/api/health", 200, nil)
	var detail androidSeries
	get("/api/series/"+work.ID, 200, &detail)
	if len(detail.Unsectioned) != 2 {
		t.Fatalf("unexpected nested series: %+v", detail)
	}
	chapter := detail.Unsectioned[1].Comic
	get(chapter.CoverURL, 200, nil)
	var pages struct{ Pages []struct{ URL string } }
	get("/api/comics/"+chapter.ID+"/pages", 200, &pages)
	if len(pages.Pages) != 2 || get(pages.Pages[0].URL, 200, nil).Body.Len() == 0 {
		t.Fatal("chapter image unreachable under nested base path")
	}
	if !strings.HasPrefix(get("/api/no-such-endpoint", 404, nil).Header().Get("Content-Type"), "application/json") {
		t.Fatal("missing endpoint fell through to SPA")
	}
}

func TestUpstreamAndroidPermissionsAndEditions(t *testing.T) {
	f, work := newUpstreamArchive(t)
	id := upstreamUnitID(work, work.Units[1])
	viewer := f
	viewer.cookie = createWorkTestUserSession(t, "upstream-viewer", "upstream-reader-session")
	viewer.android("GET", "series/"+work.ID, nil, 404, nil)
	viewer.android("GET", "comics/"+id+"/page/0", nil, 404, nil)
	viewer.android("PUT", "comics/"+id+"/progress", gin.H{"page": 1}, 404, nil)
	var list androidList
	viewer.android("GET", "comics?seriesView=true&libraryIds=books", nil, 200, &list)
	if list.Total != 0 || len(list.Comics) != 0 {
		t.Fatal("inaccessible library visible")
	}
	if err := store.SetUserLibraryAccess("upstream-viewer", []store.LibraryAccessReq{{LibraryID: "books", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	viewer.android("GET", "comics/"+id+"/page/0", nil, 200, nil)
	viewer.android("GET", "comics/"+id+"/download", nil, 403, nil)
	viewer.android("PUT", "comics/"+id+"/favorite", nil, 200, nil)
	viewer.android("PUT", "comics/"+id+"/rating", gin.H{"rating": 4}, 200, nil)
	var other upstreamComic
	f.android("GET", "comics/"+id, nil, 200, &other)
	if other.IsFavorite || other.Rating != nil {
		t.Fatal("personal state crossed accounts")
	}
	viewer.android("GET", "comics?seriesView=true&favorites=true", nil, 200, &list)
	if list.Total != 1 || !list.Comics[0].IsFavorite || list.Comics[0].Rating == nil || *list.Comics[0].Rating != 4 {
		t.Fatal("missing personal state")
	}
	f.books("星河/第1话.zip", "星河/第1话.cbz", "星河/第2话.cbz", "独册.pdf")
	f.android("GET", "comics?seriesView=true&directoryPath="+url.QueryEscape("星河")+"&pageSize=1", nil, 200, &list)
	if list.Total != 1 || list.Comics[0].Title != "星河" {
		t.Fatalf("directory filter: %+v", list)
	}
	var series androidSeries
	f.android("GET", "series/"+strings.TrimPrefix(list.Comics[0].ID, "series-"), nil, 200, &series)
	if len(series.Unsectioned) != 2 || len(series.Unsectioned[0].Editions) != 2 {
		t.Fatalf("lost editions: %+v", series)
	}
	f.android("PUT", "comics/book0/progress", gin.H{"page": 5}, 200, nil)
	var native service.Work
	f.request("GET", "works/"+series.Series.ID, nil, 200, &native)
	if native.ContinueComicID != "book0" || native.ContinuePage != 5 || native.Units[0].ComicID != "book0" {
		t.Fatalf("alternate edition cursor: %+v", native)
	}
	f.android("GET", "comics?seriesView=true&search=独册", nil, 200, &list)
	if list.Total != 1 || list.Comics[0].ID != "book3" || list.Comics[0].Format != "PDF" {
		t.Fatalf("single file identity: %+v", list)
	}
	f.android("GET", "comics?libraryIds=books&pageSize=1&page=2", nil, 200, &list)
	if list.Total != 5 || list.Page != 2 || !list.HasMore || len(list.Comics) != 1 {
		t.Fatalf("physical file pagination: %+v", list)
	}
}
