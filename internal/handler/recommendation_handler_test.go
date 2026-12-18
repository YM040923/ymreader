package handler

import (
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/middleware"
	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func recommendationList(t *testing.T, f shelfFixture, query string) []service.ScoredComic {
	t.Helper()
	var body struct {
		Items []service.ScoredComic `json:"recommendations"`
	}
	response := f.request("GET", "recommendations?"+query, nil, 200, &body)
	if response.Header().Get("Cache-Control") != "private, no-store" || body.Items == nil {
		t.Fatalf("expected a private, non-null list: %s", response.Body.String())
	}
	return body.Items
}

func TestRecommendationWorkViewAndFiles(t *testing.T) {
	f := newShelfFixture(t)
	works := f.books("山海/第001话.cbz", "山海/第002话.cbz", "独立.cbz")
	if len(works) != 2 {
		t.Fatalf("expected a series and a standalone work, got %d", len(works))
	}
	createOPDSHandlerLibrary(t, "novels", "novel", true)
	createOPDSHandlerComic(t, "story", "story.pdf", "novel", "novels")
	createOPDSHandlerLibrary(t, "disabled", "comic", false)
	createOPDSHandlerComic(t, "hidden", "hidden.cbz", "comic", "disabled")

	for _, query := range []string{"limit=30", "view=files&limit=30"} {
		files := recommendationList(t, f, query)
		if len(files) != 4 {
			t.Fatalf("legacy files: %+v", files)
		}
		for _, item := range files {
			if item.WorkID != "" || item.ID == "hidden" || item.Filename == "" {
				t.Fatalf("unexpected file identity: %+v", item)
			}
		}
	}
	first := recommendationList(t, f, "view=work&contentType=comic&limit=1&seed=7")
	if len(first) != 1 || first[0].WorkID == "" || first[0].ID == first[0].WorkID {
		t.Fatalf("missing physical or logical identity: %+v", first)
	}
	next := recommendationList(t, f, "view=work&contentType=comic&limit=1&seed=7&previousIds=missing,"+first[0].WorkID+"&previousIds="+first[0].ID)
	if len(next) != 1 || first[0].WorkID == next[0].WorkID {
		t.Fatalf("prior ids not honored: first=%+v next=%+v", first, next)
	}
	var merged struct {
		WorkID string `json:"workId"`
	}
	f.request("POST", "works/merge", gin.H{"workIds": []string{works[0].ID, works[1].ID}, "title": "合订本"}, 200, &merged)
	f.exec(`UPDATE LogicalWork SET author='新作者', genre='冒险', coverAspectRatio=0.72 WHERE id=?`, merged.WorkID)
	if err := store.ReplaceLogicalWorkTags(merged.WorkID, []string{"山水"}); err != nil {
		t.Fatal(err)
	}
	mixed := recommendationList(t, f, "view=work&limit=30")
	if len(mixed) != 2 {
		t.Fatalf("stale or duplicate works after merge: %+v", mixed)
	}
	comics := recommendationList(t, f, "view=work&contentType=comic")
	if len(comics) != 1 || comics[0].WorkID != merged.WorkID || comics[0].Title != "合订本" ||
		comics[0].Author != "新作者" || comics[0].Genre != "冒险" || len(comics[0].Tags) != 1 || comics[0].Tags[0].Name != "山水" {
		t.Fatalf("manual metadata missing: %+v", comics)
	}
	novels := recommendationList(t, f, "view=work&contentType=novel")
	if len(novels) != 1 || novels[0].ID != "story" || novels[0].WorkID != "" || novels[0].Type != "novel" || novels[0].Filename != "story.pdf" {
		t.Fatalf("novel lost its file identity: %+v", novels)
	}
}

func TestRecommendationScopeAndUserIsolation(t *testing.T) {
	f := newShelfFixture(t)
	f.books("已读.cbz", "未读.cbz")
	createOPDSHandlerLibrary(t, "novels", "novel", true)
	createOPDSHandlerComic(t, "story", "story.epub", "novel", "novels")
	createOPDSHandlerLibrary(t, "private", "comic", true)
	createOPDSHandlerComic(t, "secret", "private.cbz", "comic", "private")
	f.cookie = createWorkTestUserSession(t, "reader", "reader-session")
	if got := recommendationList(t, f, "view=work"); len(got) != 0 {
		t.Fatalf("empty access scope returned %+v", got)
	}
	if err := store.SetUserLibraryAccess("reader", []store.LibraryAccessReq{{LibraryID: "books", CanView: true}, {LibraryID: "novels", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE Comic SET pageCount=100, lastReadPage=99, isFavorite=1 WHERE id='book1'`)
	f.exec(`INSERT INTO UserComicState(userId, comicId, readingStatus, isFavorite) VALUES
		('reader', 'book0', 'finished', 1), ('reader', 'story', 'finished', 0)`)
	for _, view := range []string{"work", "files"} {
		got := recommendationList(t, f, "view="+view+"&libraryIds=private,books,novels&excludeRead=true")
		if len(got) != 1 || got[0].ID != "book1" {
			t.Fatalf("%s: wrong scope or reader progress: %+v", view, got)
		}
		if got := recommendationList(t, f, "view="+view+"&libraryId=private"); len(got) != 0 {
			t.Fatalf("%s: inaccessible scope returned %+v", view, got)
		}
	}
	f.cookie = createWorkTestUserSession(t, "other", "other-session")
	if err := store.SetUserLibraryAccess("other", []store.LibraryAccessReq{{LibraryID: "books", CanView: true}, {LibraryID: "novels", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	if got := recommendationList(t, f, "view=work&excludeRead=1"); len(got) != 3 {
		t.Fatalf("another user's history affected recommendations: %+v", got)
	}
}

func TestRecommendationReasonAccessAndMapping(t *testing.T) {
	f := newShelfFixture(t)
	f.books("山海/第001话.cbz", "山海/第002话.cbz", "独立.cbz")
	createOPDSHandlerLibrary(t, "hidden", "novel", true)
	createOPDSHandlerComic(t, "secret", "secret.epub", "novel", "hidden")
	f.cookie = createWorkTestUserSession(t, "reader", "reader-session")
	if err := store.SetUserLibraryAccess("reader", []store.LibraryAccessReq{{LibraryID: "books", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE Comic SET isFavorite=1 WHERE id='secret'`)
	f.exec(`INSERT INTO UserComicState(userId, comicId, isFavorite) VALUES ('reader', 'book0', 1), ('reader', 'secret', 1)`)
	cards := recommendationList(t, f, "view=work")
	if len(cards) != 2 {
		t.Fatalf("unexpected cards: %+v", cards)
	}
	// Exercise the same pre-provider guard without configuring or calling AI.
	prepare := func(inputs []recommendationReasonInput, wantStatus int) ([]service.RecommendationItem, []string) {
		t.Helper()
		response := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(response)
		c.Request = httptest.NewRequest("POST", "/api/recommendations/ai-reasons", nil)
		c.Set(middleware.ContextKeyUser, &model.AuthUser{ID: "reader", Role: "user", AiEnabled: true})
		items, favorites, ok := recommendationReasonItems(c, inputs)
		if ok != (wantStatus == 200) || response.Code != wantStatus {
			t.Fatalf("expected %d, got %d (ok=%t): %s", wantStatus, response.Code, ok, response.Body.String())
		}
		return items, favorites
	}
	inputs := []recommendationReasonInput{{ID: cards[0].ID, WorkID: cards[0].WorkID}, {ID: cards[1].ID, WorkID: cards[1].WorkID}}
	items, favorites := prepare(inputs, 200)
	if len(items) != 2 || items[0].Title != cards[0].Title || items[1].Title != cards[1].Title || !reflect.DeepEqual(favorites, []string{"山海"}) {
		t.Fatalf("bad metadata or private favorites: %+v %v", items, favorites)
	}
	got := recommendationReasonMap(inputs, map[string]string{items[1].ID: " second ", items[0].ID: "first", "unknown": "extra"})
	if !reflect.DeepEqual(got, map[string]string{cards[0].ID: "first", cards[1].ID: "second"}) {
		t.Fatalf("reasons assigned to the wrong card: %+v", got)
	}
	prepare([]recommendationReasonInput{{ID: cards[0].ID}}, 200) // legacy physical request
	prepare([]recommendationReasonInput{{ID: cards[0].WorkID}}, 403)
	prepare([]recommendationReasonInput{inputs[0], {ID: "secret"}}, 403)
	prepare([]recommendationReasonInput{{ID: cards[1].ID, WorkID: cards[0].WorkID}}, 409)
	prepare([]recommendationReasonInput{inputs[0], inputs[0]}, 400)
}
