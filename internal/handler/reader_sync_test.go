package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func readerSyncFixture(t *testing.T) (func(string, string, string, any, int) map[string]any, string, string) {
	t.Helper()
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	admin := registerAndLogin(t, r)
	reader := createWorkTestUserSession(t, "other-reader", "other-session")
	createWorkTestLibrary(t, "private-books", "Private", "private")
	createWorkTestLibrary(t, "public-books", "Public", "public")
	for _, lib := range []string{"private-books", "public-books"} {
		if _, err := store.DB().Exec(`INSERT INTO Comic (id,libraryId,title,filename,type,pageCount) VALUES(?,?,'小说',?,'novel',10)`, lib, lib, lib+".txt"); err != nil {
			t.Fatal(err)
		}
	}
	return func(cookie, method, path string, body any, status int) map[string]any {
		t.Helper()
		res := performAuthedRequest(r, method, "/api/"+path, body, cookie)
		if res.Code != status {
			t.Fatalf("%s %s: %d want %d: %s", method, path, res.Code, status, res.Body.String())
		}
		var result map[string]any
		if status == http.StatusOK {
			if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}, admin, reader
}

func TestReaderSyncIsolationAndImport(t *testing.T) {
	request, admin, reader := readerSyncFixture(t)
	const path = "reading/public-books/marks?kind=novel"
	request("", "GET", path, nil, 401)
	request(reader, "GET", "reading/private-books/marks?kind=novel", nil, 403)
	request(reader, "POST", "reading/private-books/marks?kind=novel", map[string]any{}, 403)
	request(admin, "GET", path+"&account=other-reader", nil, 403)
	request(reader, "GET", "reading/public-books/marks?kind=other", nil, 400)
	mark := map[string]any{"id": "chapter-1", "chapterIndex": 0, "chapterTitle": "第一章", "timestamp": 100, "updatedAt": 104, "positionRatio": 0.35, "note": "新笔记"}
	write := func(importOnly bool) {
		t.Helper()
		request(admin, "POST", path, map[string]any{"items": []any{mark}, "importOnly": importOnly}, 200)
	}
	write(false)
	mark["note"], mark["updatedAt"] = "较旧的笔记", 102
	write(false)
	mark["updatedAt"] = 200
	write(true)
	items := request(admin, "GET", path, nil, 200)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["note"] != "新笔记" {
		t.Fatalf("old note won: %v", items)
	}
	if len(request(reader, "GET", path, nil, 200)["items"].([]any)) != 0 {
		t.Fatal("other account saw annotations")
	}
	request(admin, "POST", path, map[string]any{"deleted": []any{map[string]any{"id": "chapter-1", "updatedAt": 105}}}, 200)
	write(true)
	mark["updatedAt"] = 103
	write(false)
	if items := request(admin, "GET", path, nil, 200)["items"].([]any); len(items) != 0 {
		t.Fatalf("deleted mark returned: %v", items)
	}
	request(admin, "POST", path, map[string]any{"items": []any{mark, map[string]any{"id": "bad"}}}, 400)
	const highlight = "reading/public-books/marks?kind=highlight"
	request(reader, "POST", highlight, map[string]any{"items": []any{map[string]any{"id": "h1", "timestamp": 1, "text": "划线内容", "chapterIndex": 0, "note": "注释"}}}, 200)
	if len(request(reader, "GET", highlight, nil, 200)["items"].([]any)) != 1 {
		t.Fatal("missing highlight")
	}
}

func TestReaderSyncPageBookmarksAndPagination(t *testing.T) {
	request, admin, _ := readerSyncFixture(t)
	createWorkTestComics(t, "public-books", []workTestComic{{ID: "comic", Title: "漫画", Path: "漫画.cbz"}})
	const path = "reading/comic/marks?kind=comic"
	var items []any
	for i := 0; i < 101; i++ {
		items = append(items, map[string]any{"id": fmt.Sprintf("page:%d", i), "pageIndex": i, "timestamp": 100 + i})
	}
	request(admin, "POST", path, map[string]any{"items": items}, 400)
	request(admin, "POST", path, map[string]any{"items": items[:100]}, 200)
	request(admin, "POST", path, map[string]any{"items": items[99:]}, 200)
	first := request(admin, "GET", path, nil, 200)
	second := request(admin, "GET", path+"&after="+url.QueryEscape(first["next"].(string)), nil, 200)
	if len(first["items"].([]any)) != 100 || len(second["items"].([]any)) != 1 || second["next"] != "" {
		t.Fatal("missing or duplicate bookmarks")
	}
}

func TestReaderSyncPreferenceLayers(t *testing.T) {
	request, admin, reader := readerSyncFixture(t)
	const root = "reading/preferences?kind=comic&scope="
	request(reader, "GET", root+"library:private-books", nil, 403)
	request(reader, "GET", root+"comic:private-books", nil, 403)
	request(reader, "PUT", root+"work:unavailable", map[string]any{}, 403)
	request(reader, "GET", root+"invalid", nil, 400)
	request(reader, "PUT", root+"global", map[string]any{"values": map[string]any{"webMode": "double", "fitMode": "width"}}, 200)
	result := request(reader, "PUT", root+"global", map[string]any{"values": map[string]any{"appMode": "single", "doubleCoverAlone": true}}, 200)
	values := result["values"].(map[string]any)
	if values["webMode"] != "double" || values["appMode"] != "single" || values["doubleCoverAlone"] != true || values["fitMode"] != "width" {
		t.Fatalf("lost unrelated changes: %v", values)
	}
	request(reader, "PUT", root+"comic:public-books", map[string]any{"values": map[string]any{"fitMode": "height"}}, 200)
	request(reader, "PUT", root+"comic:public-books", map[string]any{"reset": true}, 200)
	request(reader, "PUT", root+"comic:public-books", map[string]any{"importOnly": true, "values": map[string]any{"fitMode": "width"}}, 200)
	for _, tc := range []struct{ user, scope string }{{reader, "comic:public-books"}, {admin, "global"}} {
		if got := request(tc.user, "GET", root+tc.scope, nil, 200)["values"].(map[string]any); len(got) != 0 {
			t.Fatalf("reset or account isolation failed: %v", got)
		}
	}
}

func TestReaderSyncChapterPosition(t *testing.T) {
	request, admin, reader := readerSyncFixture(t)
	const path = "reading/public-books/activity"
	activity := func(seq, page int, ratio any, enabled bool, status int) {
		t.Helper()
		request(admin, "POST", path, map[string]any{"clientSessionId": "session", "sequence": seq, "page": page, "totalPages": 10, "positionRatio": ratio, "trackProgress": enabled}, status)
	}
	check := func(user string, page int, ratio any) {
		t.Helper()
		detail := request(user, "GET", "comics/public-books", nil, 200)
		if detail["lastReadPage"] != float64(page) || detail["positionRatio"] != ratio {
			t.Fatalf("cursor: %v, %v", detail["lastReadPage"], detail["positionRatio"])
		}
	}
	activity(1, 1, 0.45, true, 200)
	activity(3, 3, 0.72, true, 200)
	activity(2, 1, 0.1, true, 200)
	activity(4, 4, 0.2, false, 200)
	activity(5, 4, 1.2, true, 400)
	check(admin, 3, 0.72)
	check(reader, 0, nil)
	activity(5, 3, nil, true, 200)
	check(admin, 3, 0.72)
	activity(6, 4, nil, true, 200)
	check(admin, 4, nil)
	activity(7, 4, 0, true, 200)
	check(admin, 4, float64(0))
	request(admin, "DELETE", "history", map[string]any{"comicIds": []string{"public-books"}}, 200)
	check(admin, 0, nil)
}
