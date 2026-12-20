package handler

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type shelfFixture struct {
	t *testing.T
	r *gin.Engine
	cookie, root string
}

func newShelfFixture(t *testing.T) shelfFixture {
	t.Helper()
	t.Setenv("DATA_DIR", t.TempDir())
	r, cookie, root := setupWorkDeleteTest(t)
	resetWorkCatalogCache()
	t.Cleanup(resetWorkCatalogCache)
	return shelfFixture{t, r, cookie, root}
}

func (f shelfFixture) request(method, path string, body any, status int, out any) *httptest.ResponseRecorder {
	f.t.Helper()
	w := performAuthedRequest(f.r, method, "/api/"+path, body, f.cookie)
	if w.Code != status {
		f.t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			f.t.Fatalf("%s: %v: %s", path, err, w.Body.String())
		}
	}
	return w
}

func (f shelfFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := store.DB().Exec(query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f shelfFixture) books(paths ...string) []service.Work {
	f.t.Helper()
	for i, path := range paths {
		createOPDSHandlerComic(f.t, fmt.Sprintf("book%d", i), path, "comic", "books")
	}
	f.exec(`UPDATE Comic SET pageCount=12, fileSize=512, title=filename WHERE libraryId='books'`)
	if err := service.PersistDetectedWorksForLibraries([]string{"books"}); err != nil {
		f.t.Fatal(err)
	}
	return fetchWorksForTest(f.t, f.r, f.cookie, "?libraryIds=books&pageSize=24")
}

func (f shelfFixture) read(workID string, u service.WorkUnit, page int) {
	f.t.Helper()
	f.request("POST", "reading/"+u.ComicID+"/activity", gin.H{
		"clientSessionId": fmt.Sprintf("reading-%s-%d", u.ID, page), "sequence": 1, "finalize": true,
		"workId": workID, "unitId": u.ID, "page": page, "relativePage": page-u.StartPage, "totalPages": u.PageCount,
	}, 200, nil)
}

const layoutURL = "admin/libraries/books/layout"

func (f shelfFixture) preview(request gin.H) service.LayoutPreview {
	f.t.Helper()
	var preview service.LayoutPreview
	f.request("POST", layoutURL+"/preview", request, 200, &preview)
	if preview.Token == "" { f.t.Fatal("missing confirmation token") }
	request["token"] = preview.Token
	return preview
}

func TestLibraryLayoutPreviewRestoreKeepsLivePositions(t *testing.T) {
	f := newShelfFixture(t)
	works := f.books("作者/山海/晨光.cbz", "作者/山海/暮色.cbz", "作者/散本.cbz")
	if len(works) != 3 { t.Fatalf("initial count %d", len(works)) }
	var origin service.Work
	for _, w := range works {
		if w.Units[0].ComicID == "book0" { origin = w }
	}
	u := origin.Units[0]
	f.exec(`UPDATE LogicalWork SET title='珍藏本',author='原作者',metadataLocked=1 WHERE id=?`, origin.ID)
	if err := store.ReplaceLogicalWorkTags(origin.ID, []string{"山水"}); err != nil { t.Fatal(err) }
	if err := store.ReplaceLogicalWorkCategories(origin.ID, []string{"travel"}); err != nil { t.Fatal(err) }
	f.read(origin.ID, u, 3)
	request := gin.H{"depth": 2, "editionScope": "directory"}
	p := f.preview(request)
	if p.BeforeCount != 3 || p.AfterCount != 2 || p.ChangedFiles != 2 || len(p.Conflicts) != 0 { t.Fatalf("preview %+v", p) }
	if list, err := store.LayoutSnapshots("books"); err != nil || len(list) != 0 { t.Fatalf("preview wrote snapshots: %v %v", list, err) }
	f.request("POST", layoutURL+"/apply", request, 200, nil)
	f.request("POST", layoutURL+"/apply", request, 409, nil)
	current := fetchWorksForTest(t, f.r, f.cookie, "?libraryIds=books&pageSize=20")
	if len(current) != 2 { t.Fatalf("after=%+v", current) }
	var merged service.Work
	for _, work := range current {
		if work.RootPath == "作者/山海" { merged = work }
	}
	if merged.ItemCount != 2 || merged.ContinueUnitID != u.ID || merged.ContinuePage != 3 || merged.Author != "原作者" || len(merged.Tags) != 1 || len(merged.Categories) != 1 {
		t.Fatalf("lost metadata, unit identity or cursor: %+v", merged)
	}
	if n, _, files, err := store.GetLibraryWorkCounts("books"); n != 2 || files != 3 || err != nil { t.Fatalf("counts %d %d %v", n, files, err) }
	if got := fetchWorksForTest(t, f.r, f.cookie, "?libraryIds=books&dir="+url.QueryEscape("作者")); len(got) != 2 { t.Fatalf("depth browse: %+v", got) }
	var listing struct { Snapshots []store.LayoutSnapshotInfo `json:"snapshots"` }
	f.request("GET", layoutURL, nil, 200, &listing)
	if len(listing.Snapshots) != 1 || listing.Snapshots[0].Depth != 0 { t.Fatalf("snapshots: %+v", listing) }
	id := listing.Snapshots[0].ID
	var index struct {
		Libraries []store.LibrarySnapshotSummary `json:"libraries"`
	}
	response := f.request("GET", "admin/libraries/layout-snapshots", nil, 200, &index)
	if len(index.Libraries) != 1 || index.Libraries[0].ID != "books" || len(index.Libraries[0].Snapshots) != 1 || index.Libraries[0].Snapshots[0].ID != id {
		t.Fatalf("snapshot index mismatch: %+v", index)
	}
	if response.Header().Get("Cache-Control") != "private, no-store" || strings.Contains(response.Body.String(), "珍藏本") || strings.Contains(response.Body.String(), "晨光.cbz") {
		t.Fatal("snapshot listing must not include archive payloads")
	}
	var archive store.LayoutArchive
	export := f.request("GET", layoutURL+"/snapshots/"+id, nil, 200, &archive)
	if strings.Contains(export.Body.String(), "clientSessionId") || len(archive.Paths) != 3 || archive.Works[origin.ID].Work.Title != "珍藏本" { t.Fatal("invalid snapshot data") }
	restore := gin.H{"snapshotId": id}
	if plan := f.preview(restore); len(plan.Conflicts) > 0 || len(plan.MetadataChanges) != 0 {
		t.Fatalf("regrouping alone is not a metadata overwrite: %+v", plan)
	}
	// This target isn't a current owner, but restore still writes its retained row.
	f.exec(`UPDATE LogicalWork SET author='改稿' WHERE id=?`, origin.ID)
	f.request("POST", layoutURL+"/apply", restore, 409, nil)
	plan := f.preview(restore)
	if len(plan.MetadataChanges) != 1 || plan.MetadataChanges[0].WorkID != origin.ID || strings.Join(plan.MetadataChanges[0].Fields, " ") != "author" {
		t.Fatalf("missing retained work overwrite: %+v", plan)
	}
	restore["confirmMetadata"] = true
	f.read(merged.ID, u, 9)
	f.request("POST", layoutURL+"/apply", restore, 200, nil)
	var restored service.Work
	f.request("GET", "works/"+origin.ID, nil, 200, &restored)
	if restored.Title != "珍藏本" || restored.ContinuePage != 9 || restored.ContinueUnitID != u.ID || restored.Tags[0].Name != "山水" || restored.Categories[0].Slug != "travel" { t.Fatalf("restored=%+v", restored) }
	if got := readProgressRows(t); len(got) != 1 || got[0].WorkID != origin.ID || got[0].RelativePage != 9 { t.Fatalf("cursor=%+v", got) }
}

func TestLibraryLayoutMetadataOnlyRestore(t *testing.T) {
	f := newShelfFixture(t)
	works := f.books("山海.cbz", "旧书.cbz")
	work := works[0]
	unit := work.Units[0]
	f.exec(`UPDATE LogicalWork SET title='旧标题',author='原作者',coverComicId=?,coverPage=1,coverSource='comic',
		year=2001,externalRating=8,externalRatingMax=10,externalRatingUpdatedAt=CURRENT_TIMESTAMP,lastScrapedAt=CURRENT_TIMESTAMP WHERE id=?`, unit.ComicID, work.ID)
	if err := store.ReplaceLogicalWorkTags(work.ID, []string{"山水", "风景"}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceLogicalWorkCategories(work.ID, []string{"travel"}); err != nil {
		t.Fatal(err)
	}
	rule := gin.H{"depth": 0, "editionScope": "library"}
	if p := f.preview(rule); p.MetadataChanges == nil || len(p.MetadataChanges) != 0 {
		t.Fatalf("unexpected rule warning: %+v", p)
	}
	f.request("POST", layoutURL+"/apply", rule, 200, nil)
	restore := gin.H{"snapshotId": "1"}
	// Relation display attributes and bookkeeping do not get restored.
	f.exec(`UPDATE Tag SET color='#aabbcc' WHERE name='山水'`)
	f.exec(`UPDATE Category SET name='新分类名' WHERE slug='travel'`)
	f.exec(`UPDATE LogicalWork SET layoutFingerprint='new',updatedAt=CURRENT_TIMESTAMP WHERE id=?`, work.ID)
	if p := f.preview(restore); p.MetadataChanges == nil || len(p.MetadataChanges) != 0 {
		t.Fatalf("spurious metadata changes: %+v", p)
	}
	f.exec(`UPDATE LogicalWork SET title='珍藏本',sortTitle='new',author='新作者',publisher='新出版社',year=NULL,
		description='新简介',language='zh',genre='风景',status='完结',metadataSource='manual',metadataLocked=1,
		externalRating=9,externalRatingMax=NULL,externalRatingSource='manual',externalRatingUpdatedAt=NULL,
		coverSource='url',coverComicId=NULL,coverPage=NULL,coverUrl='custom',coverAspectRatio=0.75,coverLocked=1,
		scrapeStatus='failed',lastScrapedAt=NULL,scrapeError='test' WHERE id=?`, work.ID)
	if err := store.ReplaceLogicalWorkTags(work.ID, []string{"珍藏"}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceLogicalWorkCategories(work.ID, nil); err != nil {
		t.Fatal(err)
	}
	p := f.preview(restore)
	if p.ChangedFiles != 0 || len(p.Examples) != 0 || len(p.MetadataChanges) != 1 || len(p.Conflicts) != 0 {
		t.Fatalf("metadata-only preview: %+v", p)
	}
	m := p.MetadataChanges[0]
	want := "title sortTitle author publisher year description language genre status metadataSource metadataLocked externalRating externalRatingMax externalRatingSource externalRatingUpdatedAt coverSource coverComicId coverPage coverUrl coverAspectRatio coverLocked scrapeStatus lastScrapedAt scrapeError tags categories"
	if m.WorkID != work.ID || m.RootPath != work.RootPath || m.Title != "珍藏本" || !m.Edited || !m.MetadataLocked || !m.CoverLocked || strings.Join(m.Fields, " ") != want {
		t.Fatalf("wrong overwrite warning: %+v", m)
	}
	f.request("POST", layoutURL+"/apply", restore, 400, nil)
	restore["confirmMetadata"] = true
	f.exec(`UPDATE LogicalWork SET author='再次修改' WHERE id=?`, work.ID)
	f.request("POST", layoutURL+"/apply", restore, 409, nil)
	delete(restore, "confirmMetadata")
	if next := f.preview(restore); next.Token == p.Token {
		t.Fatal("changed value with the same affected fields reused token")
	}
	f.request("POST", layoutURL+"/apply", restore, 400, nil)
	if list, err := store.LayoutSnapshots("books"); err != nil || len(list) != 1 {
		t.Fatalf("rejected restore wrote a snapshot: %v %v", list, err)
	}
	f.read(work.ID, unit, 6)
	restore["confirmMetadata"] = true
	f.request("POST", layoutURL+"/apply", restore, 200, nil)
	if got := readProgressRows(t); len(got) != 1 || got[0].RelativePage != 6 {
		t.Fatalf("lost live cursor: %+v", got)
	}
	if p := f.preview(gin.H{"snapshotId": "1"}); len(p.MetadataChanges) != 0 {
		t.Fatalf("restore and preview disagree: %+v", p)
	}
	backup, err := store.ReadLayoutSnapshot("books", "2")
	if err != nil || backup.Works[work.ID].Work.Author != "再次修改" {
		t.Fatalf("missing pre-restore edits: %+v %v", backup.Works, err)
	}
}

func TestLibraryLayoutRestoreUsesEffectiveCoverAndSnapshotToken(t *testing.T) {
	f := newShelfFixture(t)
	works := f.books("山海.cbz", "远山.cbz")
	work := works[0]
	f.exec(`UPDATE LogicalWork SET coverComicId=?,coverPage=2 WHERE id=?`, works[1].Units[0].ComicID, work.ID)
	rule := gin.H{"depth": 0, "editionScope": "library"}
	f.preview(rule)
	f.request("POST", layoutURL+"/apply", rule, 200, nil)
	restore := gin.H{"snapshotId": "1"}
	p := f.preview(restore)
	if len(p.MetadataChanges) != 1 || strings.Join(p.MetadataChanges[0].Fields, " ") != "coverComicId coverPage" {
		t.Fatalf("missing cover clear: %+v", p)
	}
	f.exec(`UPDATE LogicalWork SET coverComicId=NULL,coverPage=NULL WHERE id=?`, work.ID)
	if p := f.preview(restore); len(p.MetadataChanges) != 0 {
		t.Fatalf("invalid cover would not actually be restored: %+v", p)
	}
	f.exec(`UPDATE LayoutSnapshot SET payload=json_set(payload, ?, 'changed') WHERE id=1`, `$.works."`+work.ID+`".metadata.Author`)
	restore["confirmMetadata"] = true
	f.request("POST", layoutURL+"/apply", restore, 409, nil)
	if p := f.preview(restore); len(p.MetadataChanges) != 1 || strings.Join(p.MetadataChanges[0].Fields, " ") != "author" {
		t.Fatalf("wrong snapshot target: %+v", p)
	}
}

func TestLibraryLayoutRejectsStaleOrConflictingChangesAndRollsBack(t *testing.T) {
	f := newShelfFixture(t)
	works := f.books("分类/第一本.cbz", "分类/第二本.cbz")
	f.request("POST", layoutURL+"/preview", gin.H{"depth": 9, "editionScope": "global"}, 400, nil)
	req := gin.H{"depth": 1, "editionScope": "directory"}
	f.preview(req)
	f.exec(`UPDATE Comic SET title='changed' WHERE id='book1'`)
	f.request("POST", layoutURL+"/apply", req, 409, nil)
	f.preview(req)
	f.exec(`CREATE TRIGGER deny_shelf BEFORE INSERT ON WorkShelf BEGIN SELECT RAISE(ABORT,'test rollback'); END`)
	f.request("POST", layoutURL+"/apply", req, 500, nil)
	if snapshots, err := store.LayoutSnapshots("books"); err != nil || len(snapshots) != 0 { t.Fatalf("snapshot escaped rollback: %v %v", snapshots, err) }
	if layouts, err := store.LibraryLayouts(); err != nil || layouts["books"].Depth != 0 { t.Fatalf("layout escaped rollback: %v %v", layouts, err) }
	f.exec(`DROP TRIGGER deny_shelf`)
	f.request("POST", "works/merge", gin.H{"workIds": []string{works[0].ID, works[1].ID}}, 200, nil)
	if p := f.preview(req); len(p.Conflicts) == 0 { t.Fatal("manual grouping not protected") }
	f.request("POST", layoutURL+"/apply", req, 400, nil)
}

func TestLibraryLayoutRetentionAndPermissions(t *testing.T) {
	f := newShelfFixture(t)
	f.books("分类/作品.cbz")
	for i := 0; i < 11; i++ {
		req := gin.H{"depth": 1+i%2, "editionScope": "directory"}
		f.preview(req)
		f.request("POST", layoutURL+"/apply", req, 200, nil)
	}
	var count int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM LayoutSnapshot WHERE libraryId='books'`).Scan(&count); err != nil || count != 10 { t.Fatalf("count=%d %v", count, err) }
	f.request("GET", layoutURL+"/snapshots/1", nil, 404, nil)
	f.request("GET", "admin/libraries/default/layout/snapshots/11", nil, 404, nil)
	var index struct {
		Libraries []store.LibrarySnapshotSummary `json:"libraries"`
	}
	f.request("GET", "admin/libraries/layout-snapshots", nil, 200, &index)
	if len(index.Libraries) != 1 || len(index.Libraries[0].Snapshots) != 10 || index.Libraries[0].Snapshots[0].ID != "11" || index.Libraries[0].Snapshots[9].ID != "2" {
		t.Fatalf("unexpected retained snapshots: %+v", index)
	}
	f.cookie = createWorkTestUserSession(t, "shelf-reader", "shelf-session")
	f.request("GET", "admin/libraries/layout-snapshots", nil, 403, nil)
	f.request("GET", layoutURL, nil, 403, nil)
	f.request("POST", layoutURL+"/apply", gin.H{}, 403, nil)
}

func TestShelfFilesAndEditionRoundTrip(t *testing.T) {
	f := newShelfFixture(t)
	works := f.books("山海/第一卷.cbz", "山海/第一卷.pdf", "山海/第二卷.cbz", "山海/第二卷.pdf")
	if len(works) != 1 || works[0].ItemCount != 2 || works[0].FileCount != 4 || works[0].PageCount != 24 || len(works[0].Units[0].Editions) != 2 { t.Fatalf("editions: %+v", works) }
	work := works[0]
	var alt service.Work
	f.request("GET", "works/"+work.ID+"?comicId=book1", nil, 200, &alt)
	if alt.Units[0].ComicID != "book1" || alt.Units[1].ComicID != "book2" { t.Fatalf("wrong alternate: %+v", alt) }
	f.read(work.ID, work.Units[0], 2)
	f.read(work.ID, alt.Units[0], 7)
	var got service.Work
	f.request("GET", "works/"+work.ID, nil, 200, &got)
	if got.Units[0].ComicID != "book1" || got.ContinuePage != 7 { t.Fatalf("preferred=%+v", got) }
	f.request("GET", "works/"+work.ID+"?unitId="+work.Units[0].ID, nil, 200, &got)
	if got.Units[0].ComicID != "book0" || got.Units[0].LastReadPage != 2 || got.ContinuePage != 2 { t.Fatalf("other progress: %+v", got) }
	var page struct { Files []store.ShelfFile `json:"files"`; Total, Page int }
	f.request("GET", "catalog/files?view=files&libraryIds=books&dir="+url.QueryEscape("山海")+"&pageSize=1&focus=book1", nil, 200, &page)
	if page.Total != 4 || page.Files[0].ID != "book1" || page.Files[0].LastReadPage != 7 || page.Files[0].UnitID != alt.Units[0].ID { t.Fatalf("focus=%+v", page) }
	f.request("GET", "catalog/files?dir=", nil, 200, &page)
	if page.Total != 0 { t.Fatalf("root leaked nested files: %+v", page) }
	f.request("GET", "catalog/files?view=editions&pageSize=1&page=9", nil, 200, &page)
	if page.Total != 2 || page.Page != 2 || len(page.Files) != 1 || len(page.Files[0].Editions) != 2 { t.Fatalf("folded page=%+v", page) }
	for _, tc := range []struct { action string; count int }{{"split",3},{"auto",2},{"bind",2}} {
		ids := []string{"book0"}
		if tc.action == "bind" { ids = append(ids, "book1") }
		f.request("POST", "comics/book0/editions/"+tc.action, gin.H{"comicIds": ids}, 200, nil)
		f.request("GET", "works/"+work.ID, nil, 200, &got)
		if got.ItemCount != tc.count { t.Fatalf("%s: %d units", tc.action, got.ItemCount) }
	}
	f.request("POST", "comics/book0/editions/bind", gin.H{"comicIds": []string{"book2"}}, 400, nil)
	f.request("POST", "works/"+work.ID+"/split", gin.H{"unitIds": []string{got.Units[0].ID}}, 200, nil)
	for _, w := range fetchWorksForTest(t, f.r, f.cookie, "") {
		if w.FileCount != 2 || w.ItemCount != 1 { t.Fatalf("split lost version: %+v", w) }
	}
}

func TestShelfFileLocationAndDirectoryFallback(t *testing.T) {
	f := newShelfFixture(t)
	extra := t.TempDir()
	createWorkDeleteLibrary(t, "multi", f.root+"-unused", extra)
	createOPDSHandlerComic(t, "test-file", "中文/夏天 1/第01卷.cbz", "comic", "multi")
	createOPDSHandlerComic(t, "secret", "另一库.cbz", "comic", "books")
	file := writeWorkDeleteFile(t, extra, "中文/夏天 1/第01卷.cbz")
	var location map[string]any
	f.request("GET", "comics/test-file/location", nil, 200, &location)
	if location["absolutePath"] != file || location["canDownload"] != true || location["directory"] != "中文/夏天 1" { t.Fatalf("location=%v", location) }
	w := f.request("GET", "comics/test-file/download", nil, 200, nil)
	if w.Body.String() != "book" || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") { t.Fatal("not the original file") }
	f.cookie = createWorkTestUserSession(t,"viewer","viewer-session")
	if err := store.SetUserLibraryAccess("viewer", []store.LibraryAccessReq{{LibraryID:"multi",CanView:true}}); err != nil { t.Fatal(err) }
	location = nil
	f.request("GET", "comics/test-file/location", nil, 200, &location)
	if location["absolutePath"] != nil || location["canDownload"] != false { t.Fatalf("path leaked %v", location) }
	f.request("GET", "comics/test-file/download", nil, 403, nil)
	f.request("GET", "comics/secret/location", nil, 403, nil)
	f.request("POST", "comics/test-file/editions/split", gin.H{}, 403, nil)
	var listing workDirectoryListing
	f.request("GET", "libraries/multi/directories?view=files&page=99&parent="+url.QueryEscape("中文/已移除/下一级"), nil, 200, &listing)
	if listing.Parent != "中文" || listing.Page != 1 || len(listing.Directories) != 1 || listing.Directories[0].Path != "中文/夏天 1" { t.Fatalf("fallback=%+v", listing) }
	w = f.request("GET", "catalog/files?libraryIds=books,multi", nil, 200, nil)
	if strings.Contains(w.Body.String(),"secret") || !strings.Contains(w.Body.String(),"test-file") { t.Fatalf("files=%s", w.Body) }
	if err := os.Remove(file); err != nil { t.Fatal(err) }
	f.request("GET", "comics/test-file/location", nil, 200, &location)
	if location["exists"] != false { t.Fatalf("missing file=%v", location) }
}

func TestShelfFileNovelCountsAuthorsAndAccess(t *testing.T) {
	f := newShelfFixture(t)
	createWorkTestLibrary(t, "extra", "Extra", "private")
	f.exec(`UPDATE Library SET type='novel' WHERE id IN ('books','extra')`)
	createOPDSHandlerComic(t, "txt", "作品/山川.txt", "novel", "books")
	createOPDSHandlerComic(t, "epub", "作品/山川.epub", "novel", "books")
	createOPDSHandlerComic(t, "pdf", "作品/山川.pdf", "comic", "books")
	createOPDSHandlerComic(t, "hidden", "另一目录/山川.mobi", "novel", "extra")
	check := func(want int) {
		t.Helper()
		counts, err := store.GetLibraryCounts(map[string]string{"books": "novel"})
		if err != nil || counts["books"].WorkCount != want || counts["books"].FileCount != 3 {
			t.Fatalf("counts=%+v want %d/3: %v", counts, want, err)
		}
		var result struct { Total int }
		f.request("GET", "catalog/files?view=editions&libraryIds=books", nil, 200, &result)
		if result.Total != want {
			t.Fatalf("shelf total=%d want %d", result.Total, want)
		}
	}
	check(1)
	f.exec(`UPDATE Comic SET author=CASE WHEN id='txt' THEN '李' ELSE '陈' END`)
	check(3)
	f.exec(`UPDATE Comic SET author='李'`)
	check(1)
	f.request("POST", "comics/txt/editions/split", gin.H{}, 200, nil)
	check(2)
	f.request("POST", "comics/txt/editions/auto", gin.H{}, 200, nil)
	check(1)
	for _, lib := range []string{"books", "extra"} {
		base := "admin/libraries/" + lib + "/layout/"
		request := gin.H{"depth": 0, "editionScope": "global"}
		var p service.LayoutPreview
		f.request("POST", base+"preview", request, 200, &p)
		request["token"] = p.Token
		f.request("POST", base+"apply", request, 200, nil)
	}
	var related struct { Editions []store.ShelfFile }
	f.request("GET", "comics/txt/editions", nil, 200, &related)
	if len(related.Editions) != 4 {
		t.Fatalf("expected 4 linked formats: %+v", related)
	}
	f.cookie = createWorkTestUserSession(t, "restricted", "restricted-session")
	if err := store.SetUserLibraryAccess("restricted", []store.LibraryAccessReq{{LibraryID: "books", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	response := f.request("GET", "comics/txt/editions", nil, 200, &related)
	if len(related.Editions) != 3 || strings.Contains(response.Body.String(), "hidden") {
		t.Fatalf("restricted results: %s", response.Body)
	}
}

func TestOPDSEditionLinks(t *testing.T) {
	f := newShelfFixture(t)
	works := f.books("远山.cbz", "远山.pdf")
	user, key := createOPDSTestUserAndKey(t, "read-opds", "read-opds")
	if err := store.SetUserLibraryAccess(user.ID, []store.LibraryAccessReq{{LibraryID:"books",CanView:true,CanDownload:true}}); err != nil { t.Fatal(err) }
	for _, endpoint := range []string{"/api/opds/works", "/api/opds/works/"+works[0].ID} {
		w := performOPDSBasicRequest(f.r, endpoint, user.Username, key)
		if w.Code != 200 || strings.Count(w.Body.String(), `rel="http://opds-spec.org/acquisition"`) != 2 || strings.Count(w.Body.String(),"<entry>") != 1 { t.Fatalf("%s: %d %s", endpoint, w.Code, w.Body) }
	}
}
