package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
	"github.com/nowen-reader/nowen-reader/internal/workmodel"
	"testing"
)

func folderRequest(path, mode string) gin.H {
	return gin.H{"depth": 0, "editionScope": "directory", "folder": gin.H{"path": path, "mode": mode}}
}

func TestFolderRulePreviewApplyRestoreAndPartialPage(t *testing.T) {
	f := newShelfFixture(t)
	books := f.books("收藏/海/ABC1 初见.cbz", "收藏/海/ABC2 重逢.zip", "收藏/海/ABC3 离别.pdf", "收藏/海边/一日.cbz")
	if len(books) != 2 {
		t.Fatalf("auto: %d", len(books))
	}
	var work service.Work
	for _, b := range books {
		if b.RootPath == "收藏/海" {
			work = b
		}
	}
	if len(work.Units) != 3 {
		t.Fatalf("group %+v", work)
	}
	f.read(work.ID, work.Units[1], 4)
	var page struct{ Files []store.ShelfFile }
	f.request("GET", "catalog/files?libraryIds=books&pageSize=1&focus=book1", nil, 200, &page)
	if len(page.Files) != 1 || page.Files[0].WorkID != work.ID || page.Files[0].UnitID != work.Units[1].ID {
		t.Fatalf("partial: %+v", page)
	}
	var info struct {
		Folders     []service.FolderInfo
		FolderRules map[string]string
	}
	f.request("GET", layoutURL, nil, 200, &info)
	if len(info.Folders) != 3 {
		t.Fatalf("folder list: %+v", info)
	}
	for _, dir := range []string{"", ".", "../海", "收藏/../海", "/收藏/海"} {
		f.request("POST", layoutURL+"/preview", folderRequest(dir, "single"), 400, nil)
	}
	f.request("POST", layoutURL+"/preview", folderRequest("收藏/海", "other"), 400, nil)
	req := folderRequest("收藏/海", "separate")
	p := f.preview(req)
	if p.BeforeCount != 2 || p.AfterCount != 4 || p.ChangedFiles != 3 || len(p.Conflicts) > 0 {
		t.Fatalf("preview: %+v", p)
	}
	if n, _, _, _ := store.GetLibraryWorkCounts("books"); n != 2 {
		t.Fatal("preview changed state")
	}
	f.request("POST", layoutURL+"/apply", req, 200, nil)
	f.request("POST", layoutURL+"/apply", req, 409, nil)
	f.request("GET", layoutURL, nil, 200, &info)
	if info.FolderRules["收藏/海"] != "separate" || len(info.FolderRules) != 1 {
		t.Fatal(info)
	}
	if n, _, _, _ := store.GetLibraryWorkCounts("books"); n != 4 {
		t.Fatal(n)
	}
	var got service.Work
	separated := workmodel.StableWorkID("books", "收藏/海/ABC2 重逢.zip")
	f.request("GET", "works/"+separated, nil, 200, &got)
	if got.ContinuePage != 4 || got.ContinueUnitID != work.Units[1].ID {
		t.Fatalf("cursor after split: %+v", got)
	}
	f.read(separated, got.Units[0], 8)
	snapshots, err := store.LayoutSnapshots("books")
	if err != nil || len(snapshots) != 1 {
		t.Fatal(err)
	}
	req = gin.H{"snapshotId": snapshots[0].ID}
	f.preview(req)
	f.request("POST", layoutURL+"/apply", req, 200, nil)
	f.request("GET", "works/"+work.ID, nil, 200, &got)
	if got.ContinuePage != 8 || got.ContinueUnitID != work.Units[1].ID || len(got.Units) != 3 {
		t.Fatalf("cursor after restore: %+v", got)
	}
	req = folderRequest("收藏", "single")
	f.preview(req)
	f.request("POST", layoutURL+"/apply", req, 200, nil)
	if n, _, _, _ := store.GetLibraryWorkCounts("books"); n != 1 {
		t.Fatal(n)
	}
	req = folderRequest("收藏", "auto")
	f.preview(req)
	f.request("POST", layoutURL+"/apply", req, 200, nil)
	if n, _, _, _ := store.GetLibraryWorkCounts("books"); n != 2 {
		t.Fatal(n)
	}
}

