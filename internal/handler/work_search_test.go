package handler

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestWorkSearchUsesPhysicalLabelsAndLogicalCompletion(t *testing.T) {
	f := newShelfFixture(t)
	work := f.books("山海手记/第一卷.cbz", "山海手记/第一卷.zip")[0]
	if len(work.Units) != 1 || len(work.Units[0].Editions) != 2 {
		t.Fatalf("expected one logical volume: %+v", work)
	}
	f.read(work.ID, work.Units[0], 11)
	f.exec(`UPDATE LogicalWork SET author='Lin' WHERE id=?`, work.ID)
	search := func(term, state string) []service.Work {
		return fetchWorksForTest(t, f.r, f.cookie, "?libraryIds=books&search="+url.QueryEscape(term)+"&readingStatus="+state)
	}
	found := search("海手　LIN  zip", "finished")
	if len(found) != 1 || found[0].CompletedItemCount != 1 || found[0].PageCount != 12 || len(found[0].Units) != 1 {
		t.Fatalf("unexpected finished results: %+v", found)
	}
	if len(search("山", "reading")) != 0 || len(search("手记 不存在", "")) != 0 {
		t.Fatal("mismatched status or keyword returned a result")
	}
	f.exec(`UPDATE LogicalWork SET author='Ming' WHERE id=?`, work.ID)
	if len(search("Lin", "")) != 0 || len(search("miNG", "finished")) != 1 {
		t.Fatal("stale work search index after edit")
	}
}

func TestKomgaEditionListingAndOldLinks(t *testing.T) {
	f := newShelfFixture(t)
	work := f.books("山海/第一卷.cbz", "山海/第一卷.zip", "山海/第二卷.cbz")[0]
	user, token := createOPDSTestUserAndKey(t, "edition-reader", "edition-reader")
	if err := store.SetUserLibraryAccess(user.ID, []store.LibraryAccessReq{{LibraryID: "books", CanView: true, CanDownload: true}}); err != nil {
		t.Fatal(err)
	}
	get := func(path string, out any) {
		t.Helper()
		w := komgaRequest(t, f.r, http.MethodGet, "/api/v1/"+path, user.Username, token)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	var page struct{ Content []komgaBook }
	get("series/"+work.ID+"/books?unpaged=true", &page)
	if len(page.Content) != 2 || page.Content[0].SizeBytes != 512 {
		t.Fatalf("unexpected Komga books: %+v", page)
	}
	for _, alt := range work.Units[0].Editions {
		var item komgaBook
		get("books/"+alt.ID, &item)
		if item.ID != alt.ID || item.Number != 1 || item.SeriesID != work.ID {
			t.Fatalf("old link did not resolve the correct file: %+v", item)
		}
	}
}

func TestReaderPersonalGoalsAndProfile(t *testing.T) {
	f := newShelfFixture(t)
	admin := f.cookie
	f.cookie = createWorkTestUserSession(t, "personal-reader", "personal-session")
	f.request("PUT", "auth/users", gin.H{"action": "updateProfile", "nickname": "测试读者"}, 200, nil)
	var me struct { User struct{ Nickname string } }
	f.request("GET", "auth/me", nil, 200, &me)
	if me.User.Nickname != "测试读者" {
		t.Fatalf("profile not updated: %+v", me)
	}
	for _, kind := range []string{"daily", "weekly"} {
		f.request("POST", "goals", gin.H{"goalType": kind, "targetMins": 15}, 200, nil)
	}
	var goals []store.ReadingGoalProgress
	f.request("GET", "goals", nil, 200, &goals)
	if len(goals) != 2 {
		t.Fatalf("missing personal goals: %+v", goals)
	}
	f.cookie = admin
	f.request("GET", "goals", nil, 200, &goals)
	if len(goals) != 0 {
		t.Fatalf("other reader saw goals: %+v", goals)
	}
	f.cookie = "personal-session"
	f.request("DELETE", "goals/daily", nil, 200, nil)
	f.request("DELETE", "goals?goalType=weekly", nil, 200, nil)
	f.request("GET", "goals", nil, 200, &goals)
	if len(goals) != 0 {
		t.Fatalf("goals not removed: %+v", goals)
	}
}
