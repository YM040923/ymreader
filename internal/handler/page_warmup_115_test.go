package handler

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/drive115"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// No provider implementation: the warmup contract can be exercised entirely
// with a cached revision and a synthetic account.
type warmupAccount struct{ *drive115.Client }

func (warmupAccount) Account() (drive115.Account, bool) {
	return drive115.Account{ID: "121"}, true
}

func TestDrive115WarmupRequiresIntentAndLiveLease(t *testing.T) {
	f := newShelfFixture(t)
	service.Drive115().Client = warmupAccount{}
	lib, err := store.CreateDrive115Library("121", "92", "fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	const id = "c115_warmup"
	const route = "comics/" + id + "/warmup"
	createOPDSHandlerComic(t, id, "fixture.cbz", "comic", lib)
	f.exec(`INSERT INTO Drive115File(comicId,libraryId,remoteId,pickCode,sha1,stamp,revision,pages)
		VALUES(?,?,'94','','',23,'v1','["0.png","1.png"]')`, id, lib)
	dir := filepath.Join(config.GetPagesCacheDir(), id, "reader", "v1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1.png"), []byte("cached"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(count int, intent, active bool, ready int) {
		t.Helper()
		body := map[string]any{"startPage": 1, "sessionId": "tab", "count": count, "drive115": intent}
		var result struct {
			SessionActive bool
			Ready         int
		}
		f.request("POST", route, body, 200, &result)
		if result.SessionActive != active || result.Ready != ready {
			t.Fatalf("%v: active=%v ready=%d", body, result.SessionActive, result.Ready)
		}
	}
	image := map[string]any{"startPage": 1, "sessionId": "tab", "count": 1, "drive115": true, "image": true}
	f.request("POST", route, image, 204, nil)
	check(1, true, false, 0)
	check(-1, false, true, 0)
	response := f.request("POST", route, image, 200, nil)
	if response.Body.String() != "cached" || response.Header().Get("Content-Type") != "image/png" || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("did not receive the cached original in the warmup response")
	}
	check(0, true, true, 0)
	check(8, false, true, 0)
	check(8, true, true, 1)
	viewer := f
	viewer.cookie = createWorkTestUserSession(t, "warmup-viewer", "offline-reader")
	viewer.request("POST", route, image, 403, nil)
	viewer.request("POST", route, map[string]any{"drive115": true, "sessionId": "tab", "count": 1}, 403, nil)
	f.request("POST", route+"-done", map[string]any{"sessionId": "tab"}, 200, nil)
	check(1, true, false, 0)
	check(-1, false, false, 0)
}
