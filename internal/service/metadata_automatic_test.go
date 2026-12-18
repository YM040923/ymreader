package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAutomaticMetadataSkipsWrongTitlesAndVolumes(t *testing.T) {
	year := 2020
	target := ComicMetadata{Title: "【林岚】山海手记 第01卷", Author: "林岚", Year: &year}
	good := ComicMetadata{Title: "山海手记", Author: "另一署名", Source: "second"}
	wrong := []ComicMetadata{
		{Title: "山海手记 2", Author: "林岚"}, {Title: "山海手记（外传）", Author: "林岚"},
		{Title: "山海手记 第02卷"}, {Title: "山海手记", otherMedium: true},
	}
	if got, err := SelectAutomaticMetadata(target, append(wrong, good)); err != nil || got.Source != "second" {
		t.Fatalf("did not select later match: %+v %v", got, err)
	}
	for _, tc := range []struct {
		target ComicMetadata
		items  []ComicMetadata
	}{
		{target, wrong},
		{ComicMetadata{Title: "山海手记"}, []ComicMetadata{wrong[0], wrong[1]}},
		{ComicMetadata{Title: "山海手记"}, []ComicMetadata{{Title: "山海手记", Source: "ai_complete"}}},
		{ComicMetadata{Title: "001"}, []ComicMetadata{{Title: "001"}}},
	} {
		if _, err := SelectAutomaticMetadata(tc.target, tc.items); !errors.Is(err, ErrNoTrustedMetadata) {
			t.Fatalf("ambiguous result accepted: %+v", tc)
		}
	}
}

func TestMetadataRealCreditVariantsAndMissingYears(t *testing.T) {
	year := 2019
	const title = "久保同学不放过我"
	hits := []ComicMetadata{
		{Title: "久保同學不放過我", Source: "bangumi", Author: "雪森寧々"},
		{Title: title, Source: "bilibili", Author: "雪森宁宁，集英社", Genre: "恋爱"},
		{Title: title, Source: "mangadex", Author: "Yukimori Nene", Year: &year, Genre: "校园", Description: "简介"},
	}
	for _, author := range []string{"", "雪森宁々", "雪森寧々"} {
		got, err := SelectAutomaticMetadata(ComicMetadata{Title: title, Author: author}, hits)
		if err != nil || got.Source != "bangumi" || got.Author != "雪森寧々" || got.Year != &year || got.Genre != "恋爱" || got.Description != "简介" {
			t.Fatalf("credit %q: %+v, %v", author, got, err)
		}
	}
	const bird = "从姑获鸟开始"
	start := 2021
	multi := []ComicMetadata{
		{Source: "tencent", Title: bird, Description: "首选简介"},
		{Source: "bilibili", Title: bird, Author: "腾讯动漫", Genre: "冒险"},
		{Source: "bangumi", Title: bird, Author: "之画文化"},
		{Source: "bangumi", Title: bird, Author: "活儿该"},
		{Source: "mangadex", Title: bird, Author: "Huo er gai, 活儿该, Zhihua Comic, Yuewen Manhua (阅文漫画)", Year: &start, Genre: "玄幻"},
		{Source: "anilist", Title: "從姑獲鳥開始", Author: "Zhihua Wenhua, Huo Er Gai", Year: &start, Description: "剧情"},
	}
	got, err := SelectAutomaticMetadata(ComicMetadata{Title: bird}, multi)
	if err != nil || got.Source != "tencent" || got.Author != "腾讯动漫" || got.Year != &start || got.Genre != "冒险" || got.Description != "首选简介" || got.FieldSources["作者"] != "bilibili" {
		t.Fatalf("multiple creators: %+v %v", got, err)
	}
}

func TestMetadataRetainsFirstCardWhenDetailsFail(t *testing.T) {
	y19, y20, y22, y23 := 2019, 2020, 2022, 2023
	const title = "久保同学不放过我"
	r := MetadataSearchReport{
		sources: []string{"bilibili", "bangumi", "mangadex", "anilist"}, failed: map[string]bool{"anilist": true},
		Results: []ComicMetadata{
			{Source: "bilibili", Title: title, Author: "雪森宁宁, 集英社", Genre: "都市", detailUnavailable: true},
			{Source: "bangumi", Title: title, Author: "雪森寧々", Year: &y20, Description: "简介"},
			{Source: "mangadex", Title: title, Author: "Yukimori Nene", Year: &y19, Genre: "校园"},
		},
	}
	got, summary, err := r.Resolve(context.Background(), ComicMetadata{Title: title}, nil)
	if err != nil || got.Source != "bilibili" || got.Author != r.Results[0].Author || got.Description != "简介" || got.Genre != "都市" ||
		got.Year != &y20 || got.FieldSources["年份"] != "bangumi" || !strings.Contains(summary, "详情失败") || !strings.Contains(summary, "请求失败") {
		t.Fatalf("lost first card: %+v %q %v", got, summary, err)
	}
	prefs := MetadataSourcePreferences{Global: []MetadataSource{{"anilist", true}, {"bilibili", true}}}
	prefs.SupplementMetadata("d115_test", &got, ComicMetadata{Source: "anilist", Author: "其他作者", Year: &y19})
	if got.Year != &y20 || got.Author != r.Results[0].Author || got.Source != "bilibili" {
		t.Fatalf("cache overwrote online selection: %+v", got)
	}
	const adaptation = "义妹生活"
	r.Results = []ComicMetadata{
		{Source: "bilibili", Title: adaptation, Author: "Mikawa Ghost, Kanade Yumika, Hiten, 角川集团", Genre: "都市", detailUnavailable: true},
		{Source: "bangumi", Title: adaptation, Author: "三河ごーすと", Year: &y23, Genre: "小说", otherMedium: true},
		{Source: "bangumi", Title: adaptation, Author: "三河ごーすと, 奏ユミカ", Year: &y22, Description: "漫画简介"},
	}
	for _, target := range []ComicMetadata{{Title: adaptation}, {Title: adaptation, Author: "三河ごーすと", Year: &y23}} {
		got, summary, err := r.Resolve(context.Background(), target, nil)
		if err != nil || got.Author != r.Results[0].Author || got.Year != &y22 || got.Genre != "都市" || got.Description != "漫画简介" ||
			!strings.Contains(summary, "非漫画版本") || !strings.Contains(summary, "详情失败") {
			t.Fatalf("adaptation: %+v %q %v", got, summary, err)
		}
	}
}

