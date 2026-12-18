package handler

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestRecallWorkSessions(t *testing.T) {
	f := newShelfFixture(t)
	work := f.books("山海/第一卷.cbz", "山海/第一卷.pdf", "山海/第二卷.cbz")[0]
	path := "works/" + work.ID
	viewer := f
	viewer.cookie = createWorkTestUserSession(t, "viewer", "recall-reader")
	viewer.request("GET", path+"?recall=1", nil, 404, nil)
	f.read(work.ID, work.Units[0], 10)
	id := work.Units[0].ComicID
	other := "book1"
	if id == other {
		other = "book0"
	}
	check := func(query, expected string) {
		t.Helper()
		var body map[string]json.RawMessage
		f.request("GET", path+query, nil, 200, &body)
		if got := string(body["recallPages"]); got != expected {
			t.Fatalf("%s recallPages=%q, want %q", query, got, expected)
		}
	}
	check("?recall=1", "")
	f.exec(`INSERT INTO ReadingSession(userId,comicId,startPage,endPage,duration) VALUES ('viewer',?,3,4,8)`, id)
	add := func(comic string, start, end, duration int) {
		t.Helper()
		f.exec(`INSERT INTO ReadingSession(userId,comicId,startPage,endPage,duration)
			SELECT id,?,?,?,? FROM User WHERE username='admin'`, comic, start, end, duration)
	}
	add(other, 2, 5, 10)
	add("book2", 6, 8, 10)
	add(id, 1, 7, 4)
	add(id, 7, 10, 1)
	add(id, -1, 11, 4)
	add(id, 3, 4, 0)
	check("?recall=1", "[1,7]")
	check("", "")
	check("?recall=true", "")
	check("?recall=1&comicId="+other, "")
	add(id, 0, 9, 1)
	add(id, 4, 2, 3)
	add(id, 6, 6, 5)
	check("?recall=1", "[0,2,4,6,7,9]")
	f.request("PUT", path+"/reading-status", gin.H{"status": "unread"}, 200, nil)
	check("?recall=1", "")
}

func TestRecallNullableEndpointsAndReadFailure(t *testing.T) {
	f := newShelfFixture(t)
	work := f.books("单卷.cbz")[0]
	f.read(work.ID, work.Units[0], 8)
	// The current schema requires non-null endpoints. Shadow it only on this
	// test connection to exercise historical rows and a failed scan.
	store.DB().SetMaxOpenConns(1)
	f.exec(`CREATE TEMP TABLE ReadingSession AS SELECT * FROM main.ReadingSession WHERE 0`)
	f.exec(`INSERT INTO temp.ReadingSession(id,userId,comicId,startedAt,duration,startPage,endPage)
		SELECT 1,id,'book0',CURRENT_TIMESTAMP,2,NULL,4 FROM User WHERE username='admin'`)
	path := "works/" + work.ID + "?recall=1"
	var got map[string]json.RawMessage
	f.request("GET", path, nil, 200, &got)
	if string(got["recallPages"]) != "[4]" {
		t.Fatalf("null endpoint treated as a page: %s", got["recallPages"])
	}
	f.exec(`UPDATE temp.ReadingSession SET startPage='invalid'`)
	var failed map[string]json.RawMessage
	f.request("GET", path, nil, 200, &failed)
	if _, exists := failed["recallPages"]; exists || string(failed["continuePage"]) != "8" {
		t.Fatal("failed recall query changed the work response")
	}
}

func TestRecallWorkChapterRanges(t *testing.T) {
	f := newShelfFixture(t)
	createOPDSHandlerComic(t, "packed", "合订本.cbz", "comic", "books")
	work := &service.Work{ID: "w", ContinueComicID: "packed", ContinueUnitID: "last", ContinuePage: 13,
		Units: []service.WorkUnit{
			{WorkID: "w", ComicID: "packed", ID: "first", StartPage: 2, PageCount: 3},
			{WorkID: "other", ComicID: "packed", ID: "foreign", StartPage: 5, PageCount: 2},
			{WorkID: "w", ComicID: "packed", ID: "last", StartPage: 10, PageCount: 4},
		}}
	f.exec(`INSERT INTO ReadingSession(userId,comicId,startPage,endPage,duration) VALUES
		('reader','packed',1,2,5), ('reader','packed',4,5,5), ('reader','packed',9,10,5), ('reader','packed',12,13,5)`)
	if got := workRecallPages("reader", work); !slices.Equal(got, []int{2, 4, 10, 12}) {
		t.Fatalf("wrong physical pages: %v", got)
	}
	if got := workRecallPages("", work); len(got) != 0 {
		t.Fatalf("anonymous recall: %v", got)
	}
	work.ContinuePage = 14
	if got := workRecallPages("reader", work); len(got) != 0 {
		t.Fatalf("invalid cursor: %v", got)
	}
}

func TestRecallLocalPage(t *testing.T) {
	f := newShelfFixture(t)
	path := filepath.Join(f.root, "local.cbz")
	if err := os.WriteFile(path, createChapterImageCBZ(t), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.InvalidateContentFileCaches("local", path) })
	createOPDSHandlerComic(t, "local", "local.cbz", "comic", "books")
	const page = "comics/local/page/2"
	recall := f.request("GET", page+"?recall=1", nil, 200, nil)
	normal := f.request("GET", page, nil, 200, nil)
	if recall.Body.Len() == 0 || !bytes.Equal(recall.Body.Bytes(), normal.Body.Bytes()) {
		t.Fatal("local page mismatch")
	}
}

