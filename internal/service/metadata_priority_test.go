package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestOnlineCoverFallbackDoesNotDisplaceFirstSource(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	var downloads []string
	http.DefaultTransport = modelListTransport(func(req *http.Request) (*http.Response, error) {
		downloads = append(downloads, req.URL.Path)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("not an image"))}, nil
	})
	year := 2021
	target := ComicMetadata{Title: "山海手记"}
	row := &store.LogicalWork{CoverSource: "comic", CoverComicID: "auto-file"}
	var calls []string
	lookup := func(id, q, lang string) []ComicMetadata {
		calls = append(calls, id)
		url := "https://example.test/invalid"
		if id == "kitsu" {
			return []ComicMetadata{{Source: id, Title: "山海手记外传", CoverURL: "https://example.test/sequel"}}
		}
		return []ComicMetadata{{Source: id, Title: target.Title, Author: id, Description: "简介", Genre: "剧情", Year: &year, CoverURL: url}}
	}
	for _, tc := range []struct{ skip, locked, remote bool }{{}, {skip: true}, {locked: true}, {remote: true}} {
		calls, downloads = nil, nil
		row.CoverLocked, row.CoverURL = tc.locked, ""
		if tc.remote {
			row.CoverURL = "https://example.test/already.jpg"
		}
		r, err := orderedMetadata(context.Background(), []string{"tencent", "bilibili", "kitsu"}, target.Title, "zh", target, row, tc.skip, false, lookup)
		if err != nil {
			t.Fatal(err)
		}
		m, _, err := r.Resolve(context.Background(), target, nil)
		if err != nil || m.Source != "tencent" || m.Author != "tencent" || m.Description != "简介" {
			t.Fatal(m, err)
		}
		if tc.skip || tc.locked || tc.remote {
			if len(downloads) != 0 || len(calls) != 1 {
				t.Fatal("requested an unneeded image", downloads, calls)
			}
		} else if !m.coverFailed || m.CoverURL != "" || !slices.Equal(downloads, []string{"/invalid"}) || len(calls) < 3 {
			t.Fatal("bad cover or sequel accepted", m, downloads, calls)
		}
	}
}

func TestOrderedMetadataStopsAndPreservesEvidence(t *testing.T) {
	year := 2025
	target := ComicMetadata{Title: "仙子请听我解释", Author: "弥天大厦"}
	sources := []string{"bilibili", "tencent", "bangumi", "anilist"}
	var calls []string
	provider := func(id, q, lang string) []ComicMetadata {
		calls = append(calls, id)
		switch id {
		case "bilibili":
			return nil
		case "tencent":
			return []ComicMetadata{{Source: id, Title: target.Title, Author: target.Author, Description: "首选简介", Genre: "古风, 穿越"}}
		case "bangumi":
			return []ComicMetadata{{Source: id, Title: target.Title, Author: target.Author, Description: "次选简介", Year: &year}}
		}
		t.Fatalf("unnecessary source %s", id)
		return nil
	}
	for _, existing := range []*int{nil, &year} {
		calls = nil
		row := &store.LogicalWork{Title: target.Title, Author: target.Author, Year: existing, CoverComicID: "protected", CoverLocked: true}
		r, err := orderedMetadata(context.Background(), sources, target.Title, "zh", target, row, false, false, provider)
		want := 3
		if existing != nil {
			want = 2
		}
		if err != nil || !slices.Equal(calls, sources[:want]) {
			t.Fatal(calls, err)
		}
		m, detail, err := r.Resolve(context.Background(), target, nil)
		if err != nil || strings.Contains(detail, "anilist") || !strings.Contains(detail, "请求失败") || m.Source != "tencent" || m.Description != "首选简介" || existing == nil && m.FieldSources["年份"] != "bangumi" {
			t.Fatal(m, detail, err)
		}
	}
}

