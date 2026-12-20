package handler

import (
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/drive115"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type driveTransport struct {
	archive   []byte
	lists     atomic.Int32
	links     atomic.Int32
	transfers atomic.Int32
}

func (m *driveTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	resp := &http.Response{StatusCode: 200, Header: make(http.Header)}
	var data string
	switch r.URL.Host + r.URL.Path {
	case "passportapi.115.com/open/authDeviceCode":
		if r.ParseForm() != nil || r.PostForm.Get("client_id") != "100195131" {
			return nil, fmt.Errorf("wrong app")
		}
		data = `{"state":1,"data":{"uid":"fixture","qrcode":"offline-fixture","sign":"demo","time":12}}`
	case "qrcodeapi.115.com/get/status/":
		data = `{"state":1,"data":{"status":2}}`
	case "passportapi.115.com/open/deviceCodeToToken":
		data = `{"state":1,"data":{"access_token":"offline-access","refresh_token":"offline-refresh","expires_in":3600}}`
	case "proapi.115.com/open/user/info":
		data = `{"state":true,"data":{"user_id":121,"user_name":"样本"}}`
	case "proapi.115.com/open/ufile/files":
		m.lists.Add(1)
		switch r.URL.Query().Get("cid") {
		case "0":
			data = `{"state":true,"count":1,"data":[{"fid":"92","pid":"0","fc":"0","fn":"漫画","upt":23}]}`
		case "92":
			data = fmt.Sprintf(`{"state":true,"count":1,"data":[{"fid":"94","pid":"92","fc":"1","fn":"山海.cbz","pc":"offline-pick","fs":%d,"upt":23,"sha1":"%x"}]}`, len(m.archive), sha1.Sum(m.archive))
		default:
			return nil, fmt.Errorf("unexpected folder")
		}
	case "proapi.115.com/open/ufile/downurl":
		m.links.Add(1)
		data = fmt.Sprintf(`{"state":true,"data":{"94":{"file_size":%d,"pick_code":"offline-pick","sha1":"%x","url":{"url":"https://files.115cdn.net/fixture"}}}}`, len(m.archive), sha1.Sum(m.archive))
	case "files.115cdn.net/fixture":
		m.transfers.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			return nil, fmt.Errorf("unexpected headers")
		}
		resp.StatusCode = http.StatusPartialContent
		resp.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(m.archive)-1, len(m.archive)))
		resp.ContentLength = int64(len(m.archive))
		resp.Body = io.NopCloser(bytes.NewReader(m.archive))
		return resp, nil
	default:
		return nil, fmt.Errorf("unexpected request")
	}
	resp.Body = io.NopCloser(strings.NewReader(data))
	return resp, nil
}