func TestFileReadingWorkPinsEditionAndScopesLookup(t *testing.T) {
	f := newShelfFixture(t)
	work := f.books("山海/第一卷.cbz", "山海/第一卷.pdf", "山海/第二卷.cbz")[0]
	f.read(work.ID, work.Units[1], 7)
	resetWorkCatalogCache()
	var got service.Work
	w := f.request("GET", "comics/book1/reading-work?comicId=book0", nil, 200, &got)
	if w.Header().Get("Cache-Control") != "private, no-store" || got.ID != work.ID ||
		len(got.Units) != 2 || got.Units[0].ComicID != "book1" || len(got.Units[0].Editions) != 2 ||
		got.Units[1].ComicID != "book2" || got.ContinueComicID != "book2" {
		t.Fatalf("wrong edition or order: %+v", got)
	}
	createOPDSHandlerComic(t, "text", "山海/第三卷.txt", "novel", "books")
	f.request("GET", "comics/text/reading-work", nil, 204, nil)
	f.cookie = createWorkTestUserSession(t, "viewer", "reader-cookie")
	f.request("GET", "comics/book1/reading-work", nil, 403, nil)
	if err := store.SetUserLibraryAccess("viewer", []store.LibraryAccessReq{{LibraryID: "books", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	var other service.Work
	f.request("GET", "comics/book0/reading-work", nil, 200, &other)
	if other.ContinueComicID != "" || other.Units[0].ComicID != "book0" {
		t.Fatalf("another reader's cursor or edition leaked: %+v", other)
	}
}

func TestFileReadingWorkTracksMergeSplitAndDirtyShelf(t *testing.T) {
	f := newShelfFixture(t)
	works := f.books("山海/第一卷.cbz", "山海/第二卷.cbz", "星河/第三卷.cbz", "星河/第四卷.cbz")
	ids := map[string]string{}
	for _, work := range works {
		ids[work.RootPath] = work.ID
	}
	f.request("POST", "works/merge", gin.H{"workIds": []string{ids["山海"], ids["星河"]}}, 200, nil)
	var merged service.Work
	f.request("GET", "comics/book2/reading-work", nil, 200, &merged)
	if merged.ID != ids["山海"] || !merged.ManualMembership || len(merged.Units) != 4 {
		t.Fatalf("merge not reflected: %+v", merged)
	}
	var split struct{ WorkID string }
	f.request("POST", "works/"+merged.ID+"/split", gin.H{
		"unitIds": []string{merged.Units[1].ID, merged.Units[2].ID},
	}, 200, &split)
	createOPDSHandlerComic(t, "new", "山海/第五卷.cbz", "comic", "books")
	createOPDSHandlerComic(t, "unrelated", "山海续/第六卷.cbz", "comic", "books")
	createWorkTestLibrary(t, "hidden", "Hidden", "private")
	createOPDSHandlerComic(t, "elsewhere", "山海/第七卷.cbz", "comic", "hidden")
	resetWorkCatalogCache()
	var moved, remaining service.Work
	f.request("GET", "comics/"+merged.Units[1].ComicID+"/reading-work", nil, 200, &moved)
	if moved.ID != split.WorkID || len(moved.Units) != 2 || moved.Units[1].ID != merged.Units[2].ID {
		t.Fatalf("wrong split: %+v", moved)
	}
	f.request("GET", "comics/new/reading-work", nil, 200, &remaining)
	if remaining.ID != merged.ID || len(remaining.Units) != 3 || !remaining.ManualMembership {
		t.Fatalf("wrong remaining chapters: %+v", remaining)
	}
	globalWorkCatalogCache.mu.Lock()
	loads := len(globalWorkCatalogCache.entries)
	globalWorkCatalogCache.mu.Unlock()
	if loads != 0 {
		t.Fatal("file lookup loaded the full work catalog")
	}
}

func TestFileReadingWorkRejectsStaleShelfAndUsesConfiguredDepth(t *testing.T) {
	f := newShelfFixture(t)
	f.books("作者/山海/晨光.cbz", "作者/山海/暮色.cbz", "作者/其他/散本.cbz")
	req := gin.H{"depth": 2, "editionScope": "directory"}
	f.preview(req)
	f.request("POST", layoutURL+"/apply", req, 200, nil)
	var got service.Work
	f.request("GET", "comics/book0/reading-work", nil, 200, &got)
	if len(got.Units) != 2 || got.RootPath != "作者/山海" {
		t.Fatalf("wrong depth: %+v", got)
	}
	// A stale index can still name a valid sibling; never open it instead.
	f.exec(`UPDATE WorkShelf SET comicIds='["book1"]' WHERE workId=?`, got.ID)
	f.request("GET", "comics/book0/reading-work", nil, 204, nil)
	f.exec(`UPDATE WorkShelfState SET ready=0 WHERE libraryId='books'`)
	var dirty service.Work
	f.request("GET", "comics/book0/reading-work", nil, 200, &dirty)
	if dirty.ID != got.ID || len(dirty.Units) != 2 {
		t.Fatalf("dirty shelf changed grouping: %+v", dirty)
	}
}

func TestFileReadingWorkKeepsInternalChapters(t *testing.T) {
	f := newShelfFixture(t)
	path := filepath.Join(f.root, "合订本.cbz")
	if err := os.WriteFile(path, createChapterImageCBZ(t), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.InvalidateContentFileCaches("packed", path) })
	createOPDSHandlerComic(t, "packed", "合订本.cbz", "comic", "books")
	f.exec(`UPDATE Comic SET pageCount=4 WHERE id='packed'`)
	var got service.Work
	f.request("GET", "comics/packed/reading-work", nil, 200, &got)
	if len(got.Units) != 2 || got.Units[0].ComicID != "packed" || got.Units[1].ComicID != "packed" ||
		got.Units[0].StartPage != 0 || got.Units[1].StartPage != 2 || got.Units[0].ID == got.Units[1].ID {
		t.Fatalf("archive chapters lost: %+v", got)
	}
}
