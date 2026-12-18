package service

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Both adapters run against in-memory responses, without changing the default transport.
type metadataFixtureTransport func(*http.Request) (int, string)

func (f metadataFixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	status, body := f(req)
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestKitsuOnePieceIncludes(t *testing.T) {
	// Reduced public /manga/38?include=genres,staff.person in a search envelope.
	const page = `{"data":[{"type":"manga","id":"38","attributes":{
		"canonicalTitle":"One Piece","titles":{"en":"One Piece","ja_jp":"ONE PIECE"},
		"abbreviatedTitles":["ワンピース","海賊王","海贼王","航海王"," 海贼王 ",""],
		"startDate":"1997-07-22","subtype":"manga","synopsis":"summary","serialization":"Weekly Shounen Jump",
		"posterImage":{"original":"original","large":"large"}},
		"relationships":{"genres":{"data":[{"type":"genres","id":"3"},{"type":"genres","id":"13"},
			{"type":"genres","id":"23"},{"type":"genres","id":"11"},{"type":"genres","id":"1"},
			{"type":"genres","id":"63"},{"type":"genres","id":"2"}]},
			"staff":{"data":[{"type":"mediaStaff","id":"112871"}]}}}],
		"included":[
			{"id":"952","type":"people","attributes":{"name":"Eiichiro Oda"}},
			{"id":"112871","type":"mediaStaff","attributes":{"role":"Story & Art"},
			 "relationships":{"media":{"links":{}},"person":{"data":{"type":"people","id":"952"}}}},
			{"id":"1","type":"genres","attributes":{"name":"Action"}},
			{"id":"2","type":"genres","attributes":{"name":"Adventure"}},
			{"id":"3","type":"genres","attributes":{"name":"Comedy"}},
			{"id":"13","type":"genres","attributes":{"name":"Sports"}},
			{"id":"23","type":"genres","attributes":{"name":"Super Power"}},
			{"id":"11","type":"genres","attributes":{"name":"Fantasy"}},
			{"id":"63","type":"genres","attributes":{"name":"Friendship"}}]}`
	calls := 0
	client := &http.Client{Transport: metadataFixtureTransport(func(r *http.Request) (int, string) {
		calls++
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Host != "kitsu.io" || r.URL.Path != "/api/edge/manga" || q.Get("filter[text]") != "海贼王" ||
			q.Get("include") != "genres,staff.person" || q.Get("page[limit]") != "10" || r.Header.Get("Accept") != "application/vnd.api+json" {
			t.Fatalf("unexpected Kitsu request: %s %s", r.Method, r.URL)
		}
		return 200, page
	})}
	got := searchKitsu(client, "海贼王", "zh-CN")
	if calls != 1 || len(got) != 1 {
		t.Fatalf("calls=%d results=%+v", calls, got)
	}
	m := got[0]
	if m.Title != "One Piece" || m.Author != "Eiichiro Oda" || m.Genre != "喜剧, 运动, 超能力, 奇幻, 动作, 友情, 冒险" ||
		m.Description != "summary" || m.Year == nil || *m.Year != 1997 || m.Publisher != "Weekly Shounen Jump" || m.CoverURL != "large" ||
		m.Source != "kitsu" || len(m.Aliases) != 6 || !slices.Contains(m.Aliases, "海贼王") || !slices.Contains(m.Aliases, "航海王") {
		t.Fatalf("missing fields: %+v", m)
	}
}

func TestKitsuOnlyLinkedMangaCreators(t *testing.T) {
	const page = `{"data":[
		{"type":"manga","id":"10","attributes":{"canonicalTitle":"First","description":"kept"},"relationships":{
			"genres":{"data":[{"type":"genres","id":"1"},{"type":"people","id":"2"},{"type":"genres","id":"404"}]},
			"staff":{"data":[{"type":"mediaStaff","id":"1"},{"type":"mediaStaff","id":"3"},{"type":"mediaStaff","id":"4"},
				{"type":"mediaStaff","id":"5"},{"type":"mediaStaff","id":"6"},{"type":"people","id":"2"}]}}},
		{"type":"manga","id":"20","attributes":{"canonicalTitle":"Second"},"relationships":{"staff":{"data":[
			{"type":"mediaStaff","id":"2"},{"type":"mediaStaff","id":"7"},{"type":"mediaStaff","id":"7"}]}}},
		{"type":"manga","id":"30","attributes":{"canonicalTitle":"Third","mangaType":"novel"},
		 "relationships":{"staff":{"data":[{"type":"mediaStaff","id":"7"}]}}},
		{"type":"anime","id":"40","attributes":{"canonicalTitle":"TV"}}],
		"included":[
		{"type":"mediaStaff","id":"1","attributes":{"role":"Editor"},"relationships":{"person":{"data":{"type":"people","id":"1"}}}},
		{"type":"mediaStaff","id":"2","attributes":{"role":"Story"},"relationships":{"person":{"data":{"type":"people","id":"1"}}}},
		{"type":"mediaStaff","id":"3","attributes":{"role":"Art"},"relationships":{"person":{"data":{"type":"people","id":"2"}},"media":{"data":{"type":"manga","id":"20"}}}},
		{"type":"mediaStaff","id":"4","attributes":{"role":"Story"},"relationships":{"person":{"data":{"type":"characters","id":"1"}}}},
		{"type":"mediaStaff","id":"5","attributes":{"role":"Art Director"},"relationships":{"person":{"data":{"type":"people","id":"2"}}}},
		{"type":"mediaStaff","id":"6","attributes":{"role":"Story"},"relationships":{"person":{"data":{"type":"people","id":"404"}}}},
		{"type":"mediaStaff","id":"7","attributes":{"role":"Art"},"relationships":{"person":{"data":{"type":"people","id":"2"}}}},
		{"type":"people","id":"1","attributes":{"name":"Writer"}},
		{"type":"people","id":"2","attributes":{"name":"Painter"}},
		{"type":"people","id":"3","attributes":{"name":"Unlinked"}},
		{"type":"people","id":"404","attributes":{"name":{}}},
		{"type":"genres","id":"1","attributes":{"name":"Action"}},
		{"type":"genres","id":"2","attributes":{"name":"Romance"}}]}`
	client := &http.Client{Transport: metadataFixtureTransport(func(*http.Request) (int, string) { return 200, page })}
	got := searchKitsu(client, "not an alias", "en")
	if len(got) != 3 || got[0].Author != "" || got[0].Genre != "Action" || got[0].Description != "kept" ||
		slices.Contains(got[0].Aliases, "not an alias") || got[1].Author != "Writer, Painter" || got[1].Genre != "" ||
		!got[2].otherMedium || got[2].Author != "" {
		t.Fatalf("wrong relationship or lost partial card: %+v", got)
	}
}