func TestRecallDrive115CacheOnly(t *testing.T) {
	f := newShelfFixture(t)
	fake := &driveTransport{archive: createChapterImageCBZ(t)}
	s := service.Drive115()
	s.Client = drive115.NewWithTransport(filepath.Join(config.DataDir(), "private"), fake)
	s.Cache = drive115.NewCacheWithTransport(config.DataDir(), 8<<20, fake)
	var challenge struct{ ID string }
	f.request("POST", "admin/drive115/authorize", nil, 200, &challenge)
	f.request("POST", "admin/drive115/authorize/check", gin.H{"id": challenge.ID}, 200, nil)
	lib, err := store.CreateDrive115Library("121", "92", "漫画", "测试")
	if err != nil {
		t.Fatal(err)
	}
	const id = "c115_recall"
	createOPDSHandlerComic(t, id, "山海.cbz", "comic", lib)
	f.exec(`UPDATE Comic SET fileSize=? WHERE id=?`, len(fake.archive), id)
	f.exec(`INSERT INTO Drive115File(comicId,libraryId,remoteId,pickCode,sha1,stamp,revision)
		VALUES(?,?,'94','offline-pick','',23,'v1')`, id, lib)
	dir := filepath.Join(config.GetPagesCacheDir(), id, "reader", "v1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1.png"), []byte("cached"), 0600); err != nil {
		t.Fatal(err)
	}
	const hit = "comics/" + id + "/page/1?recall=1"
	viewer := f
	viewer.cookie = createWorkTestUserSession(t, "recall-viewer", "offline-reader")
	viewer.request("GET", hit, nil, 403, nil)
	f.request("GET", "comics/"+id+"/page/0?recall=1", nil, 404, nil)
	f.request("GET", "comics/"+id+"/pages?indexed=1", nil, 204, nil)
	f.request("GET", "comics/"+id+"/page/0?preview=1", nil, 204, nil)
	f.request("GET", "comics/"+id+"/page/1?preview=1", nil, 200, nil)
	f.request("GET", "comics/"+id+"/thumbnail?cached=1", nil, 204, nil)
	if w := f.request("GET", hit, nil, 200, nil); w.Body.String() != "cached" {
		t.Fatal("did not serve the existing page")
	}
	file, err := store.GetDrive115File(id)
	if err != nil || file.Layout != "" {
		t.Fatalf("unexpected layout: %q, %v", file.Layout, err)
	}
	if pages, err := store.Drive115Pages(file); err != nil || len(pages) != 0 {
		t.Fatalf("unexpected page index: %v, %v", pages, err)
	}
	f.exec(`UPDATE Drive115File SET revision='v2' WHERE comicId=?`, id)
	f.request("GET", hit, nil, 404, nil)
	f.exec(`UPDATE Drive115File SET revision='v1', available=0 WHERE comicId=?`, id)
	f.request("GET", hit, nil, 404, nil)
	f.exec(`UPDATE Drive115File SET available=1 WHERE comicId=?`, id)
	f.request("DELETE", "admin/drive115/authorization", nil, 204, nil)
	f.request("GET", hit, nil, 404, nil)
	if fake.lists.Load() != 0 || fake.links.Load() != 0 || fake.transfers.Load() != 0 {
		t.Fatal("recall contacted the provider")
	}
}

