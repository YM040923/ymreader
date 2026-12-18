package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestIndexedShelfMatchesFullCatalogAndTracksChanges(t *testing.T) {
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	resetWorkCatalogCache()
	t.Cleanup(resetWorkCatalogCache)
	cookie := registerAndLogin(t, r)
	createWorkTestLibrary(t, "idx-a", "A", "private")
	createWorkTestLibrary(t, "idx-b", "B", "private")
	createWorkTestComics(t, "idx-a", []workTestComic{
		{ID: "two-a", Title: "第001话", Path: "作品二/第001话.cbz"},
		{ID: "two-b", Title: "第002话", Path: "作品二/第一季/第002话.cbz"},
		{ID: "ten", Title: "作品十", Path: "作品十.pdf"},
		{ID: "one", Title: "作品一", Path: "作品一.pdf"},
	})
	createWorkTestComics(t, "idx-b", []workTestComic{
		{ID: "other", Title: "作品二", Path: "作品二.pdf"},
	})
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := store.DB().Exec(sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE "Comic" SET pageCount = 12, addedAt = '2025-02-02 00:00:00'`)
	exec(`UPDATE "Comic" SET addedAt = '2025-01-01 00:00:00' WHERE id = 'two-b'`)
	if err := service.PersistDetectedWorksForLibraries(nil); err != nil {
		t.Fatal(err)
	}
	get := func(path string, dst any) {
		t.Helper()
		w := performAuthedRequest(r, http.MethodGet, path, nil, cookie)
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), dst) != nil {
			t.Fatalf("%s status=%d body=%s", path, w.Code, w.Body.String())
		}
	}
	var page struct {
		Total int            `json:"total"`
		Works []service.Work `json:"works"`
	}
	get("/api/works?page=2&pageSize=1&libraryIds=idx-a", &page)
	if page.Total != 3 || len(page.Works) != 1 || page.Works[0].Title != "作品二" || len(page.Works[0].Units) != 2 {
		t.Fatalf("incomplete grouped page: %+v", page)
	}
	globalWorkCatalogCache.mu.Lock()
	loads := len(globalWorkCatalogCache.entries)
	globalWorkCatalogCache.mu.Unlock()
	if loads != 0 {
		t.Fatal("indexed page loaded the full catalog")
	}
	work := page.Works[0]
	var titles []store.WorkUnitTitle
	for _, unit := range work.Units {
		titles = append(titles, store.WorkUnitTitle{WorkID: work.ID, UnitID: unit.ID, Title: "初见"})
	}
	if err := store.SaveWorkUnitTitles(titles); err != nil {
		t.Fatal(err)
	}
	updated := fetchSingleWorkForTest(t, r, cookie, "?page=2&pageSize=1&libraryIds=idx-a")
	for _, unit := range updated.Units {
		if strings.Contains(unit.DisplayLabel, "初见") != (unit.ComicID == "two-a") {
			t.Fatalf("unexpected chapter title: %+v", unit)
		}
	}
	if err := store.ReplaceLogicalWorkTags(work.ID, []string{"科幻"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetWorkFavorite(storeTestAdminUserID(t), []string{"two-b"}, true); err != nil {
		t.Fatal(err)
	}
	for _, order := range []string{"title&sortOrder=asc", "title&sortOrder=desc", "addedAt&sortOrder=desc", "addedAt&sortOrder=asc"} {
		query := "?sortBy=" + order
		all := fetchWorksForTest(t, r, cookie, query)
		if len(all) != 4 {
			t.Fatalf("full catalog: %+v", all)
		}
		for i := range all {
			got := fetchSingleWorkForTest(t, r, cookie, query+fmt.Sprintf("&pageSize=1&page=%d", i+1))
			if !reflect.DeepEqual(all[i], got) {
				t.Fatalf("%s page %d got=%+v want=%+v", query, i+1, got, all[i])
			}
		}
	}
	for _, query := range []string{"?tags=科幻", "?favorites=true", "?search=初见", "?dir=作品二"} {
		got := fetchSingleWorkForTest(t, r, cookie, query+"&pageSize=1")
		if got.ID != work.ID || len(got.Units) != 2 {
			t.Fatalf("filter %s split or lost work: %+v", query, got)
		}
	}
	get("/api/works?pageSize=2&page=9223372036854775807", &page)
	if page.Total != 4 || page.Works == nil || len(page.Works) != 0 {
		t.Fatalf("out of range page: %+v", page)
	}
	var stats store.FileStats
	get("/api/stats/files", &stats)
	if stats.TotalFiles != 4 || stats.TotalSize != 500 {
		t.Fatalf("initial file stats %+v", stats)
	}
	exec(`UPDATE "Comic" SET fileSize = 501 WHERE id = 'two-a'`)
	get("/api/stats/files", &stats)
	if stats.TotalSize != 901 {
		t.Fatalf("stale file stats %+v", stats)
	}
	exec(`UPDATE "LogicalWork" SET title = '作品零' WHERE id = ?`, work.ID)
	first := fetchSingleWorkForTest(t, r, cookie, "?pageSize=1")
	if first.ID != work.ID || first.Title != "作品零" || first.FileSize != 601 {
		t.Fatalf("same-length rename or file size stale: %+v", first)
	}
	if renamed := fetchSingleWorkForTest(t, r, cookie, "?pageSize=1&libraryId=idx-a"); renamed.ID != work.ID || renamed.Title != "作品零" {
		t.Fatalf("indexed title ordering ignored edit: %+v", renamed)
	}
	user := createWorkTestUserSession(t, "idx-reader", "idx-reader-session")
	if err := store.SetUserLibraryAccess("idx-reader", []store.LibraryAccessReq{{LibraryID: "idx-a", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	readerFirst := fetchSingleWorkForTest(t, r, user, "?pageSize=1")
	if readerFirst.ID != first.ID || readerFirst.IsFavorite || !first.IsFavorite {
		t.Fatal("cached user state crossed reader boundaries")
	}
	if err := store.SetUserLibraryAccess("idx-reader", []store.LibraryAccessReq{{LibraryID: "idx-b", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	if got := fetchSingleWorkForTest(t, r, user, "?pageSize=1"); got.LibraryID != "idx-b" {
		t.Fatalf("stale library permissions: %+v", got)
	}
	if w := performAuthedRequest(r, http.MethodGet, "/api/works/"+work.ID, nil, user); w.Code != http.StatusNotFound {
		t.Fatalf("unexpected detail status: %d", w.Code)
	}
}

func TestIndexedShelfCursorScopeAndInvalidation(t *testing.T) {
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	resetWorkCatalogCache()
	t.Cleanup(resetWorkCatalogCache)
	admin := registerAndLogin(t, r)
	reader := createWorkTestUserSession(t, "cursor-reader", "cursor-session")
	for _, id := range []string{"a", "b"} {
		createWorkTestLibrary(t, id, id, "private")
		var comics []workTestComic
		for i := 0; i < 7; i++ {
			name := fmt.Sprintf("%s%d", id, i)
			comics = append(comics, workTestComic{ID: name, Path: name + ".pdf", Title: "同名"})
		}
		createWorkTestComics(t, id, comics)
	}
	if _, err := store.DB().Exec(`UPDATE Comic SET addedAt = '2026-01-01 00:00:00'`); err != nil {
		t.Fatal(err)
	}
	if err := service.PersistDetectedWorksForLibraries(nil); err != nil {
		t.Fatal(err)
	}
	allow := func(id string) {
		t.Helper()
		if err := store.SetUserLibraryAccess("cursor-reader", []store.LibraryAccessReq{{LibraryID: id, CanView: true}}); err != nil {
			t.Fatal(err)
		}
	}
	allow("a")
	type response struct {
		Works          []service.Work
		Page           int
		Total          int
		TotalPages     int
		NextCursor     string
		CursorAccepted bool
	}
	get := func(cookie, query string) response {
		t.Helper()
		w := performAuthedRequest(r, http.MethodGet, "/api/works?"+query, nil, cookie)
		var got response
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body.String())
		}
		return got
	}
	for _, order := range []string{"title", "addedAt&sortOrder=asc", "addedAt&sortOrder=desc"} {
		query := "libraryId=a&sortBy=" + order
		all := get(admin, query).Works
		if len(all) != 7 {
			t.Fatalf("unexpected grouped count %d", len(all))
		}
		cursor := ""
		for i := 1; i <= 4; i++ {
			url := query + "&pageSize=2&cursor=" + cursor
			if i != 2 { // Also support a continuation without an explicit page.
				url += fmt.Sprintf("&page=%d", i)
			}
			p := get(admin, url)
			if p.Page != i || p.Total != 7 || p.TotalPages != 4 || p.CursorAccepted != (i > 1) ||
				(p.NextCursor != "") != (i < 4) || !reflect.DeepEqual(p.Works, all[(i-1)*2:min(i*2, 7)]) {
				t.Fatalf("%s unexpected page %+v", url, p)
			}
			cursor = p.NextCursor
		}
	}
	first := get(admin, "libraryId=a&pageSize=2")
	checkFallback := func(cookie, query, cursor string) {
		t.Helper()
		got := get(cookie, query+"&cursor="+cursor)
		want := get(cookie, query)
		if got.CursorAccepted || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s reused stale cursor: got=%+v want=%+v", query, got, want)
		}
	}
	for _, query := range []string{
		"libraryId=a&pageSize=2&page=3", "libraryId=a&pageSize=1&page=3",
		"libraryId=b&pageSize=2&page=2", "libraryId=a&pageSize=2&page=2&sortBy=addedAt",
		"libraryId=a&pageSize=2&page=2&untagged=true", "libraryId=a&pageSize=2&page=2&search=同名",
	} {
		checkFallback(admin, query, first.NextCursor)
	}
	const second = "libraryId=a&pageSize=2&page=2"
	checkFallback(admin, second, "invalid")
	checkFallback(reader, second, first.NextCursor)
	own := get(reader, "pageSize=2")
	allow("b")
	checkFallback(reader, "page=2&pageSize=2", own.NextCursor)
	if got := get(reader, second+"&cursor="+own.NextCursor); got.Total != 0 || got.CursorAccepted {
		t.Fatalf("old permissions leaked: %+v", got)
	}
	if err := store.SetWorkFavorite(storeTestAdminUserID(t), []string{"a1"}, true); err != nil {
		t.Fatal(err)
	}
	checkFallback(admin, second, first.NextCursor)
	fresh := get(admin, "libraryId=a&pageSize=2")
	if _, err := store.DB().Exec(`UPDATE LogicalWork SET title = '000' WHERE id = ?`, fresh.Works[1].ID); err != nil {
		t.Fatal(err)
	}
	checkFallback(admin, second, fresh.NextCursor)
	if p := get(admin, "libraryId=a&pageSize=2"); p.NextCursor != "" || p.Works[0].Title != "000" {
		t.Fatalf("rename did not switch to natural sort: %+v", p)
	}
}

func TestIndexedShelfFiltersUseWholeWorks(t *testing.T) {
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	cookie := registerAndLogin(t, r)
	createWorkTestLibrary(t, "filters", "Filters", "private")
	createWorkTestComics(t, "filters", []workTestComic{
		{ID: "part1", Path: "Series/1.cbz", Title: "1"}, {ID: "part2", Path: "Series/2.cbz", Title: "2"},
		{ID: "loose", Path: "Loose.pdf", Title: "Loose"}, {ID: "other", Path: "Other.pdf", Title: "Other"},
		{ID: "blank", Path: "Blank.pdf", Title: "Blank"},
	})
	if err := service.PersistDetectedWorksForLibraries(nil); err != nil {
		t.Fatal(err)
	}
	loose := fetchSingleWorkForTest(t, r, cookie, "?search=Loose")
	for _, name := range []string{"Physical", "Överride"} {
		if _, err := store.CreateCategory(name, strings.ToLower(name), ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"part2", "loose", "other"} {
		if err := store.AddTagsToComic(id, []string{"ÄBC"}); err != nil {
			t.Fatal(err)
		}
		if err := store.AddCategoriesToComic(id, []string{"physical"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ReplaceLogicalWorkTags(loose.ID, []string{"New"}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceLogicalWorkCategories(loose.ID, []string{"överride"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetWorkFavorite(storeTestAdminUserID(t), []string{"part1", "other"}, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(resetWorkCatalogCache)
	for _, query := range []string{
		"favorites=true", "tags=äbc", "tags=new,äbc", "category=PHYSICAL", "category=ÖVERRIDE",
		"untagged=true", "uncategorized=true", "category=uncategorized", "untagged=true&tags=new",
		"favorites=true&tags=äbc&category=physical&sortBy=addedAt&sortOrder=desc",
	} {
		want := fetchWorksForTest(t, r, cookie, "?"+query)
		resetWorkCatalogCache()
		cursor := ""
		for i := 0; i < max(1, len(want)); i++ {
			url := fmt.Sprintf("/api/works?%s&pageSize=1&page=%d&cursor=%s", query, i+1, cursor)
			w := performAuthedRequest(r, http.MethodGet, url, nil, cookie)
			var got struct {
				Works          []service.Work
				Total          int
				NextCursor     string
				CursorAccepted bool
			}
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Total != len(want) ||
				got.CursorAccepted != (i > 0) || len(got.Works) != min(1, len(want)) || len(want) > 0 && !reflect.DeepEqual(got.Works[0], want[i]) {
				t.Fatalf("%s got %d %s want %+v", url, w.Code, w.Body.String(), want)
			}
			cursor = got.NextCursor
		}
		globalWorkCatalogCache.mu.Lock()
		loads := len(globalWorkCatalogCache.entries)
		globalWorkCatalogCache.mu.Unlock()
		if loads != 0 {
			t.Fatalf("%s built the full catalog", query)
		}
	}
}

func (f shelfFixture) compareShelfPages(query string, count int) {
	f.t.Helper()
	want := fetchWorksForTest(f.t, f.r, f.cookie, "?"+query)
	if count >= 0 && len(want) != count {
		f.t.Fatalf("%s fixture: got %d works, want %d", query, len(want), count)
	}
	resetWorkCatalogCache()
	cursor := ""
	for i := 0; i <= len(want); i++ {
		var page struct {
			Works          []service.Work
			Total          int
			NextCursor     string
			CursorAccepted bool
		}
		f.request("GET", fmt.Sprintf("works?%s&pageSize=1&page=%d&cursor=%s", query, i+1, cursor), nil, 200, &page)
		if page.Total != len(want) || page.CursorAccepted != (cursor != "") || len(page.Works) != min(1, len(want)-i) ||
			i < len(want) && !reflect.DeepEqual(page.Works[0], want[i]) {
			f.t.Fatalf("%s page %d: got %+v, want %+v", query, i+1, page, want[i:min(i+1, len(want))])
		}
		cursor = page.NextCursor
	}
	globalWorkCatalogCache.mu.Lock()
	loads := len(globalWorkCatalogCache.entries)
	globalWorkCatalogCache.mu.Unlock()
	if loads != 0 {
		f.t.Fatalf("%s built the full catalog", query)
	}
}

func TestIndexedShelfComplexFiltersAndOrdering(t *testing.T) {
	f := newShelfFixture(t)
	packed := filepath.Join(f.root, "合订本.cbz")
	if err := os.WriteFile(packed, createChapterImageCBZ(t), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.InvalidateContentFileCaches("book3", packed) })
	works := f.books("山海/第1话.cbz", "山海/第1话.zip", "山海/第2话.cbz", "合订本.cbz", "青空.pdf", "夜色.pdf", "云.pdf")
	var series, archive service.Work
	for _, w := range works {
		switch w.RootPath {
		case "山海":
			series = w
		case "合订本":
			archive = w
		}
	}
	if len(works) != 5 || len(series.Units) != 2 || len(series.Units[0].Editions) != 2 || len(archive.Units) != 2 {
		t.Fatalf("want 5 works including folded editions and 2 archive chapters; got %d works, %d/%d units", len(works), len(series.Units), len(archive.Units))
	}
	uid := storeTestAdminUserID(t)
	f.exec(`UPDATE Comic SET pageCount=4,fileSize=100 WHERE id='book3'`)
	f.exec(`UPDATE Comic SET description='远方',author='ÖLAND',genre='冒险',sortOrder=10,updatedAt='2030-01-01 02:03:04' WHERE id='book0'`)
	f.exec(`UPDATE Comic SET author='旧作者' WHERE id='book4'`)
	f.exec(`UPDATE LogicalWork SET author='新作者',title='星空' WHERE id=(SELECT workId FROM WorkShelf WHERE comicIds LIKE '%book4%')`)
	f.exec(`INSERT INTO WorkPreference(workId,sortOrder) VALUES(?, -5)`, archive.ID)
	f.exec(`INSERT INTO UserComicState(userId,comicId,lastReadPage,lastReadAt,rating,isFavorite) VALUES
		(?, 'book1',11,'2026-02-02 01:01:01',4,1),(?, 'book2',11,'2026-02-01 00:00:00',2,0),
		(?, 'book4',2,'2026-03-01 01:00:00',3,0)`, uid, uid, uid)
	f.exec(`INSERT INTO UserWorkProgress(userId,workId,unitId,comicId,relativePage,absolutePage,updatedAt)
		VALUES(?,?,?,'book3',1,3,'2026-02-15 01:00:00')`, uid, archive.ID, archive.Units[1].ID)
	if err := store.SaveWorkUnitTitles([]store.WorkUnitTitle{{UnitID: series.Units[0].Editions[1].ID, WorkID: series.ID, Title: "初遇"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceLogicalWorkTags(series.ID, []string{"收藏夹"}); err != nil {
		t.Fatal(err)
	}
	f.compareShelfPages("dir=山海&search="+url.QueryEscape("öland 初遇 远方")+"&readingStatus=FINISHED&favorites=true&tags=收藏夹&metaFilter=with", 1)
	f.compareShelfPages("dir=&readingStatus=unread&metaFilter=missing", 2)
	f.compareShelfPages("readingStatus=reading&sortBy=lastReadAt&sortOrder=desc", 2)
	f.compareShelfPages("search=旧作者", 0)
	f.compareShelfPages("search=星空+新作者", 1)
	f.compareShelfPages("search="+url.QueryEscape(archive.Units[1].DisplayLabel)+"&readingStatus=reading", 1)
	for _, order := range []string{"title", "addedAt", "updatedAt", "rating", "lastReadAt", "fileSize", "pageCount", "custom"} {
		for _, direction := range []string{"asc", "desc"} {
			f.compareShelfPages("libraryId=books&sortBy="+order+"&sortOrder="+direction, 5)
		}
	}
	f.exec(`UPDATE UserWorkProgress SET absolutePage=1 WHERE comicId='book3'`)
	f.compareShelfPages("readingStatus=reading", 1)
	f.exec(`INSERT INTO EditionChoice(comicId,groupId) VALUES ('book1','')`)
	f.compareShelfPages("readingStatus=finished", 0)
	f.compareShelfPages("readingStatus=reading&metaFilter=with", 2)
	f.cookie = createWorkTestUserSession(t, "other-reader", "other-reading-session")
	if err := store.SetUserLibraryAccess("other-reader", []store.LibraryAccessReq{{LibraryID: "books", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	f.compareShelfPages("readingStatus=unread&sortBy=rating", 5)
	f.compareShelfPages("readingStatus=reading", 0)
}

func TestIndexedShelfDirectoryPages(t *testing.T) {
	f := newShelfFixture(t)
	f.books("作者%_/系列10/第1话.cbz", "作者%_/系列2/第1话.zip", "作者%_/系列2/第2话.cbz",
		"作者%_/系列3/下册/第1话.cbz", "作者甲/系列1/第1话.cbz", "散本.pdf")
	f.exec(`UPDATE LogicalWork SET coverUrl='chosen' WHERE rootPath LIKE '%系列2'`)
	queries := []string{"", "&page=2", "&page=99", "&parent=作者%25_", "&parent=作者%25_&page=2",
		"&parent=作者%25_&page=3", "&parent=作者%25_/系列2", "&parent=作者%25_/已移除/下级&page=99",
		"&parent=不存在&page=2"}
	fetch := func(query string) workDirectoryListing {
		t.Helper()
		var listing workDirectoryListing
		f.request("GET", "libraries/books/directories?pageSize=1"+query, nil, 200, &listing)
		return listing
	}
	f.exec(`UPDATE WorkShelfState SET ready=0 WHERE libraryId='books'`)
	want := make([]workDirectoryListing, len(queries))
	for i, q := range queries {
		want[i] = fetch(q)
	}
	if want[0].Total != 2 || want[3].Total != 3 || want[3].Directories[0].Name != "系列2" ||
		want[7].Parent != "作者%_" || want[7].Page != 1 || want[6].Total != 0 {
		t.Fatalf("unexpected directory fixture: %+v", want)
	}
	f.exec(`UPDATE WorkShelfState SET ready=1 WHERE libraryId='books'`)
	resetWorkCatalogCache()
	for i, q := range queries {
		if got := fetch(q); !reflect.DeepEqual(got, want[i]) {
			t.Fatalf("%s: got %+v, want %+v", q, got, want[i])
		}
	}
	globalWorkCatalogCache.mu.Lock()
	defer globalWorkCatalogCache.mu.Unlock()
	if len(globalWorkCatalogCache.entries) != 0 {
		t.Fatal("directory listing loaded the full catalog")
	}
}

func TestIndexedShelfStaleScanCannotPublishOrHideNewChapters(t *testing.T) {
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	cookie := registerAndLogin(t, r)
	createWorkTestLibrary(t, "stale", "Stale", "private")
	createWorkTestComics(t, "stale", []workTestComic{{ID: "chapter-1", Path: "作品/第1话.cbz", Title: "第1话"}})
	dirty, err := store.DirtyWorkShelves(nil)
	if err != nil || dirty["stale"] == 0 {
		t.Fatalf("missing dirty marker: %v, %v", dirty, err)
	}
	createWorkTestComics(t, "stale", []workTestComic{{ID: "chapter-2", Path: "作品/第2话.cbz", Title: "第2话"}})
	if err := store.ReplaceWorkShelf("stale", dirty["stale"], nil); err != nil {
		t.Fatal(err)
	}
	q := store.WorkShelfQuery{LibraryIDs: []string{"stale"}, Limit: 1}
	if page, err := store.GetWorkShelfPage(q); err != nil || page != nil {
		t.Fatalf("outdated index became readable: %+v %v", page, err)
	}
	if got := fetchSingleWorkForTest(t, r, cookie, "?pageSize=1"); len(got.Units) != 2 {
		t.Fatalf("new unit hidden: %+v", got)
	}
	if err := service.PersistDetectedWorksForLibraries([]string{"stale"}); err != nil {
		t.Fatal(err)
	}
	if page, err := store.GetWorkShelfPage(q); err != nil || page == nil || len(page.ComicIDs) != 2 {
		t.Fatalf("rebuilt index: %+v %v", page, err)
	}
	if works, units, files, err := store.GetLibraryWorkCounts("stale"); err != nil || works != 1 || units != 2 || files != 2 {
		t.Fatalf("indexed counts: %d/%d/%d, %v", works, units, files, err)
	}
	if _, err := store.DB().Exec(`DELETE FROM "Comic" WHERE id = 'chapter-2'`); err != nil {
		t.Fatal(err)
	}
	if got := fetchSingleWorkForTest(t, r, cookie, "?pageSize=1"); len(got.Units) != 1 {
		t.Fatalf("removed unit still visible: %+v", got)
	}
}

func TestWorkCacheCoalescesLoadsAndEvictsOldEntries(t *testing.T) {
	cache := newWorkCatalogCache()
	var loads atomic.Int32
	start := make(chan struct{})
	finish := make(chan struct{})
	loader := func() (*workCatalog, error) {
		if loads.Add(1) == 1 {
			close(start)
		}
		<-finish
		return indexWorkCatalog([]service.Work{{ID: "old"}}), nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := cache.get("scope", "one", loader)
			if err != nil || got.ByID["old"] == nil {
				t.Errorf("shared load failed: %v", err)
			}
		}()
	}
	<-start
	close(finish)
	wg.Wait()
	if loads.Load() != 1 {
		t.Fatalf("duplicate work builds: %d", loads.Load())
	}
	for i := 0; i < cache.limit+3; i++ {
		if _, err := cache.get(fmt.Sprint(i), "two", loader); err != nil {
			t.Fatal(err)
		}
	}
	if len(cache.entries) != cache.limit || cache.entries["scope"] != nil {
		t.Fatal("catalog eviction failed")
	}
}