func TestFolderMigrationExistingProgressAndMetadata(t *testing.T) {
	f := newShelfFixture(t)
	f.books("跳跃和乐福鞋/Scene1 初遇.cbz", "跳跃和乐福鞋/Scene2 重逢.cbz", "跳跃和乐福鞋/scene57 番外.cbz", "跳跃和乐福鞋/第57话 返校日.cbz")
	id := workmodel.StableWorkID("books", "跳跃和乐福鞋")
	var work service.Work
	f.request("GET", "works/"+id, nil, 200, &work)
	if len(work.Units) != 4 || !work.Units[3].Supplement || work.Units[2].Supplement {
		t.Fatal(work.Units)
	}
	f.read(id, work.Units[1], 6)
	oldRoot := "跳跃和乐福鞋/Scene2 重逢"
	oldID := workmodel.StableWorkID("books", oldRoot)
	f.exec(`INSERT INTO LogicalWork(id,libraryId,rootPath,title,sortTitle,author,metadataLocked) VALUES(?,'books',?,'自定标题','custom','原作者',1)`, oldID, oldRoot)
	f.exec(`UPDATE UserWorkProgress SET workId=? WHERE comicId='book1'`, oldID)
	f.exec(`UPDATE WorkShelf SET comicIds='["book0","book2","book3"]' WHERE workId=?`, id)
	f.exec(`INSERT INTO WorkShelf(workId,libraryId,baseTitle,addedAt,position,comicIds) VALUES(?,'books','旧名','',1,'["book1"]')`, oldID)
	f.exec(`UPDATE WorkShelfState SET ready=0 WHERE libraryId='books'`)
	if err := service.EnsureFolderGrouping(); err != nil {
		t.Fatal(err)
	}
	rev, _ := store.LayoutRevision()
	if err := service.EnsureFolderGrouping(); err != nil {
		t.Fatal(err)
	}
	if rev2, _ := store.LayoutRevision(); rev != rev2 {
		t.Fatal("second startup rewrote the shelf")
	}
	f.request("GET", "works/"+id, nil, 200, &work)
	if work.Author != "原作者" || work.Title != "自定标题" || work.ContinuePage != 6 || work.ContinueComicID != "book1" {
		t.Fatalf("migration: %+v", work)
	}
	if rows := readProgressRows(t); len(rows) != 1 || rows[0].WorkID != id {
		t.Fatal(rows)
	}
}

func TestFolderCloudLayoutPreservesInternalBoundaries(t *testing.T) {
	f := newShelfFixture(t)
	lib, err := store.CreateDrive115Library("121", "42", "日漫", "日漫")
	if err != nil {
		t.Fatal(err)
	}
	createOPDSHandlerComic(t, "c115_folder", "作品/无编号.cbz", "comic", lib)
	createOPDSHandlerComic(t, "c115_folder2", "作品/另一册.cbz", "comic", lib)
	f.exec(`UPDATE Comic SET pageCount=6 WHERE libraryId=?`, lib)
	f.exec(`INSERT INTO Drive115File(comicId,libraryId,remoteId,pickCode,sha1,stamp,revision,layout) VALUES('c115_folder',?,'42','offline','',1,'v1',?),('c115_folder2',?,'43','offline','',1,'v2','')`, lib, `{"TotalPages":6,"Units":[{"Title":"第一话","DisplayLabel":"第一话","Path":"第一话","StartPage":0,"PageCount":3},{"Title":"后记","DisplayLabel":"后记","Path":"后记","StartPage":3,"PageCount":3}]}`, lib)
	if err := service.PersistDetectedWorksForLibraries([]string{lib}); err != nil {
		t.Fatal(err)
	}
	url := "admin/libraries/" + lib + "/layout"
	req := folderRequest("作品", "single")
	var p service.LayoutPreview
	f.request("POST", url+"/preview", req, 200, &p)
	if p.BeforeCount != 2 || p.AfterCount != 1 {
		t.Fatalf("cloud: %+v", p)
	}
	req["token"] = p.Token
	f.request("POST", url+"/apply", req, 200, nil)
	var n int
	if err := store.DB().QueryRow(`SELECT json_array_length(unitData) FROM WorkShelf WHERE libraryId=?`, lib).Scan(&n); err != nil || n != 3 {
		t.Fatalf("cache lost: %d %v", n, err)
	}
	var got service.Work
	f.request("GET", "works/"+workmodel.StableWorkID(lib, "作品"), nil, 200, &got)
	if len(got.Units) != 3 || !got.Units[2].Supplement || got.Units[2].StartPage != 3 {
		t.Fatal(got.Units)
	}
	f.request("POST", url+"/preview", gin.H{"depth": 1, "editionScope": "global"}, 400, nil)
}