func TestDrive115ScanReadAndProgressAcrossProtocols(t *testing.T) {
	f := newShelfFixture(t)
	fake := &driveTransport{archive: createChapterImageCBZ(t)}
	s := service.Drive115()
	root := config.DataDir()
	private := filepath.Join(root, "private")
	s.Client = drive115.NewWithTransport(private, fake)
	s.Cache = drive115.NewCacheWithTransport(root, 8<<20, fake)
	const admin = "admin/drive115/"
	viewer := f
	viewer.cookie = createWorkTestUserSession(t, "drive-viewer", "offline-viewer")
	viewer.request("GET", admin+"status", nil, 403, nil)
	viewer.request("POST", admin+"authorize", nil, 403, nil)
	var challenge struct{ ID, QRCode string }
	f.request("POST", admin+"authorize", nil, 200, &challenge)
	if challenge.ID == "" || challenge.QRCode != "offline-fixture" {
		t.Fatal("missing consent screen")
	}
	var confirmation struct{ State string }
	f.request("POST", admin+"authorize/check", gin.H{"id": challenge.ID}, 200, &confirmation)
	if confirmation.State != "connected" {
		t.Fatal("missing authorization")
	}
	create := gin.H{"name": "云端漫画", "folderId": "92", "folderName": "漫画"}
	f.request("POST", admin+"libraries", create, 400, nil)
	f.request("GET", admin+"folders?cid=0", nil, 200, nil)
	var lib struct{ ID string }
	f.request("POST", admin+"libraries", create, 201, &lib)
	f.request("POST", admin+"libraries", create, 409, nil)
	if !store.IsDrive115Library(lib.ID) || fake.lists.Load() != 1 {
		t.Fatal("creation scanned the provider")
	}
	syncURL := admin + "libraries/" + lib.ID + "/sync"
	viewer.request("POST", syncURL, nil, 403, nil)
	var progress service.Drive115Progress
	f.request("POST", syncURL, nil, 202, &progress)
	deadline := time.After(20 * time.Second)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for progress.Running {
		select {
		case <-deadline:
			s.Stop(lib.ID)
			t.Fatal("manual sync timed out")
		case <-tick.C:
			f.request("GET", syncURL, nil, 200, &progress)
		}
	}
	if !progress.Complete || progress.Added != 1 || fake.lists.Load() != 2 {
		t.Fatalf("sync: %+v", progress)
	}
	query := "?pageSize=12&libraryIds=" + lib.ID
	work := fetchSingleWorkForTest(t, f.r, f.cookie, query)
	id := work.Units[0].ComicID
	bookURL := "comics/" + id
	viewer.request("GET", bookURL+"/pages", nil, 403, nil)
	if !progress.Complete || progress.Prepared != 1 || progress.Failed != 0 || len(work.Units) != 2 || work.PageCount != 4 {
		t.Fatalf("unopened book did not get chapter boundaries: %+v %+v", progress, work.Units)
	}
	f.request("GET", bookURL+"/thumbnail", nil, 200, nil)
	if progress.ChapterCovers != 2 || work.Units[0].CoverURL == work.Units[1].CoverURL {
		t.Fatalf("missing per-chapter images: %+v", work.Units)
	}
	first := f.request("GET", strings.TrimPrefix(work.Units[0].CoverURL, "/api/"), nil, 200, nil)
	second := f.request("GET", strings.TrimPrefix(work.Units[1].CoverURL, "/api/"), nil, 200, nil)
	if bytes.Equal(first.Body.Bytes(), second.Body.Bytes()) || !strings.Contains(second.Header().Get("Cache-Control"), "private") {
		t.Fatal("chapter covers must be distinct and private")
	}
	viewer.request("GET", bookURL+"/thumbnail?chapter=2", nil, 403, nil)
	f.request("GET", bookURL+"/thumbnail?chapter=3", nil, 404, nil)
	f.request("GET", bookURL+"/thumbnail?chapter=-1", nil, 400, nil)
	f.request("GET", bookURL+"/location", nil, 200, nil)
	f.request("GET", admin+"status", nil, 200, nil)
	viewer.request("POST", admin+"libraries/"+lib.ID+"/prepare", nil, 403, nil)
	var hint struct {
		Active bool
		Covers map[string]string
	}
	viewer.request("POST", "drive115/visible", gin.H{"ids": []string{id}}, 200, &hint)
	if hint.Active || len(hint.Covers) != 0 {
		t.Fatal("private library information leaked to another reader")
	}
	f.request("POST", "drive115/visible", gin.H{"ids": []string{id}}, 200, &hint)
	if hint.Active || !strings.Contains(hint.Covers[id], "?v=") || fake.links.Load() != 1 || fake.transfers.Load() != 1 {
		t.Fatal("expected a single preparation transfer and local thumbnail")
	}
	var list struct{ TotalPages int }
	f.request("GET", bookURL+"/pages", nil, 200, &list)
	var compact struct {
		ComicID, LibraryID string
		TotalPages         int
		Compact            bool
		Pages              []any
	}
	viewer.request("GET", bookURL+"/pages?compact=1", nil, 403, nil)
	f.request("GET", bookURL+"/pages?compact=1", nil, 200, &compact)
	if !compact.Compact || compact.TotalPages != list.TotalPages || compact.ComicID != id || compact.LibraryID != lib.ID || compact.Pages != nil {
		t.Fatalf("unexpected compact reader response: %+v", compact)
	}
	work = fetchSingleWorkForTest(t, f.r, f.cookie, query)
	if list.TotalPages != 4 || len(work.Units) != 2 || work.Units[1].StartPage != 2 {
		t.Fatalf("cold layout: %+v", work)
	}
	f.request("GET", bookURL+"/page/0", nil, 200, nil)
	cover := f.request("GET", bookURL+"/thumbnail", nil, 200, nil)
	if !strings.HasPrefix(cover.Header().Get("Content-Type"), "image/") {
		t.Fatal("local cover unavailable")
	}
	f.request("GET", "opds/public-cover/"+id, nil, 404, nil)
	f.request("GET", "opds/public-work-cover/"+work.ID, nil, 404, nil)
	if err := store.SetUserLibraryAccess("drive-viewer", []store.LibraryAccessReq{{LibraryID: lib.ID, CanView: true}}); err != nil {
		t.Fatal(err)
	}
	viewer.request("GET", bookURL+"/download", nil, 403, nil)
	viewer.request("POST", bookURL+"/drive-cover", nil, 403, nil)
	viewer.request("GET", bookURL+"/page/0", nil, 200, nil)
	chapter := upstreamUnitID(work, work.Units[1])
	viewer.android("GET", "comics/"+chapter+"/download", nil, 403, nil)
	var series androidSeries
	f.android("GET", "series/"+work.ID, nil, 200, &series)
	if len(series.Unsectioned) != 2 || series.Unsectioned[1].Comic.ID != chapter {
		t.Fatalf("missing 115 series: %+v", series)
	}
	android := f.android("GET", "comics/"+chapter+"/page/0", nil, 200, nil)
	web := f.request("GET", bookURL+"/page/2", nil, 200, nil)
	if !bytes.Equal(android.Body.Bytes(), web.Body.Bytes()) || web.Body.Len() == 0 {
		t.Fatal("chapter page mismatch")
	}
	f.android("PUT", "comics/"+chapter+"/progress", gin.H{"page": 0}, 200, nil)
	var resumed service.Work
	f.request("GET", "works/"+work.ID, nil, 200, &resumed)
	if resumed.ContinuePage != 2 || resumed.ContinueUnitID != work.Units[1].ID {
		t.Fatal("web resume lost 115 unit")
	}
	f.read(work.ID, work.Units[1], 3)
	var item upstreamComic
	f.android("GET", "comics/"+chapter, nil, 200, &item)
	if item.LastReadPage != 1 {
		t.Fatal("android resume lost 115 unit")
	}
	if stored := f.request("GET", bookURL+"/download", nil, 200, nil); !bytes.Equal(stored.Body.Bytes(), fake.archive) {
		t.Fatal("source bytes changed")
	}
	prefs := filepath.Join(root, "metadata-sources.json")
	if err := os.WriteFile(prefs, []byte(`{"global":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	f.request("POST", "admin/storage/cache/clear", gin.H{"target": "other"}, 200, nil)
	f.request("POST", "cache", gin.H{"action": "clear-all"}, 200, nil)
	if b, err := os.ReadFile(prefs); err != nil || string(b) != `{"global":[]}` {
		t.Fatal("cache clear lost metadata source preferences")
	}
	if _, err := os.Stat(filepath.Join(private, "drive115.json")); err != nil {
		t.Fatal("cache clear lost account")
	}
	s.Client = drive115.NewWithTransport(private, fake)
	s.Cache = drive115.NewCacheWithTransport(root, 8<<20, fake)
	f.request("GET", bookURL+"/page/2", nil, 200, nil)
	if fake.lists.Load() != 2 || fake.transfers.Load() != 1 || fake.links.Load() != 1 {
		t.Fatalf("unexpected remote requests: lists=%d transfers=%d links=%d", fake.lists.Load(), fake.transfers.Load(), fake.links.Load())
	}
	status := f.request("GET", admin+"status", nil, 200, nil)
	if !json.Valid(status.Body.Bytes()) || strings.Contains(status.Body.String(), "offline-") {
		t.Fatal("unexpected private data in status")
	}
	f.request("DELETE", admin+"authorization", nil, 204, nil)
	f.request("POST", syncURL, nil, 409, nil)
	f.request("GET", bookURL+"/page/2", nil, 404, nil)
	f.request("DELETE", "admin/libraries/"+lib.ID, nil, 200, nil)
	if libs, err := store.Drive115Libraries(); err != nil || len(libs) != 0 {
		t.Fatalf("cloud index was not removed: %+v %v", libs, err)
	}
}
