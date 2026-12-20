package handler

import (
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type upstreamTestAssets struct {
	Bookmark   gin.H
	Bookmarks  []gin.H
	Highlight  gin.H
	Highlights []gin.H
	Success    bool
}

func (f shelfFixture) assets(method, path string, body any) upstreamTestAssets {
	f.t.Helper()
	var result upstreamTestAssets
	f.android(method, path, body, 200, &result)
	return result
}

func (f shelfFixture) webMarks(path string) []readerMark {
	f.t.Helper()
	var result struct{ Items []readerMark }
	f.request("GET", path, nil, 200, &result)
	return result.Items
}

func TestUpstreamArchiveBookmarks(t *testing.T) {
	f, w := newUpstreamArchive(t)
	id := upstreamUnitID(w, w.Units[1])
	file := w.Units[1].ComicID
	first := "comics/" + upstreamUnitID(w, w.Units[0]) + "/bookmarks"
	second := "comics/" + id + "/bookmarks"
	physical := "comics/" + file + "/bookmarks"
	web := "reading/" + file + "/marks?kind=comic"
	add := gin.H{"id": "comic-page-0", "pageIndex": 0, "createdAt": 100}
	anon := f
	anon.cookie = ""
	anon.android("GET", second, nil, 401, nil)
	viewer := f
	viewer.cookie = createWorkTestUserSession(t, "mark-reader", "mark-session")
	viewer.android("POST", second, add, 404, nil)
	viewer.android("GET", physical, nil, 403, nil)
	f.android("POST", second+"?account=mark-reader", add, 403, nil)
	for _, page := range []int{-1, 2} {
		f.android("POST", second, gin.H{"pageIndex": page}, 400, nil)
	}
	f.android("POST", physical, gin.H{"pageIndex": 4}, 400, nil)
	f.android("POST", second, gin.H{"id": "comic-page-1", "pageIndex": 0}, 400, nil)
	f.android("POST", second+"/import", gin.H{"bookmarks": []any{add, gin.H{"pageIndex": 2}}}, 400, nil)
	if len(f.webMarks(web)) != 0 {
		t.Fatal("bad batch wrote a partial bookmark")
	}
	bm := f.assets("POST", second, add).Bookmark
	if bm["id"] != "comic-page-0" || bm["comicId"] != id || bm["pageIndex"] != float64(0) || bm["createdAt"] != float64(100) || bm["name"] != "" {
		t.Fatalf("wrong original response: %v", bm)
	}
	marks := f.webMarks(web)
	if len(marks) != 1 || marks[0].ID != "page:2" || *marks[0].PageIndex != 2 || marks[0].Timestamp != 100 {
		t.Fatalf("wrong web page: %+v", marks)
	}
	if got := f.assets("GET", first, nil).Bookmarks; got == nil || len(got) != 0 {
		t.Fatalf("second chapter leaked: %v", got)
	}
	if got := f.assets("GET", physical, nil).Bookmarks; len(got) != 1 || got[0]["id"] != "comic-page-2" || got[0]["pageIndex"] != float64(2) {
		t.Fatalf("physical projection: %v", got)
	}
	f.android("DELETE", first+"/comic-page-2", nil, 400, nil)
	f.android("DELETE", first+"/page:2", nil, 400, nil)
	f.android("PUT", first+"/comic-page-0", gin.H{"name": "wrong"}, 404, nil)
	f.android("DELETE", first+"/comic-page-0", nil, 200, nil)
	f.android("PUT", second+"/comic-page-0", gin.H{"name": "山海", "note": "分话"}, 200, nil)
	if got := f.webMarks(web); len(got) != 1 || got[0].Name != "山海" || got[0].Note != "分话" || got[0].Timestamp != 100 {
		t.Fatalf("edit not reflected: %+v", got)
	}
	if err := store.SetUserLibraryAccess("mark-reader", []store.LibraryAccessReq{{LibraryID: "books", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	if len(viewer.assets("GET", second, nil).Bookmarks) != 0 {
		t.Fatal("another reader saw the admin bookmark")
	}
	viewer.android("POST", second, add, 200, nil)
	if !f.assets("DELETE", second+"/comic-page-0", nil).Success || len(f.webMarks(web)) != 0 || len(viewer.webMarks(web)) != 1 {
		t.Fatal("delete used wrong account or page")
	}
	f.request("POST", web, gin.H{"items": []gin.H{
		{"id": "page:0", "pageIndex": 0, "timestamp": 10},
		{"id": "page:3", "pageIndex": 3, "timestamp": 20, "note": "网页"},
	}}, 200, nil)
	got := f.assets("POST", second+"/import", gin.H{"bookmarks": []any{add}}).Bookmarks
	if len(got) != 1 || got[0]["pageIndex"] != float64(1) || got[0]["note"] != "网页" || got[0]["id"] != "comic-page-1" {
		t.Fatalf("web to chapter or tombstone mismatch: %v", got)
	}
	f.request("POST", web, gin.H{"deleted": []gin.H{{"id": "page:3", "updatedAt": 21}}}, 200, nil)
	if len(f.assets("GET", second, nil).Bookmarks) != 0 || len(f.assets("GET", first, nil).Bookmarks) != 1 {
		t.Fatal("web deletion leaked across units")
	}
}

func TestUpstreamNovelAssets(t *testing.T) {
	f := newShelfFixture(t)
	createOPDSHandlerComic(t, "novel", "故事.txt", "novel", "books")
	f.exec(`UPDATE Comic SET pageCount=5 WHERE id='novel'`)
	const bm = "comics/novel/bookmarks"
	const hl = "comics/novel/highlights"
	const web = "reading/novel/marks?kind="
	for _, input := range []gin.H{{}, {"pageIndex": 5}, {"chapterIndex": -1}, {"pageIndex": 1, "positionRatio": 1.1},
		{"pageIndex": 1, "createdAt": time.Now().Add(48 * time.Hour).UnixMilli()}} {
		f.android("POST", bm, input, 400, nil)
	}
	input := gin.H{"id": "bookmark-321", "pageIndex": 4, "positionRatio": 0.75, "chapterTitle": "第五章", "name": "尾声", "note": "结局", "createdAt": 200, "updatedAt": 220}
	f.android("POST", bm, input, 200, nil)
	input["note"] = "同一时钟不应覆盖"
	f.android("POST", bm, input, 409, nil)
	input["note"] = "结局"
	marks := f.webMarks(web + "novel")
	if len(marks) != 1 || *marks[0].ChapterIndex != 4 || marks[0].PageIndex != nil || *marks[0].PositionRatio != 0.75 || marks[0].Timestamp != 200 || marks[0].UpdatedAt != 220 {
		t.Fatalf("wrong native novel mark: %+v", marks)
	}
	f.request("POST", web+"novel", gin.H{"items": []gin.H{{"id": "网页 1", "chapterIndex": 1, "positionRatio": 0.5, "timestamp": 123, "note": "页内"}}}, 200, nil)
	batch := gin.H{"bookmarks": []gin.H{input, {"id": "dup", "chapterIndex": 1, "positionRatio": 0.5001}, {"id": "legacy", "chapterIndex": 1, "positionRatio": 0.2, "timestamp": 99}}}
	for range 2 {
		got := f.assets("POST", bm+"/import", batch).Bookmarks
		if len(got) != 3 || got[0]["createdAt"] != float64(99) || got[1]["pageIndex"] != float64(1) || got[1]["id"] != "网页 1" || got[2]["chapterTitle"] != "第五章" {
			t.Fatalf("unexpected merge/order: %v", got)
		}
	}
	path := bm + "/" + url.PathEscape("网页 1")
	edit := f.assets("PUT", path, gin.H{"name": "新名", "note": "修改"}).Bookmark
	if edit["positionRatio"] != 0.5 || edit["createdAt"] != float64(123) || edit["note"] != "修改" {
		t.Fatalf("lost chapter position: %v", edit)
	}
	f.android("DELETE", path, nil, 200, nil)
	f.android("PUT", path, gin.H{"name": "无"}, 404, nil)
	if len(f.webMarks(web+"novel")) != 2 {
		t.Fatal("novel deletion missing")
	}
	line := gin.H{"id": "h1", "chapterIndex": 1, "text": "摘录", "note": "读后感", "color": "#fbbf24", "createdAt": 432}
	if got := f.assets("POST", hl, line).Highlight; got["startOffset"] != float64(-1) || got["text"] != "摘录" {
		t.Fatalf("unexpected highlight: %v", got)
	}
	f.android("PUT", hl+"/h1", gin.H{"note": "批注", "color": "#abcdef"}, 200, nil)
	if got := f.webMarks(web + "highlight"); len(got) != 1 || got[0].Color != "#abcdef" || got[0].Note != "批注" || got[0].Timestamp != 432 {
		t.Fatalf("highlight missing: %+v", got)
	}
	f.request("POST", web+"highlight", gin.H{"items": []gin.H{{"id": "h2", "chapterIndex": 0, "timestamp": 111, "text": "网页划线"}}}, 200, nil)
	if got := f.assets("POST", hl+"/import", gin.H{"highlights": []gin.H{line}}).Highlights; len(got) != 2 || got[0]["text"] != "网页划线" {
		t.Fatalf("unexpected highlight merge: %v", got)
	}
	line["startOffset"] = 42
	f.android("POST", hl, line, 422, nil)
	f.android("DELETE", hl+"/h2", nil, 200, nil)
	if len(f.assets("GET", hl, nil).Highlights) != 1 || len(f.webMarks(web+"highlight")) != 1 {
		t.Fatal("highlight delete failed")
	}
}

func TestUpstreamBookmarkPages(t *testing.T) {
	f := newShelfFixture(t)
	f.books("长篇.cbz")
	f.exec(`UPDATE Comic SET pageCount=105 WHERE id='book0'`)
	const path = "comics/book0/bookmarks"
	var batch []gin.H
	for i := 104; i >= 0; i-- {
		batch = append(batch, gin.H{"id": fmt.Sprintf("comic-page-%d", i), "pageIndex": i, "createdAt": 123})
	}
	f.android("POST", path+"/import", gin.H{"bookmarks": batch}, 200, nil)
	got := f.assets("GET", path, nil).Bookmarks
	if len(got) != 105 || got[104]["pageIndex"] != float64(104) {
		t.Fatalf("truncated or lexicographic results: %d", len(got))
	}
	f.android("POST", "comics/book0/highlights", gin.H{"chapterIndex": 0, "text": "x"}, 400, nil)
}

func TestUpstreamReaderPreferences(t *testing.T) {
	f, w := newUpstreamArchive(t)
	file := w.Units[0].ComicID
	unit := upstreamUnitID(w, w.Units[1])
	const path = "user/reader-preferences"
	const web = "reading/preferences?kind="
	f.request("PUT", web+"comic", gin.H{"values": gin.H{"webMode": "double", "detailRecall": true, "webDirection": "ltr"}}, 200, nil)
	var initial struct{ GlobalComic gin.H }
	f.android("GET", path, nil, 200, &initial)
	if initial.GlobalComic["mode"] != "double" || initial.GlobalComic["detailRecall"] != nil {
		t.Fatalf("wrong web fallback: %v", initial)
	}
	global := gin.H{"mode": "webtoon", "direction": "rtl", "doubleCoverAlone": false, "doublePageNoGap": true, "fitMode": "container",
		"showPageNumber": true, "autoPageInterval": 8, "pageFlipEffect": "none", "pageFlipSound": false}
	put := func(scope string, prefs gin.H, status int) {
		t.Helper()
		f.android("PUT", path, gin.H{"scope": scope, "prefs": prefs}, status, nil)
	}
	put("global_comic", global, 200)
	put("global_novel", gin.H{"fontSize": 22, "lineHeight": 1.5, "theme": "day", "fontFamily": "kai", "paddingLevel": "wide", "pageMode": "swipe"}, 200)
	put("global_novel", gin.H{"pageMode": "realistic"}, 422)
	put("series:"+w.ID, gin.H{"mode": "single", "fitMode": "height"}, 200)
	put("comic:"+file, gin.H{"mode": "double"}, 200)
	put("comic:"+unit, gin.H{"mode": "webtoon"}, 422)
	put("library:books", gin.H{}, 400)
	var native struct{ Values gin.H }
	f.request("GET", web+"comic", nil, 200, &native)
	if v := native.Values; v["appMode"] != "webtoon" || v["webMode"] != "double" || v["detailRecall"] != true || v["appDirection"] != "rtl" {
		t.Fatalf("clobbered preferences: %v", v)
	}
	var novel struct{ Values gin.H }
	f.request("GET", web+"novel", nil, 200, &novel)
	if v := novel.Values; v["font"] != "kai" || v["padding"] != "wide" || v["appPageMode"] != "swipe" {
		t.Fatalf("invalid novel mapping: %v", v)
	}
	var got struct{ GlobalComic, GlobalNovel, ResolvedComic gin.H }
	f.android("GET", path+"?comicId="+file+"&seriesId="+w.ID, nil, 200, &got)
	if got.GlobalComic["pageFlipSound"] != false || got.GlobalNovel["fontFamily"] != "kai" || got.ResolvedComic["mode"] != "double" || got.ResolvedComic["fitMode"] != "height" {
		t.Fatalf("invalid resolved layers: %+v", got)
	}
	f.android("DELETE", path+"?scope=comic:"+file, nil, 200, nil)
	var after struct{ ComicOverride, ResolvedComic gin.H }
	f.android("GET", path+"?comicId="+file+"&seriesId="+w.ID, nil, 200, &after)
	if after.ComicOverride != nil || after.ResolvedComic["mode"] != "single" {
		t.Fatalf("reset failed: %+v", after)
	}
	viewer := f
	viewer.cookie = createWorkTestUserSession(t, "prefs-reader", "prefs-session")
	viewer.android("GET", path+"?comicId="+file, nil, 403, nil)
	viewer.android("DELETE", path+"?scope=series:"+w.ID, nil, 403, nil)
	viewer.android("GET", path+"?comicId="+unit, nil, 404, nil)
}
