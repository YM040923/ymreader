package handler

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestNovelSearchRoute(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	registerAndLogin(t, r)
	token := createWorkTestUserSession(t, "search-reader", "search-session")
	root := t.TempDir()
	lib := &model.Library{ID: "search-lib", Name: "Search", Type: "novel", RootPath: root, Enabled: true, DefaultAccess: "private"}
	if err := store.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"book.txt":    "@甲\n江南 ABC\n@乙\n只见江南\n@丙\nabc江南江南\n@丁\n尾声",
		"book.html":   `<body><script>secret</script><p title="secret">甲乙<b>江</b>南&amp;abc</p></body>`,
		"book.epub":   "",
		"broken.epub": "invalid",
		"comic.epub":  "invalid",
		"comic.pdf":   "invalid",
	} {
		kind := "novel"
		if strings.HasPrefix(name, "comic") {
			kind = "comic"
		}
		if _, err := store.DB().Exec(`INSERT INTO "Comic" ("id", "filename", "title", "libraryId", "type") VALUES (?, ?, ?, ?, ?)`, name, name, name, lib.ID, kind); err != nil {
			t.Fatal(err)
		}
		fp := filepath.Join(root, name)
		if name == "book.epub" {
			writeMinimalEpub(t, fp)
		} else if err := os.WriteFile(fp, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { service.InvalidateContentFileCaches(name, fp) })
	}
	const path = "/api/comics/book.txt/search"
	if w := performRequest(r, http.MethodGet, path+"?q=abc", nil); w.Code != 401 {
		t.Fatalf("anonymous status = %d", w.Code)
	}
	if w := performAuthedRequest(r, http.MethodGet, path+"?limit=bad", nil, token); w.Code != 403 {
		t.Fatalf("access must precede validation: %d %s", w.Code, w.Body)
	}
	if err := store.SetUserLibraryAccess("search-reader", []store.LibraryAccessReq{{LibraryID: lib.ID, CanView: true}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, query string
		status      int
	}{
		{"book.txt", "q=++", 400},
		{"book.txt", "q=x&limit=-1", 400},
		{"book.txt", "q=" + strings.Repeat("x", 129), 400},
		{"book.txt", "q=" + strings.Repeat("x", 4097), 414},
		{"comic.pdf", "q=x", 400},
		{"comic.epub", "q=x", 400},
		{"broken.epub", "q=x", 422},
	} {
		w := performAuthedRequest(r, http.MethodGet, "/api/comics/"+tc.name+"/search?"+tc.query, nil, token)
		var body struct{ Error string }
		if w.Code != tc.status || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Error == "" || strings.Contains(body.Error, root) || strings.Contains(body.Error, tc.name) {
			t.Fatalf("%s: status=%d response=%s", tc.name, w.Code, w.Body)
		}
	}
	search := func(name, q string) service.NovelSearchResult {
		t.Helper()
		w := performAuthedRequest(r, http.MethodGet, "/api/comics/"+name+"/search?q="+url.QueryEscape(q)+"&limit=2", nil, token)
		var got service.NovelSearchResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Items == nil || got.FailedChapters != 0 || got.ScannedChapters != got.TotalChapters {
			t.Fatalf("%s: status=%d response=%s", name, w.Code, w.Body)
		}
		return got
	}
	if got := search("book.txt", "江南"); got.TotalChapters != 1 || len(got.Items) != 1 || got.Items[0].MatchCount != 4 {
		t.Fatalf("automatic TXT: %+v", got)
	}
	rule, err := store.CreateNovelChapterRule("搜索分章", `^@.`)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetComicChapterRuleSelection("book.txt", rule.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.InvalidateConfiguredTxtCache("book.txt") })
	if got := search("book.txt", "AbC 江南 abc"); got.TotalChapters != 4 || got.Truncated || len(got.Items) != 2 || got.Items[0].ChapterIndex != 0 || got.Items[1].ChapterIndex != 2 || got.Items[1].ChapterTitle != "@丙" || got.Items[1].MatchCount != 3 {
		t.Fatalf("configured TXT: %+v", got)
	}
	if got := search("book.txt", "江南"); !got.Truncated || len(got.Items) != 2 || got.Items[1].ChapterIndex != 1 || got.ScannedChapters != 4 {
		t.Fatalf("truncated: %+v", got)
	}
	if got := search("book.txt", "未命中"); got.Truncated || len(got.Items) != 0 || got.ScannedChapters != 4 {
		t.Fatalf("no matches: %+v", got)
	}
	if got := search("book.html", "江南"); len(got.Items) != 1 || got.Items[0].PositionRatio != 0.25 || got.Items[0].MatchText != "甲乙江南&abc" {
		t.Fatalf("HTML: %+v", got)
	}
	if got := search("book.html", "secret"); len(got.Items) != 0 {
		t.Fatalf("matched markup: %+v", got)
	}
	if got := search("book.epub", "CONTENT"); len(got.Items) != 1 || got.Items[0].ChapterTitle != "Chapter 1" || strings.Contains(got.Items[0].MatchText, "<") {
		t.Fatalf("EPUB: %+v", got)
	}
}
