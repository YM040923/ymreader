package service

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// biliSearchFixture 取自 2026-11 真实响应：标题带 <em class="keyword"> 高亮，
// 封面是 http:// 与协议相对地址两种形态。
const biliSearchFixture = `{
  "code": 0,
  "msg": "",
  "data": {
    "list": [
      {
        "id": 25332,
        "title": "<em class=\"keyword\">大理寺日志</em>",
        "org_title": "",
        "alia_title": [],
        "horizontal_cover": "http://i0.hdslb.com/bfs/manga-static/f7787893cdbadbe9b380a389ad4656ccbe054f36.jpg",
        "square_cover": "http://i0.hdslb.com/bfs/manga-static/eb8e2d2c68f316f98efc139b3615970a13ed80c3.jpg",
        "vertical_cover": "http://i0.hdslb.com/bfs/manga-static/784520fb63d127779e2d508e963988188efb1439.jpg",
        "author_name": ["RC", "好传文化"],
        "styles": ["古风"],
        "recommendation": "武周年间，一介贫民陈拾只身来到洛阳寻找哥哥。",
        "is_finish": 0,
        "total": 340,
        "jump_value": "https://manga.bilibili.com/detail/mc25332",
        "attribution": 7
      },
      {
        "id": 26505,
        "title": "<em class=\"keyword\">咒术回战</em>",
        "vertical_cover": "//i0.hdslb.com/bfs/manga-static/aaa.jpg",
        "author_name": ["芥见下下"],
        "styles": ["热血", "战斗"],
        "recommendation": "诅咒之王的手指散落人间。",
        "wiki": {"publish_time": "2018-03-05"},
        "total": 271,
        "attribution": 1
      },
      {
        "id": 0,
        "title": "无效条目"
      }
    ]
  }
}`

// biliDetailFixture 是详情接口的真实字段形状（ep_list 等无关字段已省略）。
const biliDetailFixture = `{
  "id": 25332,
  "title": "大理寺日志",
  "comic_type": 0,
  "horizontal_cover": "http://i0.hdslb.com/bfs/manga-static/f7787893cdbadbe9b380a389ad4656ccbe054f36.jpg",
  "square_cover": "http://i0.hdslb.com/bfs/manga-static/eb8e2d2c68f316f98efc139b3615970a13ed80c3.jpg",
  "vertical_cover": "http://i0.hdslb.com/bfs/manga-static/784520fb63d127779e2d508e963988188efb1439.jpg",
  "author_name": ["RC", "好传文化"],
  "styles": ["古风"],
  "tags": [{"id": 659, "name": "搞笑"}, {"id": 718, "name": "古风"}],
  "evaluate": "武周年间，一介贫民陈拾只身来到洛阳寻找哥哥，阴差阳错下成为大理寺少卿的随身书吏。",
  "introduction": "一只大白猫和他的书吏。",
  "release_time": "",
  "renewal_time": "2020-11-21 10:00:00",
  "is_finish": 0,
  "total": 340,
  "japan_comic": false
}`