func TestMetadataFirstAliasWinsButSequelCannotFill(t *testing.T) {
	year := 2019
	target := ComicMetadata{Title: "山海手记"}
	good := ComicMetadata{Source: "bangumi", Title: target.Title, Author: "林岚", Year: &year}
	alias := ComicMetadata{Source: "mangadex", Title: "Mountain Notes", Aliases: []string{"山海手記"}, Genre: "奇幻"}
	if got, err := SelectAutomaticMetadata(target, []ComicMetadata{alias, good}); err != nil || got.Source != alias.Source || got.Genre != alias.Genre || got.Author != good.Author || got.Year != &year {
		t.Fatalf("alias or later fill lost: %+v %v", got, err)
	}
	for _, sequel := range []string{"山海手记外传", "Mountain Notes II", "Mountain Notes 第2季", "Mountain Notes 2"} {
		alias.Title = sequel
		if got, err := SelectAutomaticMetadata(good, []ComicMetadata{good, alias}); err != nil || got.Genre != "" {
			t.Fatalf("sequel %q supplied fields: %+v %v", sequel, got, err)
		}
	}
}

func TestMetadataSearchEvidenceAndOutages(t *testing.T) {
	target := ComicMetadata{Title: "山海手记"}
	r := MetadataSearchReport{sources: []string{"bangumi", "tencent", "anilist"}, Results: []ComicMetadata{
		{Source: "bangumi", Title: "山海手记2", Author: "林岚"}, {Source: "tencent", Title: target.Title},
	}}
	got, summary, err := r.Resolve(context.Background(), target, nil)
	if err != nil || got.Source != "tencent" || !strings.Contains(summary, "bangumi：书名或卷次不符1") || !strings.Contains(summary, "tencent：书名匹配1") || !strings.Contains(summary, "anilist：无结果") {
		t.Fatalf("title without author: %s %v", summary, err)
	}
	r.failed = map[string]bool{"anilist": true}
	r.Results[1].Description = "保留这条简介"
	got, summary, err = r.Resolve(context.Background(), target, nil)
	if err != nil || got.Description != r.Results[1].Description || !strings.Contains(summary, "anilist：请求失败") {
		t.Fatalf("outage discarded a title hit: %s %v", summary, err)
	}
	r.Results = r.Results[:1]
	if _, _, err := r.Resolve(context.Background(), target, nil); MetadataStatus(err) != "skipped" {
		t.Fatalf("an unrelated search result was applied: %v", err)
	}
	r.Results = nil
	r.failed = map[string]bool{"anilist": true, "tencent": true, "bangumi": true}
	if _, _, err := r.Resolve(context.Background(), target, nil); !errors.Is(err, ErrMetadataSearchUnavailable) {
		t.Fatalf("all sources offline: %v", err)
	}
}

func TestBangumiDetailFillsDateCreditsAndTags(t *testing.T) {
	var detail bangumiSubject
	if err := json.Unmarshal([]byte(`{"id":17,"date":"2019-10-24","tags":[{"name":"漫画","count":90},{"name":"校园","count":20},{"name":"校园","count":5},{"name":"恋爱","count":30},{"name":"日系","count":3},{"name":"2019","count":8}],"infobox":[{"key":"作者","value":[{"v":"雪森寧々"}]},{"key":"原作","value":"雪森寧々"},{"key":"发售日","value":"2020年1月"}]}`), &detail); err != nil {
		t.Fatal(err)
	}
	s := bangumiSubject{ID: 17, NameCN: "久保同学不放过我", AirDate: "0000-00-00"}
	got := buildBangumiMetadata(s, &detail, "zh", "bangumi")
	if got.Author != "雪森寧々" || got.Year == nil || *got.Year != 2019 || got.Genre != "恋爱, 校园" || got.ExtraTags != "日系" {
		t.Fatalf("bad detail: %+v", got)
	}
	detail.Date = "未知"
	if m := buildBangumiMetadata(s, &detail, "zh", "bangumi"); m.Year == nil || *m.Year != 2020 {
		t.Fatalf("date fallback lost: %+v", m)
	}
	detail.Platform, detail.Tags, detail.MetaTags = "小说", nil, []string{"日常"}
	novel := buildBangumiMetadata(s, &detail, "zh", "bangumi")
	if _, err := SelectAutomaticMetadata(ComicMetadata{Title: s.NameCN}, []ComicMetadata{novel}); !errors.Is(err, ErrNoTrustedMetadata) || novel.Genre != "日常" {
		t.Fatal("original novel must not be used for its comic adaptation")
	}
	detail.ID++
	if m := buildBangumiMetadata(s, &detail, "zh", "bangumi"); m.Year != nil || m.Author != "" || m.Genre != "" {
		t.Fatalf("mixed two subjects: %+v", m)
	}
}