func TestOrderedMetadataOriginalTitleAndCancellation(t *testing.T) {
	y := 2019
	target := ComicMetadata{Title: "久保同学不放过我"}
	const original = "久保さんは僕を許さない"
	var calls []string
	lookup := func(id, q, lang string) []ComicMetadata {
		calls = append(calls, id+":"+q)
		if id == "bangumi" && q == "久保同學不放過我" {
			return []ComicMetadata{{Title: q, Author: "雪森寧々", Genre: "校园", Source: id, Aliases: []string{original}, Year: &y}}
		}
		if id == "anilist" && q == original {
			return []ComicMetadata{{Title: q, Author: "Yukimori Nene", Source: id, Description: "原名命中", Year: &y}}
		}
		return []ComicMetadata{}
	}
	sources := []string{"bangumi", "anilist", "mangadex"}
	r, err := orderedMetadata(context.Background(), sources, target.Title, "zh", target, nil, true, false, lookup)
	if err != nil || !slices.Equal(calls, []string{"bangumi:" + target.Title, "bangumi:久保同學不放過我", "anilist:" + original}) {
		t.Fatal(calls, err)
	}
	m, _, err := r.Resolve(context.Background(), target, nil)
	if err != nil || m.Description != "原名命中" || m.FieldSources["简介"] != "anilist" || m.Genre != "校园" {
		t.Fatal(m, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = orderedMetadata(ctx, sources, target.Title, "zh", target, nil, true, false, lookup); !errors.Is(err, context.Canceled) || len(calls) != 3 {
		t.Fatal("did not cancel", calls, err)
	}
}

func TestOrderedMetadataStopsAfterFirstCompleteHit(t *testing.T) {
	y := 2022
	for _, first := range []string{"bilibili", "tencent"} {
		target := ComicMetadata{Title: "狐妖小红娘"}
		calls := 0
		r, err := orderedMetadata(context.Background(), []string{first, "mangadex"}, target.Title, "zh", target, nil, true, false, func(id, q, lang string) []ComicMetadata {
			calls++
			return []ComicMetadata{
				{Source: id, Title: "狐妖小红娘 外传", Description: "无关"},
				{Source: id, Title: target.Title, Author: "首选", Year: &y, Description: "简介", Genre: "恋爱"},
				{Source: id, Title: target.Title, Author: "另一署名", Description: "不能覆盖"},
			}
		})
		if err != nil || calls != 1 {
			t.Fatal(err, calls)
		}
		m, summary, err := r.Resolve(context.Background(), target, nil)
		if err != nil || m.Source != first || m.Author != "首选" || m.Description != "简介" || strings.Contains(summary, "mangadex") {
			t.Fatal(m, summary, err)
		}
	}
}

func TestComicAliasesAndEmptySources(t *testing.T) {
	for _, tc := range []struct{ title, online, alias string }{
		{"伊说-挑个校花当女友", "Yi Shuo - Tiao Ge Xiao Hua Dang Nv You", "伊说·挑个校花当女友"},
		{"大反派名单（史上最强反派）", "大反派名单", ""},
	} {
		t.Run(tc.title, func(t *testing.T) {
			target := ComicMetadata{Title: tc.title}
			r, err := orderedMetadata(context.Background(), []string{"bangumi", "mangaupdates", "kitsu"}, tc.title, "zh", target, nil, true, false, func(id, q, lang string) []ComicMetadata {
				switch id {
				case "mangaupdates":
					return []ComicMetadata{{Title: tc.online, Source: id, Aliases: []string{tc.alias}, Description: "保留简介", detailUnavailable: true}}
				case "kitsu":
					return []ComicMetadata{}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			m, summary, err := r.Resolve(context.Background(), target, nil)
			if err != nil || m.Source != "mangaupdates" || m.Description != "保留简介" || m.Author != "" || m.Year != nil || !strings.Contains(summary, "请求失败") {
				t.Fatal(m, summary, err)
			}
		})
	}
}

func TestBangumiTranslatedComicResults(t *testing.T) {
	const shikimori = "式守同学不只是可爱而已"
	const opposite = "相反的你我"
	const illustration = "相反的你和我×冰之城墙 电子画集"
	for _, tc := range []struct {
		name, id, title string
		queries         []string
	}{
		{shikimori, "281760", "式守同学不只可爱而已", []string{shikimori, "式守同學不只是可愛而已", "式守"}},
		{opposite, "380821", "相反的你和我", []string{opposite}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			makeHit := func(id int, cn, original, platform string) ComicMetadata {
				subject := bangumiSubject{ID: id, NameCN: cn, Name: original, Platform: platform}
				return buildBangumiMetadata(subject, &subject, "zh", "bangumi")
			}
			lookup := func(source, q, lang string) []ComicMetadata {
				calls = append(calls, q)
				if source != "bangumi" {
					t.Fatal(source, q)
				}
				switch q {
				case shikimori:
					return []ComicMetadata{makeHit(542995, "影帝戏太真结果撩到鬼", "", "小说"), makeHit(185502, "我们", "", "小说"), makeHit(37782, "来自新世界", "", "小说")}
				case "式守同學不只是可愛而已":
					return []ComicMetadata{makeHit(6802, "鹿男", "", "小说"), makeHit(596816, "替身拒絕轉正 上", "", "小说"), makeHit(597400, "鬼話連篇之(伍)：瑪卿迷蹤", "", "小说")}
				case "式守":
					return []ComicMetadata{makeHit(281760, "式守同学不只可爱而已", "可愛いだけじゃない式守さん", "漫画")}
				case opposite:
					return []ComicMetadata{makeHit(635602, illustration, "", ""), makeHit(380821, "相反的你和我", "正反対な君と僕", "漫画")}
				}
				return []ComicMetadata{}
			}
			target := ComicMetadata{Title: tc.name}
			r, err := orderedMetadata(context.Background(), []string{"bangumi"}, tc.name, "zh", target, nil, true, false, lookup)
			if err != nil || !slices.Equal(calls, tc.queries) {
				t.Fatal(err, calls)
			}
			m, summary, err := r.Resolve(context.Background(), target, nil)
			if err != nil || m.providerID != tc.id || m.Title != tc.title || slices.Contains(m.Aliases, tc.name) {
				t.Fatal(err, m, summary)
			}
		})
	}
}

func TestBangumiTranslatedComicLive(t *testing.T) {
	if os.Getenv("BANGUMI_LIVE") != "1" {
		t.Skip("set BANGUMI_LIVE=1 for public Bangumi lookups")
	}
	for _, tc := range []struct{ name, id string }{{"式守同学不只是可爱而已", "281760"}, {"相反的你我", "380821"}} {
		target := ComicMetadata{Title: tc.name}
		row := &store.LogicalWork{CoverSource: "comic", CoverComicID: "fallback"}
		r, err := orderedMetadata(context.Background(), []string{"bangumi"}, tc.name, "zh-CN", target, row, false, true, metadataProvider)
		if err != nil {
			t.Fatal(err)
		}
		got, summary, err := r.Resolve(context.Background(), target, nil)
		if err != nil || got.providerID != tc.id {
			t.Fatalf("%s: %v %s %s %s", tc.name, err, got.providerID, got.Title, summary)
		}
		if got.preparedCover == nil || len(got.preparedCover.data) == 0 || got.coverFailed {
			t.Fatalf("%s: no decodable image for %s", tc.name, got.providerID)
		}
		t.Log(tc.name, got.providerID, got.Title, got.Author, len(got.preparedCover.data), "cover bytes")
	}
}

func TestTranslationSelectionGuards(t *testing.T) {
	target := ComicMetadata{Title: "相反的你我"}
	near := ComicMetadata{Title: "相反的你和我", Source: "bangumi", Author: "近似"}
	exact := ComicMetadata{Title: target.Title, Source: "bangumi", Author: "精确"}
	for _, name := range []string{"相反的你", "相反的你我（画集）", "相反的你我（小说）", "相反的你我（设定集）", "相反的你和我×冰之城墙 电子画集", "相反的你我 外传", "相反的你我 第二季", "相反的你我（2）", "相反的你我 第1卷", "相反的你我 第1话", "相反的你我 II"} {
		bad := ComicMetadata{Title: name, Source: near.Source}
		if name != "相反的你" {
			bad.Aliases = []string{target.Title}
		}
		if got, err := SelectAutomaticMetadata(target, []ComicMetadata{bad}); !errors.Is(err, ErrNoTrustedMetadata) {
			t.Fatal("accepted", name, got, err)
		}
	}
	if m, err := SelectAutomaticMetadata(target, []ComicMetadata{near, exact}); err != nil || m.Author != "精确" {
		t.Fatal(m, err)
	}
	exact.Source, exact.Description = "mangadex", "补充"
	if m, err := SelectAutomaticMetadata(target, []ComicMetadata{near, exact}); err != nil || m.Author != "近似" || m.Description != "补充" {
		t.Fatal(m, err)
	}
	for _, pair := range [][2]string{{"山海手记", "山海的手记"}, {"相反的你我", "相反的你他"}, {"相反的你我", "相反的你不我"}, {"相反的你我", "相反的你我是"}} {
		if _, err := SelectAutomaticMetadata(ComicMetadata{Title: pair[0]}, []ComicMetadata{{Title: pair[1], Source: "bangumi"}}); !errors.Is(err, ErrNoTrustedMetadata) {
			t.Fatal(pair)
		}
	}
}

func TestShortQueryNeverBecomesTarget(t *testing.T) {
	target := ComicMetadata{Title: "式守同学不只是可爱而已"}
	for _, success := range []bool{true, false} {
		calls := 0
		lookup := func(source, q, lang string) []ComicMetadata {
			calls++
			items := []ComicMetadata{{Source: source, Title: "式守", providerID: "15"}, {Source: source, Title: "式守", providerID: "16"}}
			if q == "式守" && success {
				year := 2020
				items = append(items, ComicMetadata{Source: source, Title: "式守同学不只可爱而已", providerID: "17", Genre: "恋爱", Year: &year, Description: "简介", Author: "作者"})
			}
			return items
		}
		sources := []string{"bangumi"}
		if success {
			sources = append(sources, "kitsu")
		}
		r, err := orderedMetadata(context.Background(), sources, target.Title, "zh", target, nil, true, false, lookup)
		if err != nil || calls != 3 {
			t.Fatal(calls, err)
		}
		m, summary, err := r.Resolve(context.Background(), target, nil)
		if !strings.Contains(summary, "书名或卷次不符2") || success && (err != nil || m.providerID != "17") || !success && !errors.Is(err, ErrNoTrustedMetadata) {
			t.Fatal(m, summary, err)
		}
	}
}

func TestManualBiliRetryIndependentOfOtherResults(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	var searches []string
	http.DefaultTransport = modelListTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Host + req.URL.Path {
		case "www.bilibili.com/":
			body = ""
		case "api.mangadex.org/manga":
			body = `{"data":[{"attributes":{"title":{"zh-hans":"式守同学不只是可爱而已"}}},{"attributes":{"title":{"zh-hans":"其他作品"}}},{"attributes":{"title":{"zh-hans":"其他推荐"}}}]}`
		case "manga.bilibili.com/twirp/comic.v1.Comic/Search":
			var query struct{ KeyWord string }
			if err := json.NewDecoder(req.Body).Decode(&query); err != nil {
				t.Error(err)
			}
			searches = append(searches, query.KeyWord)
			body = `{"code":0,"data":{"list":[]}}`
			if query.KeyWord == "式守" {
				body = `{"code":0,"data":{"list":[{"id":28651,"title":"我家女友可不止可爱呢","alia_title":["式守同学不只可爱而已"]},{"id":15,"title":"无关作品"}]}}`
			} else if query.KeyWord == "来源中断长标题" {
				body = `{"code":99}`
			}
		case "manga.bilibili.com/twirp/comic.v1.Comic/ComicDetail":
			body = `{"code":0,"data":{"id":28651,"title":"我家女友可不止可爱呢","evaluate":"简介","vertical_cover":"https://example.invalid/cover.png"}}`
		default:
			t.Errorf("unexpected lookup: %s", req.URL.Host)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	sources := []string{"bilibili", "mangadex"}
	items, notice := ManualMetadataSearch("式守同学不只是可爱而已", sources, "zh", "comic")
	if notice != "" || len(items) != 4 || items[0].providerID != "28651" || items[1].Source != "mangadex" || searches[len(searches)-1] != "式守" {
		t.Fatal(items, notice, searches)
	}
	searches = nil
	items, notice = ManualMetadataSearch("来源中断长标题", sources, "zh", "comic")
	if len(searches) != 1 || !strings.Contains(notice, "哔哩哔哩漫画") || len(items) != 3 {
		t.Fatal(items, notice, searches)
	}
}

func TestBiliPriorityForTranslatedManga(t *testing.T) {
	for _, pair := range [][2]string{{"败犬女主太多了", "败犬女主太多了！@comic"}, {"徹夜之歌", "彻夜之歌"}, {"相反的你我", "相反的你和我"}} {
		target := ComicMetadata{Title: pair[0]}
		items := []ComicMetadata{{Title: pair[0] + "外传", Source: "bilibili"}, {Title: pair[1], Source: "bilibili", Author: "第一署名"}, {Title: pair[0], Source: "tencent", Description: "补充简介"}}
		m, err := SelectAutomaticMetadata(target, items)
		if err != nil || m.Source != "bilibili" || m.Author != "第一署名" || m.FieldSources["简介"] != "tencent" {
			t.Fatal(m, err)
		}
		orderComicCandidates(items, pair[0], []string{"bilibili", "tencent"})
		if items[0].Source != "bilibili" || items[0].Title != pair[1] || len(MatchingComicResults(pair[0], items)) != 2 {
			t.Fatal("manual results must prioritize matching books in source order", items)
		}
	}
}

func TestManualTencentLinkVisitsOnlyDetail(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	var calls []string
	http.DefaultTransport = modelListTransport(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.String())
		const body = `<script type="application/ld+json">{"@type":"ComicSeries","name":"测试作品","description":"测试简介"}</script>`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	const address = "https://ac.qq.com/Comic/comicInfo/id/649765"
	for _, input := range []string{address + "?from=share#abc", "649765"} {
		sources := []string{"tencent"}
		if strings.Contains(input, "/") {
			sources = []string{"anilist", "bangumi"}
		}
		items := SearchMetadata(input, sources, "zh", "comic")
		if len(items) != 1 || items[0].Source != "tencent" || items[0].Description != "测试简介" {
			t.Fatal(items, calls)
		}
	}
	for _, input := range []string{"https://wrong.invalid/Comic/comicInfo/id/649765", "https://ac.qq.com/Comic/other", "ac.qq.com/Comic/comicInfo/id/nope"} {
		if len(SearchMetadata(input, []string{"tencent", "bangumi"}, "zh", "comic")) > 0 {
			t.Fatal(input)
		}
	}
	if len(SearchMetadata(address, nil, "zh", "novel")) > 0 || !slices.Equal(calls, []string{address, address}) {
		t.Fatal(calls)
	}
}

func TestOrderedMetadataTitleOnlyAndSupplement(t *testing.T) {
	for _, title := range []string{
		"大奉打更人", "女主播攻略", "妹子与科学", "我为邪帝", "我的守护女友", "星海荣耀", "顶级气运，悄悄修炼千年",
		"医统·天下", "堀与宫村", "大王饶命", "武动乾坤", "氪金大佬", "狐妖小红娘", "医统·乱世", "大反派名单（史上最强反派）",
	} {
		t.Run(title, func(t *testing.T) {
			target := ComicMetadata{Title: title}
			y1, y2 := 2018, 2023
			var calls []string
			lookup := func(id, q, lang string) []ComicMetadata {
				calls = append(calls, id)
				switch id {
				case "bilibili":
					return []ComicMetadata{{Title: "不相关的书", Source: id, Author: "错误"}}
				case "tencent":
					return []ComicMetadata{{Source: id, Title: title + "外传", Author: "旁支"}, {Source: id, Title: title, Author: "制作团队", Year: &y1, Description: "首选简介"}}
				case "bangumi":
					return nil
				case "mangadex":
					return []ComicMetadata{{Source: id, Title: title, Author: "原作者", Year: &y2, Description: "其他简介", Genre: "冒险"}}
				}
				t.Fatal("continued past a complete hit", calls)
				return nil
			}
			r, err := orderedMetadata(context.Background(), []string{"bilibili", "tencent", "bangumi", "mangadex", "kitsu"}, title, "zh", target, nil, true, false, lookup)
			if err != nil {
				t.Fatal(err)
			}
			m, detail, err := r.Resolve(context.Background(), target, nil)
			if err != nil || m.Source != "tencent" || m.Author != "制作团队" || m.Year != &y1 || m.Description != "首选简介" || m.Genre != "冒险" || m.FieldSources["题材"] != "mangadex" || !strings.Contains(detail, "请求失败") {
				t.Fatal(m, detail, err, calls)
			}
		})
	}
}
