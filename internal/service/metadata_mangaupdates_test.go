package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestMangaUpdatesKuboExactHitTitle(t *testing.T) {
	const query = "久保同学不放过我"
	// Even if the provider returns 25 authorless hits, only one is exact.
	var hits []string
	for i := 1; i <= 24; i++ {
		hits = append(hits, fmt.Sprintf(`{"record":{"series_id":%d,"title":"久保同学不放过我 番外 %d"}}`, i, i))
	}
	hits = append(hits, `{"hit_title":"久保同學不放過我","record":{
		"series_id":51423955001,"title":"Kubo-san wa Mob wo Yurusanai","type":"Manga","year":"2019",
		"description":"<b>search summary</b>","image":{"url":{"original":"search cover"}},"genres":[{"genre":"Comedy"}]}}`)
	calls := 0
	client := &http.Client{Transport: metadataFixtureTransport(func(r *http.Request) (int, string) {
		calls++
		if r.Method == "POST" && r.URL.String() == "https://api.mangaupdates.com/v1/series/search" {
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["search"] != query || body["stype"] != "title" ||
				body["perpage"] != float64(10) || body["per_page"] != nil || r.Header.Get("Content-Type") != "application/json" {
				t.Fatalf("wrong search request: %v", body)
			}
			return 200, `{"results":[` + strings.Join(hits, ",") + `]}`
		}
		if r.Method != "GET" || r.URL.String() != "https://api.mangaupdates.com/v1/series/51423955001" {
			t.Fatalf("unexpected detail request: %s %s", r.Method, r.URL)
		}
		return 200, `{"series_id":51423955001,"title":"Kubo-san wa Mob wo Yurusanai","type":"Manga",
			"associated":[{"title":"久保さんは僕を許さない"},{"title":"久保同學不放過我"},{"title":" "}],
			"related_series":[{"related_series_name":"A different work"}],
			"authors":[{"name":"YUKIMORI Nene","type":"Author"},{"name":"YUKIMORI Nene","type":"Artist"},
				{"name":"Editor","type":"Editor"},{"name":"No role"}],
			"publishers":[{"publisher_name":"VIZ","type":"English"},{"publisher_name":"Shueisha","type":"Original"}],
			"year":"2020","description":"detail summary","image":{"url":{"original":"detail cover"}},"genres":[{"genre":"Action"}]}`
	})}
	got := searchMangaUpdates(client, query, "zh-CN")
	if len(got) != 25 || calls != 2 || got[0].Author != "" {
		t.Fatalf("calls=%d results=%d", calls, len(got))
	}
	m := got[24]
	if m.Source != "mangaupdates" || m.Title != "Kubo-san wa Mob wo Yurusanai" || m.Author != "YUKIMORI Nene" ||
		m.Publisher != "Shueisha" || m.Year == nil || *m.Year != 2019 || m.Description != "search summary" ||
		m.Genre != "喜剧" || m.CoverURL != "search cover" || m.detailUnavailable ||
		!slices.Equal(m.Aliases, []string{m.Title, "久保同學不放過我", "久保さんは僕を許さない"}) {
		t.Fatalf("incorrect series merge: %+v", m)
	}
}

func TestMangaUpdatesDetailBudgetAndExistingCredits(t *testing.T) {
	const page = `{"results":[
		{"record":{"series_id":1,"title":"Other"},"hit_title":"久保"},
		{"record":{"series_id":2,"title":"久保","type":"Novel"}},
		{"record":{"series_id":3,"title":"久保","type":"Drama CD"}},
		{"record":{"series_id":4,"title":"久保","type":"Artbook"}},
		{"record":{"series_id":0,"title":"久保"}},
		{"record":{"series_id":5,"title":"久保","authors":[{"name":"Original","type":"Author"}]}},
		{"record":{"series_id":6,"title":"久保","authors":[{"name":"Unrelated","type":"Translator"}]}},
		{"record":{"series_id":6,"title":"久保"}},
		{"record":{"series_id":7,"title":"久保","type":"Manhwa"}},
		{"record":{"series_id":8,"title":"久保"}},
		{"record":{"series_id":6,"title":"久保 外传"}}]}`
	var paths []string
	client := &http.Client{Transport: metadataFixtureTransport(func(r *http.Request) (int, string) {
		if r.Method == "POST" {
			return 200, page
		}
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/v1/series/6" {
			return 200, `{"series_id":6,"authors":[{"name":"A","type":"Author"},{"name":"B","type":"Artist"}],
				"year":"2019","description":"<i>filled</i>","image":{"url":{"original":"cover"}},"genres":[{"genre":"Drama"}]}`
		}
		return 200, `{"series_id":7,"authors":[{"name":"C","type":"Author"}]}`
	})}
	got := searchMangaUpdates(client, "久保", "en")
	if !slices.Equal(paths, []string{"/v1/series/6", "/v1/series/7"}) || len(got) != 11 {
		t.Fatalf("detail selection: paths=%v results=%d", paths, len(got))
	}
	if !got[1].otherMedium || !got[2].otherMedium || !got[3].otherMedium || got[0].Author != "" || got[5].Author != "Original" ||
		got[6].Author != "A, B" || got[7].Author != "A, B" || got[8].Author != "C" || got[9].Author != "" || got[10].Author != "" ||
		got[6].Year == nil || *got[6].Year != 2019 || got[6].Description != "filled" || got[6].Genre != "Drama" || got[6].CoverURL != "cover" {
		t.Fatalf("incorrect credit reuse or detail fields: %+v", got)
	}
}

func TestMangaUpdatesUnusableDetailPreservesHit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		novel  bool
	}{
		{"refused", 403, `{}`, false},
		{"rate limit", 429, `{}`, false},
		{"invalid", 200, `{`, false},
		{"missing ID", 200, `{"authors":[{"type":"Author","name":"Wrong"}]}`, false},
		{"wrong ID", 200, `{"series_id":8,"title":"久保","authors":[{"type":"Author","name":"Wrong"}]}`, false},
		{"novel", 200, `{"series_id":7,"type":"Novel","authors":[{"type":"Author","name":"Wrong"}]}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: metadataFixtureTransport(func(r *http.Request) (int, string) {
				calls++
				if r.Method == "POST" {
					return 200, `{"results":[{"record":{"series_id":7,"title":"久保","description":"keep"},"hit_title":"Kubo"}]}`
				}
				return tc.status, tc.body
			})}
			got := searchMangaUpdates(client, "久保", "zh")
			if calls != 2 || len(got) != 1 || got[0].Author != "" || got[0].Description != "keep" || !slices.Contains(got[0].Aliases, "Kubo") ||
				got[0].otherMedium != tc.novel || got[0].detailUnavailable != !tc.novel {
				t.Fatalf("calls=%d got=%+v", calls, got)
			}
		})
	}
}

func TestKitsuAndMangaUpdatesSearchEnvelopes(t *testing.T) {
	for _, search := range []func(*http.Client, string, string) []ComicMetadata{searchKitsu, searchMangaUpdates} {
		for _, tc := range []struct {
			status int
			body   string
			empty  bool
		}{
			{200, `{"results":[],"data":[]}`, true},
			{200, `{"errors":[]}`, false},
			{429, `{"results":[],"data":[]}`, false},
		} {
			calls := 0
			client := &http.Client{Transport: metadataFixtureTransport(func(*http.Request) (int, string) {
				calls++
				return tc.status, tc.body
			})}
			got := search(client, "series", "en")
			if calls != 1 || len(got) != 0 || (got != nil) != tc.empty {
				t.Fatalf("envelope=%+v calls=%d results=%#v", tc, calls, got)
			}
		}
	}
}