func parseBiliSearchFixture(t *testing.T) []biliSearchItem {
	t.Helper()
	var env biliEnvelope
	if err := json.Unmarshal([]byte(biliSearchFixture), &env); err != nil {
		t.Fatalf("search fixture 解析失败: %v", err)
	}
	if env.Code != 0 {
		t.Fatalf("search fixture code = %d", env.Code)
	}
	var data struct {
		List []biliSearchItem `json:"list"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("search data 解析失败: %v", err)
	}

	// 与 fetchBiliSearchItems 相同的清洗步骤
	out := make([]biliSearchItem, 0, len(data.List))
	for _, item := range data.List {
		if item.ID <= 0 {
			continue
		}
		item.Title = biliStripTags(item.Title)
		out = append(out, item)
	}
	return out
}

func TestBuildBiliMetadataFromFixtures(t *testing.T) {
	items := parseBiliSearchFixture(t)
	if len(items) != 2 {
		t.Fatalf("期望 2 条有效搜索结果（无效 id 被丢弃），实际 %d", len(items))
	}
	if items[0].Title != "大理寺日志" {
		t.Fatalf("搜索标题未剥离 <em> 高亮: %q", items[0].Title)
	}

	var detail biliComicDetail
	if err := json.Unmarshal([]byte(biliDetailFixture), &detail); err != nil {
		t.Fatalf("detail fixture 解析失败: %v", err)
	}

	meta := buildBiliMetadata(items[0], &detail)
	if meta.Source != "bilibili" {
		t.Fatalf("Source = %q", meta.Source)
	}
	if meta.Title != "大理寺日志" {
		t.Fatalf("Title = %q", meta.Title)
	}
	if meta.Author != "RC, 好传文化" {
		t.Fatalf("Author = %q", meta.Author)
	}
	// styles(古风) 与 tags(搞笑/古风) 合并去重
	if meta.Genre != "古风, 搞笑" {
		t.Fatalf("Genre = %q", meta.Genre)
	}
	// evaluate 优先于 introduction
	if meta.Description == "" || meta.Description == detail.Introduction {
		t.Fatalf("Description 应取 evaluate，实际 %q", meta.Description)
	}
	if meta.CoverURL != "https://i0.hdslb.com/bfs/manga-static/784520fb63d127779e2d508e963988188efb1439.jpg" {
		t.Fatalf("CoverURL 未转 https 或未取竖版: %q", meta.CoverURL)
	}
	if meta.Year != nil || meta.detailUnavailable {
		t.Fatalf("有效详情不应把更新日期当首发年: %+v", meta)
	}
	if meta.Language != "zh-CN" {
		t.Fatalf("Language = %q", meta.Language)
	}

	jp := buildBiliMetadata(items[1], nil)
	if jp.Title != "咒术回战" {
		t.Fatalf("无详情时标题应保留: %q", jp.Title)
	}
	if jp.CoverURL != "https://i0.hdslb.com/bfs/manga-static/aaa.jpg" {
		t.Fatalf("协议相对封面未补全: %q", jp.CoverURL)
	}
	if jp.Year == nil || *jp.Year != 2018 {
		t.Fatalf("无详情时应从 wiki.publish_time 取年份，实际 %v", jp.Year)
	}
	if jp.Language != "" {
		t.Fatalf("无详情时不应猜语言，实际 %q", jp.Language)
	}
	if jp.Description == "" {
		t.Fatalf("description 应回落到 search recommendation")
	}
}

func TestBiliDetailPreservesSearchFields(t *testing.T) {
	item := parseBiliSearchFixture(t)[1]
	item.AliaTitle = []string{"搜索别名"}
	detail := biliComicDetail{
		ID: item.ID, Title: item.Title, ComicAlias: []string{"详情别名", "搜索别名"},
		Evaluate: "<em></em>", Introduction: "  ", AuthorName: []string{" "}, Styles: []string{"校园", "战斗"},
		Horizontal: "https://i0.hdslb.com/h.jpg", RenewalTime: "2025-04-02", ReleaseTime: "2021-09-01",
	}
	got := buildBiliMetadata(item, &detail)
	if got.Author != "芥见下下" || got.Description != item.Recommend || got.Genre != "校园, 战斗, 热血" || got.CoverURL != "https://i0.hdslb.com/bfs/manga-static/aaa.jpg" || got.Year == nil || *got.Year != 2018 {
		t.Fatalf("有效的搜索字段丢失: %+v", got)
	}
	if !got.detailUnavailable || len(got.Aliases) != 3 || got.Aliases[2] != "详情别名" {
		t.Fatalf("署名未核实或别名丢失: %+v", got)
	}
	item.Wiki.PublishTime = ""
	item.Evaluate = "<em>搜索</em>里的完整简介"
	detail.Evaluate = "&nbsp;"
	detail.Introduction = "短推荐"
	detail.AuthorName = item.AuthorName
	if got := buildBiliMetadata(item, &detail); got.Year == nil || *got.Year != 2021 || got.detailUnavailable || got.Description != "搜索里的完整简介" {
		t.Fatalf("明确发行日期或搜索长简介未生效: %+v", got)
	}
	detail.Wiki.PublishTime = "2018-03-05"
	if got := buildBiliMetadata(item, &detail); got.Year == nil || *got.Year != 2018 {
		t.Fatalf("应优先采用作品出版时间: %+v", got)
	}
}

func TestBiliRejectsUnrelatedDetails(t *testing.T) {
	item := parseBiliSearchFixture(t)[1]
	for _, bad := range []*biliComicDetail{
		nil,
		{ID: 123, Title: item.Title, Evaluate: "同名异书"},
		{ID: item.ID, Title: "另一部漫画", Evaluate: "错书"},
		{ID: item.ID, Title: item.Title, Evaluate: "小说简介", IsNovel: true},
	} {
		got := buildBiliMetadata(item, bad)
		if !got.detailUnavailable || got.Title != item.Title || got.Author != "芥见下下" || got.Description != item.Recommend || got.Language != "" || got.otherMedium != (bad != nil && bad.IsNovel) {
			t.Fatalf("不应混入其他作品或小说: %+v", got)
		}
	}
}

func TestBiliStaticPageDescription(t *testing.T) {
	item := biliSearchItem{ID: 31343, Title: "久保同学不放过我", AuthorName: []string{"雪森宁宁", "集英社"}, Recommend: "短推荐"}
	const title = `<title>久保同学不放过我 - 漫画全集在线观看 - 哔哩哔哩漫画</title>`
	const link = `<link href="https://manga.bilibili.com/detail/mc31343" rel="canonical">`
	const desc = "高一新生白石纯太是个就算站在身边也不会被察觉，存在感为0的路人男。然而同班同学“女主级别”的美少女久保同学却总能发现白石的身影，今天也好好捉弄了他一番——。距离「恋爱」只差一丁点……女主级别美少女X路人男的青春甜蜜恋爱喜剧。【此漫画的翻译由版权方提供】"
	const intro = `<div class="season-introduction"><span class="introduction-text">` + desc + `</span></div>`
	const generic = `<meta name="description" content="哔哩哔哩正版漫画阅读平台, 海量官方漫画连载在线观看">`
	page := title + link + generic + intro + `<footer>Copyright 2026</footer>`
	text := parseBiliPageDescription(item, page)
	got := buildBiliMetadata(item, &biliComicDetail{pageDescription: text})
	if len([]rune(text)) != 126 || got.Description != desc || !got.detailUnavailable || got.Author != "雪森宁宁, 集英社" || got.Year != nil || got.Language != "" {
		t.Fatalf("同 ID 静态简介应仅补充文本: %+v", got)
	}
	og := `<meta content='/detail/mc31343?from=search' property='og:url'><meta property='og:title' content='久保同学不放过我'><meta content='甲 &amp; 乙' property='og:description'>`
	if got := parseBiliPageDescription(item, og); got != "甲 & 乙" {
		t.Fatalf("静态元数据解析错误: %q", got)
	}
	for _, bad := range []string{
		`<title>漫画全集在线观看 - 哔哩哔哩漫画</title>` + generic,
		title + link + generic, title + intro, link + intro,
		link + `<title>久保同学不放过我（小说）</title>` + intro,
		og + `<meta property="og:type" content="novel">`,
		og + `<link rel="canonical" href="/detail/mc313430">`,
		title + `<meta property="og:url" content="https://example.org/detail/mc31343">` + intro,
	} {
		if got := parseBiliPageDescription(item, bad); got != "" {
			t.Fatalf("误采通用壳或非同一漫画的简介: %q", got)
		}
	}
}

func TestBiliPublicDetailOnlyAcceptsRoutedComic(t *testing.T) {
	const page = `<script type="application/json" id="vike_pageContext">{"routeParams":{"mangaID":"33598"},"data":{"seasonId":33598,"seasonData":{"id":33598,"title":"败犬女主太多了！@comic","comic_alias":[""],"author_name":["雨森焚火","IMIGIMURU","いたち","小学馆"],"vertical_cover":"https://i0.hdslb.com/bfs/manga-static/f92d707db9453db0a8ff5f69706dd5c020ea1fe2.png","release_time":"2023.08.28","japan_comic":true},"recommend":[{"id":31343,"title":"久保同学不放过我"}]}}</script>`
	item := biliSearchItem{ID: 33598, Title: "败犬女主太多了！@comic"}
	got := buildBiliMetadata(item, parseBiliPublicDetail(item.ID, strings.NewReader(page)))
	if got.CoverURL == "" || got.Year == nil || *got.Year != 2023 || got.Language != "ja" || !strings.Contains(got.Author, "いたち") {
		t.Fatal(got)
	}
	for _, wrong := range []string{strings.Replace(page, `"mangaID":"33598"`, `"mangaID":"31343"`, 1), strings.Replace(page, `"seasonId":33598`, `"seasonId":31343`, 1), strings.Replace(page, `"id":33598`, `"id":31343`, 1)} {
		if parseBiliPublicDetail(item.ID, strings.NewReader(wrong)) != nil {
			t.Fatal("mixed works")
		}
	}
	for _, name := range []string{"败犬女主太多了", "敗犬女主太多了！", "败犬女主太多了＠COMIC"} {
		if newComicSelection(name).titleRank(got) != exactTitle {
			t.Fatal(name, got.Title)
		}
	}
	for _, name := range []string{"败犬女主太多了！外传@comic", "败犬女主太多了！2@comic", "败犬女主太多了！小说@comic", "败犬女主太多了！@comic 特典"} {
		if newComicSelection("败犬女主太多了").titleRank(ComicMetadata{Source: "bilibili", Title: name, Aliases: []string{"败犬女主太多了"}}) != noTitle {
			t.Fatal("accepted extra", name)
		}
	}
}

func TestBiliPublicMetadataLive(t *testing.T) {
	if os.Getenv("BILI_PUBLIC_LIVE") != "1" {
		t.Skip("public work page check")
	}
	for _, book := range []struct {
		id   int
		name string
	}{{33598, "败犬女主太多了"}, {31343, "久保同学不放过我"}} {
		items, notice := ManualMetadataSearch(biliBaseURL+"/detail/mc"+strconv.Itoa(book.id)+"?from=share", []string{"tencent", "anilist"}, "zh", "comic")
		if len(items) != 1 || notice != "" || items[0].Source != "bilibili" || items[0].providerID != strconv.Itoa(book.id) {
			t.Fatal("no verified public detail", book.id, notice)
		}
		got := items[0]
		if got.CoverURL == "" || got.Description == "" || got.Author == "" || newComicSelection(book.name).titleRank(got) != exactTitle {
			t.Fatal(book.id, got.Title, got.Author, got.Genre, len(got.Description))
		}
		t.Log(book.name, book.id, got.Title, got.Author, got.Genre, len([]rune(got.Description)), got.CoverURL)
	}
}

func TestBiliJapaneseFlagSetsLanguage(t *testing.T) {
	var detail biliComicDetail
	if err := json.Unmarshal([]byte(biliDetailFixture), &detail); err != nil {
		t.Fatalf("detail fixture 解析失败: %v", err)
	}
	detail.JapanComic = true
	meta := buildBiliMetadata(parseBiliSearchFixture(t)[0], &detail)
	if meta.Language != "ja" {
		t.Fatalf("japan_comic=true 时 Language = %q，期望 ja", meta.Language)
	}
}

func TestBiliYearExtraction(t *testing.T) {
	cases := map[string]int{
		"2020-11-21 10:00:00":  2020,
		"1999-01-01":           1999,
		"2019-10-24T00:00:00Z": 2019,
		" 2018年 ":              2018,
		"":                     0,
		"未知":                   0,
		"更新于2025-01-01":        0,
		"© 2019 集英社":           0,
		"2019 版权所有":            0,
		"123201988":            0,
		// 0001-01-01 是 Go 的零值时间，站点用它表示"没有日期"，不能当成公元 1 年
		"0001-01-01 00:00:00": 0,
	}
	for in, want := range cases {
		if got := biliYear(in); got != want {
			t.Fatalf("biliYear(%q) = %d，期望 %d", in, got, want)
		}
	}
}

func TestBiliStripTagsAndCoverNormalize(t *testing.T) {
	if got := biliStripTags(`<em class="keyword">大理寺</em>日志`); got != "大理寺日志" {
		t.Fatalf("biliStripTags = %q", got)
	}
	if got := normalizeBiliCoverURL("//i0.hdslb.com/a.jpg"); got != "https://i0.hdslb.com/a.jpg" {
		t.Fatalf("协议相对地址处理错误: %q", got)
	}
	if got := normalizeBiliCoverURL("http://i0.hdslb.com/a.jpg"); got != "https://i0.hdslb.com/a.jpg" {
		t.Fatalf("http 升级错误: %q", got)
	}
}

// derefInt 便于日志里打印 *int 年份。
func derefInt(v *int) any {
	if v == nil {
		return "无"
	}
	return *v
}

func TestBiliLibraryTitlesLive(t *testing.T) {
	input := os.Getenv("BILI_TEST_TITLES")
	if input == "" {
		t.Skip("public title lookups disabled")
	}
	titles := uniqueNonEmptyStrings(strings.Split(input, "|"))
	matched := 0
	for i, title := range titles {
		if i > 0 {
			time.Sleep(1500 * time.Millisecond)
		}
		target := ComicMetadata{Title: title}
		r, err := orderedMetadata(context.Background(), []string{biliSourceName}, title, "zh-CN", target, nil, true, false, metadataProvider)
		if err != nil || r.failed[biliSourceName] {
			t.Fatalf("stopped at %d/%d: %s, %d prior matches; search unavailable: %v", i+1, len(titles), title, matched, err)
		}
		got, _, err := r.Resolve(context.Background(), target, nil)
		if err != nil {
			var names []string
			for _, hit := range r.Results[:min(3, len(r.Results))] {
				names = append(names, hit.Title)
			}
			t.Logf("miss %s: %v", title, names)
			continue
		}
		matched++
		t.Logf("match %s -> %s (%s) cover=%t description=%t", title, got.Title, got.providerID, got.CoverURL != "", got.Description != "")
	}
	t.Logf("%d/%d matched", matched, len(titles))
}

// TestSearchBilibiliComicLive 需要外网，默认跳过：BILI_LIVE=1 go test -run BilibiliLive
func TestSearchBilibiliComicLive(t *testing.T) {
	if os.Getenv("BILI_LIVE") == "" {
		t.Skip("设置 BILI_LIVE=1 才跑线上验证")
	}
	queries := []string{"大理寺日志", "天官赐福", "咒术回战", "航海王", "火影忍者", "东京复仇者", "我独自升级"}
	for _, q := range queries {
		results := SearchMetadata(q, []string{"bilibili"}, "zh-CN")
		t.Logf("[%s] 共 %d 条", q, len(results))
		for i, r := range results {
			if i >= 3 {
				break
			}
			rating := "无"
			if r.ExternalRating != nil {
				rating = "有"
			}
			t.Logf("    %q 作者=%q 标签=%q 语言=%q 年份=%v 评分=%s 简介=%q 封面=%q",
				r.Title, r.Author, r.Genre, r.Language, derefInt(r.Year), rating, truncate(r.Description, 24), r.CoverURL)
		}
	}
}