type modelListTransport func(*http.Request) (*http.Response, error)

func (f modelListTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestMetadataAIOnlyChecksPublicCreditsOnOptIn(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	year := 2021
	target := ComicMetadata{Title: "山海手记", Description: "private-notes", CoverURL: "private-cover"}
	r := MetadataSearchReport{Results: []ComicMetadata{
		{Title: target.Title, Source: "bangumi", Author: "林岚", Year: &year},
		{Title: target.Title, Source: "mangadex", Author: "Lin Lan", Year: &year, Genre: "奇幻", Description: "not-a-prompt"},
	}}
	calls := 0
	cfg := AIConfig{EnableCloudAI: true, CloudProtocol: AIProtocolChatCompletions, CloudProvider: "compatible", CloudAPIURL: "https://example.invalid/v1", CloudAPIKey: "test-only", CloudModel: "test-model"}
	cfg.transport = modelListTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		data, _ := io.ReadAll(req.Body)
		body := string(data)
		if strings.Contains(body, "private-") || strings.Contains(body, "not-a-prompt") || strings.Contains(body, target.Title) || strings.Contains(body, "image_url") || !strings.Contains(body, "林岚") || !strings.Contains(body, "linlan") {
			t.Fatal("AI request must contain only the two public credits and comparison instructions")
		}
		response := `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"{\"equivalent\":true}"}}]}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	for _, model := range []*AIConfig{nil, &cfg} {
		got, _, err := r.Resolve(context.Background(), target, model)
		if err != nil || calls != 0 || got.Author != "林岚" || got.Genre != "奇幻" || got.Source != "bangumi" {
			t.Fatalf("comic title selection depended on AI: %+v %v (%d)", got, err, calls)
		}
	}
	r.novel = true
	if _, _, err := r.Resolve(context.Background(), target, nil); !errors.Is(err, ErrNoTrustedMetadata) || calls != 0 {
		t.Fatalf("implicit novel AI: %v (%d)", err, calls)
	}
	if got, _, err := r.Resolve(context.Background(), target, &cfg); err != nil || calls != 1 || got.Genre != "奇幻" || got.Source != "bangumi" {
		t.Fatalf("public comparison: %+v %v (%d)", got, err, calls)
	}
	r.Results[1].Author = "云舟"
	if _, _, err := r.Resolve(context.Background(), target, &cfg); !errors.Is(err, ErrNoTrustedMetadata) || calls != 1 {
		t.Fatalf("AI overrode a real conflict: %v (%d)", err, calls)
	}
}

func TestGeminiModelListPagesAndFallback(t *testing.T) {
	cfg := AIConfig{CloudProvider: "google", CloudAPIKey: "test-only", CloudAPIURL: "https://generativelanguage.googleapis.com/v1beta"}
	calls := 0
	transport := modelListTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/v1beta/models" || r.Header.Get("x-goog-api-key") != "test-only" || strings.Contains(r.URL.String(), "test-only") {
			t.Fatal("unexpected model request")
		}
		body := `{"models":[{"name":"models/gemini-test","supportedGenerationMethods":["generateContent"]},{"name":"models/gemini-image","supportedGenerationMethods":["generateContent"]},{"name":"models/gemini-other","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"two"}`
		if r.URL.Query().Get("pageToken") == "two" {
			body = `{"models":[{"name":"models/gemini-test","supportedGenerationMethods":["generateContent"]},{"name":"models/gemini-next","supportedGenerationMethods":["generateContent"]}]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	models, source := listGeminiModels(context.Background(), cfg, transport)
	if source != "provider" || calls != 2 || len(models) != 2 || models[1].ID != "gemini-next" {
		t.Fatalf("models: %+v, %s calls=%d", models, source, calls)
	}
	failure := modelListTransport(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("offline")
	})
	if got, src := listGeminiModels(context.Background(), cfg, failure); src != "preset" || len(got) == 0 {
		t.Fatal("offline fallback lost presets")
	}
	cfg.CloudAPIURL = "https://example.invalid/v1beta"
	if _, src := listGeminiModels(context.Background(), cfg, transport); src != "preset" || calls != 2 {
		t.Fatal("non-native host used for discovery")
	}
}
