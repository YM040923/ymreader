package service

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
)

// ============================================================
// 哔哩哔哩漫画 manga.bilibili.com
//
// 搜索卡片、作品详情和公开作品页的字段并不相同，按同一作品编号合并。
// ============================================================

const (
	biliBaseURL    = "https://manga.bilibili.com"
	biliSourceName = "bilibili"
	// App 协议三件套：只有这套参数返回明文数据
	biliAppQuery = "mobi_app=android_comic&device=android&platform=android"
	// 站点校验 Referer，值本身不敏感
	biliUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	// 详情响应很大，只给前排若干条补详情
	biliDetailLimit = 5
	// 搜索返回条数
	biliSearchPageSize = 10
	// 详情页最多读 8MB，防御站点改版
	biliMaxBodyBytes = 8 << 20
	// buvid3 指纹的本地缓存时长，过期后重新引导
	biliCookieTTL = 6 * time.Hour
)

var (
	biliEmTagRe = regexp.MustCompile(`</?em[^>]*>`)
	biliYearRe  = regexp.MustCompile(`^((?:19|20)\d{2})(?:[-./]\d{1,2}(?:[-./]\d{1,2})?|年(?:\d{1,2}月(?:\d{1,2}日)?)?)?(?:[ T]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?)?$`)
)

// ============================================================
// 接口响应结构
// ============================================================

// biliEnvelope 是 twirp 接口统一的响应外壳。
type biliEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// biliSearchItem 是搜索接口返回的一条漫画。
type biliSearchItem struct {
	ID         int      `json:"id"`
	Title      string   `json:"title"`
	OrgTitle   string   `json:"org_title"`
	AliaTitle  []string `json:"alia_title"`
	AuthorName []string `json:"author_name"`
	Styles     []string `json:"styles"`
	Recommend  string   `json:"recommendation"`
	Evaluate   string   `json:"evaluate"`
	Total      int      `json:"total"`
	IsNovel    bool     `json:"is_novel"`
	Vertical   string   `json:"vertical_cover"`
	Horizontal string   `json:"horizontal_cover"`
	Square     string   `json:"square_cover"`
	Wiki       struct {
		PublishTime string `json:"publish_time"`
	} `json:"wiki"`
}

// biliComicDetail 是详情接口里真正用到的字段，其余（ep_list 等）直接忽略。
type biliComicDetail struct {
	ID         int      `json:"id"`
	Title      string   `json:"title"`
	ComicAlias []string `json:"comic_alias"`
	AuthorName []string `json:"author_name"`
	Styles     []string `json:"styles"`
	Tags       []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Evaluate     string `json:"evaluate"`
	Introduction string `json:"introduction"`
	Description  string `json:"description"`
	Wiki         struct {
		PublishTime string `json:"publish_time"`
	} `json:"wiki"`
	ReleaseTime string `json:"release_time"`
	RenewalTime string `json:"renewal_time"`
	Total       int    `json:"total"`
	Vertical    string `json:"vertical_cover"`
	Horizontal  string `json:"horizontal_cover"`
	Square      string `json:"square_cover"`
	JapanComic  bool   `json:"japan_comic"`
	IsNovel     bool   `json:"is_novel"`

	pageDescription string
}

// ============================================================
// 匿名 buvid3 cookie 引导
// ============================================================

var (
	biliCookieMu    sync.Mutex
	biliCookieValue string
	biliCookieAt    time.Time
)

func biliCookie() string {
	biliCookieMu.Lock()
	defer biliCookieMu.Unlock()

	if biliCookieValue != "" && time.Since(biliCookieAt) < biliCookieTTL {
		return biliCookieValue
	}

	resp, err := httpGet("https://www.bilibili.com/", map[string]string{
		"User-Agent": biliUserAgent,
		"Accept":     "text/html,application/xhtml+xml",
	}, 15*time.Second)
	if err != nil {
		log.Printf("[metadata] 哔哩哔哩访客 cookie 引导失败: %v", err)
		return biliCookieValue
	}
	defer resp.Body.Close()

	for _, c := range resp.Cookies() {
		if c.Name == "buvid3" && c.Value != "" {
			biliCookieValue = "buvid3=" + c.Value
			biliCookieAt = time.Now()
			return biliCookieValue
		}
	}
	// 主站没下发 buvid3（改版或被风控），留着旧值继续试
	log.Printf("[metadata] 哔哩哔哩主站未下发 buvid3，接口可能返回 code=99")
	return biliCookieValue
}

// ============================================================
// 入口
// ============================================================

var biliWorkURL = regexp.MustCompile(`(?i)^(?:(?:https?:)?//)?manga\.bilibili\.com/(?:m/)*detail/mc([1-9][0-9]{1,8})/?(?:[?#].*)?$`)

func biliByID(id int) []ComicMetadata {
	detail := fetchBiliPublicDetail(id)
	if detail == nil {
		return nil
	}
	if detail.IsNovel {
		return []ComicMetadata{}
	}
	meta := buildBiliMetadata(biliSearchItem{ID: id, Title: biliStripTags(detail.Title)}, detail)
	meta.providerID = strconv.Itoa(id)
	return []ComicMetadata{meta}
}

func SearchBilibiliComic(query, lang string) []ComicMetadata {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}

	if link := biliWorkURL.FindStringSubmatch(q); link != nil {
		id, _ := strconv.Atoi(link[1])
		return biliByID(id)
	}
	if metadataLink(q) {
		return nil
	}
	items := fetchBiliSearchItems(q)
	if items == nil {
		return nil
	}

	detailCount := len(items)
	if detailCount > biliDetailLimit {
		detailCount = biliDetailLimit
	}

	selection := newComicSelection(q)
	slices.SortStableFunc(items, func(a, b biliSearchItem) int {
		return selection.titleRank(buildBiliMetadata(b, nil)) - selection.titleRank(buildBiliMetadata(a, nil))
	})
	details := make([]*biliComicDetail, len(items))
	var wg sync.WaitGroup
	attempted := make([]bool, len(items))
	for i := 0; i < detailCount; i++ {
		if items[i].IsNovel || i > 0 && !strings.Contains(matchKey(comicTitle(items[i].Title)), selection.want.title) && selection.titleRank(buildBiliMetadata(items[i], nil)) == noTitle {
			continue
		}
		attempted[i] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			details[i] = fetchBiliComicDetail(items[i])
		}()
	}
	wg.Wait()

	results := make([]ComicMetadata, 0, len(items))
	for i, item := range items {
		meta := buildBiliMetadata(item, details[i])
		meta.providerID = strconv.Itoa(item.ID)
		if !attempted[i] {
			meta.detailUnavailable = false
		}
		results = append(results, meta)
	}
	return results
}

// ============================================================
// 搜索与详情
// ============================================================

func fetchBiliSearchItems(query string) []biliSearchItem {
	var data struct {
		List []biliSearchItem `json:"list"`
	}
	if !biliPost("/twirp/comic.v1.Comic/Search", map[string]any{
		"keyWord":  query,
		"pageSize": biliSearchPageSize,
		"pageNum":  1,
	}, &data) {
		return nil
	}
	if data.List == nil {
		return nil
	}

	out := make([]biliSearchItem, 0, len(data.List))
	for _, item := range data.List {
		if item.ID <= 0 {
			continue
		}
		item.Title = strings.TrimSpace(biliStripTags(item.Title))
		if item.Title == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

func (detail *biliComicDetail) matches(item biliSearchItem) bool {
	if item.ID <= 0 || detail.ID != item.ID || strings.TrimSpace(item.Title) == "" {
		return false
	}
	key := titleIdentity(biliStripTags(detail.Title))
	return key.title != "" && key == titleIdentity(item.Title)
}

func (detail *biliComicDetail) synopsis() string {
	return firstNonEmpty(biliStripTags(detail.Evaluate), biliStripTags(detail.Description))
}

func fetchBiliComicDetail(item biliSearchItem) *biliComicDetail {
	var detail biliComicDetail
	if !biliPost("/twirp/comic.v1.Comic/ComicDetail", map[string]any{
		"comic_id": item.ID,
	}, &detail) {
		return nil
	}
	empty := detail.ID == 0 && strings.TrimSpace(detail.Title) == ""
	missing := detail.synopsis() == "" && item.Evaluate == "" || biliFirstCover(detail.Vertical, item.Vertical) == ""
	if !detail.IsNovel && (empty || detail.matches(item) && missing) {
		if page := fetchBiliPublicDetail(item.ID); page != nil && page.matches(item) {
			if empty || page.IsNovel {
				return page
			}
			detail.Vertical = biliFirstCover(detail.Vertical, page.Vertical)
			detail.pageDescription = page.synopsis()
			detail.ComicAlias = append(detail.ComicAlias, page.ComicAlias...)
			detail.ReleaseTime = firstNonEmpty(detail.ReleaseTime, page.ReleaseTime)
			if len(detail.AuthorName) == 0 {
				detail.AuthorName = page.AuthorName
			}
			if len(detail.Tags) == 0 {
				detail.Tags = page.Tags
			}
		}
	}
	return &detail
}

func fetchBiliPublicDetail(id int) *biliComicDetail {
	if id <= 0 {
		return nil
	}
	client := http.Client{
		Timeout:       6 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get(fmt.Sprintf("%s/m/detail/mc%d", biliBaseURL, id))
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	return parseBiliPublicDetail(id, io.LimitReader(resp.Body, 2<<20))
}

// The page also contains unrelated recommendations. Only accept the routed season.
func parseBiliPublicDetail(id int, body io.Reader) *biliComicDetail {
	z := html.NewTokenizer(body)
	for {
		switch z.Next() {
		case html.ErrorToken:
			return nil
		case html.StartTagToken:
			tag := z.Token()
			if tag.Data != "script" || !slices.ContainsFunc(tag.Attr, func(a html.Attribute) bool { return a.Key == "id" && a.Val == "vike_pageContext" }) {
				continue
			}
			var page struct {
				Route struct {
					ID string `json:"mangaID"`
				} `json:"routeParams"`
				Data struct {
					ID     int             `json:"seasonId"`
					Detail biliComicDetail `json:"seasonData"`
				} `json:"data"`
			}
			if z.Next() != html.TextToken || json.Unmarshal(z.Text(), &page) != nil || page.Route.ID != strconv.Itoa(id) || page.Data.ID != id || page.Data.Detail.ID != id || strings.TrimSpace(page.Data.Detail.Title) == "" {
				return nil
			}
			return &page.Data.Detail
		}
	}
}

func parseBiliPageDescription(item biliSearchItem, body string) string {
	wantPath := fmt.Sprintf("/detail/mc%d", item.ID)
	var sameID, sameTitle bool
	var intro, og, description string
	z := html.NewTokenizer(strings.NewReader(body))
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag := z.Token()
		var key, value, class string
		for _, attr := range tag.Attr {
			switch attr.Key {
			case "property", "name", "rel":
				key = strings.ToLower(strings.TrimSpace(attr.Val))
			case "content", "href":
				value = strings.TrimSpace(attr.Val)
			case "class":
				class = attr.Val
			}
		}
		switch tag.Data {
		case "title":
			if z.Next() != html.TextToken {
				continue
			}
			key, value = "og:title", strings.TrimSpace(z.Token().Data)
		case "link":
			if key != "canonical" {
				continue
			}
		case "meta":
		default:
			if slices.Contains(strings.Fields(class), "introduction-text") && z.Next() == html.TextToken {
				intro = strings.TrimSpace(z.Token().Data)
			}
			continue
		}
		switch key {
		case "og:url", "canonical":
			u, err := url.Parse(value)
			if err != nil || u.Host != "" && !strings.EqualFold(u.Host, "manga.bilibili.com") || strings.TrimSuffix(u.Path, "/") != wantPath {
				return ""
			}
			sameID = true
		case "og:title":
			title := strings.TrimSuffix(value, " - 哔哩哔哩漫画")
			if strings.TrimSuffix(title, " - 漫画全集在线观看") != item.Title {
				return ""
			}
			sameTitle = true
		case "og:type":
			if strings.Contains(strings.ToLower(value), "novel") || strings.Contains(value, "小说") {
				return ""
			}
		case "og:description":
			og = value
		case "description":
			description = value
		}
	}
	if !sameID || !sameTitle || z.Err() != io.EOF {
		return ""
	}
	for _, s := range []string{intro, og, description} {
		if s = stripHTML(s); s != "" && !strings.HasPrefix(s, "哔哩哔哩正版漫画阅读平台") {
			return s
		}
	}
	return ""
}

func biliPost(path string, payload map[string]any, out any) bool {
	body, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	req, err := http.NewRequest(http.MethodPost, biliBaseURL+path+"?"+biliAppQuery, strings.NewReader(string(body)))
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", biliUserAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", biliBaseURL+"/")
	req.Header.Set("Cookie", biliCookie())
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[metadata] 哔哩哔哩接口 %s 请求失败: %v", path, err)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("[metadata] 哔哩哔哩接口 %s HTTP %d", path, resp.StatusCode)
		return false
	}
	var env biliEnvelope
	if err := json.NewDecoder(io.LimitReader(resp.Body, biliMaxBodyBytes)).Decode(&env); err != nil || env.Code != 0 {
		log.Printf("[metadata] 哔哩哔哩接口 %s 不可用 code=%d", path, env.Code)
		return false
	}
	return json.Unmarshal(env.Data, out) == nil
}

// ============================================================
// 组装 ComicMetadata
// ============================================================

func buildBiliMetadata(item biliSearchItem, detail *biliComicDetail) ComicMetadata {
	meta := ComicMetadata{
		Title:             item.Title,
		Aliases:           uniqueNonEmptyStrings(append([]string{item.Title, item.OrgTitle}, item.AliaTitle...)),
		Author:            joinBiliNames(item.AuthorName),
		Genre:             joinBiliNames(item.Styles),
		Description:       firstNonEmpty(biliStripTags(item.Evaluate), biliStripTags(item.Recommend)),
		CoverURL:          biliFirstCover(item.Vertical, item.Horizontal, item.Square),
		Source:            biliSourceName,
		otherMedium:       item.IsNovel,
		detailUnavailable: true,
	}
	if year := biliYear(item.Wiki.PublishTime); year > 0 {
		meta.Year = &year
	}
	if detail == nil {
		return meta
	}
	if detail.ID == 0 && strings.TrimSpace(detail.Title) == "" {
		// 只有同 ID 作品页的简介时，搜索卡片的署名仍未核实。
		meta.Description = firstNonEmpty(detail.pageDescription, meta.Description)
		return meta
	}
	if !detail.matches(item) {
		return meta
	}
	if detail.IsNovel {
		meta.otherMedium = true
		return meta
	}
	if author := joinBiliNames(detail.AuthorName); author != "" {
		meta.Author = author
		meta.detailUnavailable = false
	}
	meta.Aliases = uniqueNonEmptyStrings(append(meta.Aliases, detail.ComicAlias...))
	meta.Genre = joinBiliNames(append(biliGenres(detail), item.Styles...))
	meta.Description = firstNonEmpty(detail.synopsis(), biliStripTags(item.Evaluate), detail.pageDescription, biliStripTags(detail.Introduction), meta.Description)
	meta.CoverURL = biliFirstCover(detail.Vertical, item.Vertical, detail.Horizontal, item.Horizontal, detail.Square, item.Square)
	if meta.Year == nil {
		for _, date := range []string{detail.Wiki.PublishTime, detail.ReleaseTime} {
			if year := biliYear(date); year > 0 {
				meta.Year = &year
				break
			}
		}
	}
	if detail.JapanComic {
		meta.Language = "ja"
	} else {
		meta.Language = "zh-CN"
	}
	return meta
}

// biliGenres 合并 styles 与 tags；tags 通常是更细的情感标签。
func biliGenres(detail *biliComicDetail) []string {
	var out []string
	out = append(out, detail.Styles...)
	for _, t := range detail.Tags {
		out = append(out, t.Name)
	}
	return out
}

// biliFirstCover 按优先级取第一个可用封面，并统一成 https。
func biliFirstCover(urls ...string) string {
	for _, u := range urls {
		normalized := normalizeBiliCoverURL(u)
		if parsed, err := url.Parse(normalized); err == nil && parsed.Scheme == "https" && parsed.Host != "" {
			return normalized
		}
	}
	return ""
}

// biliYear 从 "2020-01-01 00:00:00" 这类字符串里取年份，取不到返回 0。
// 站点用 Go 零值时间 0001-01-01 表示"没有日期"，这种情况也当取不到。
func biliYear(value string) int {
	m := biliYearRe.FindStringSubmatch(strings.TrimSpace(value))
	if m == nil {
		return 0
	}
	y, err := strconv.Atoi(m[1])
	if err != nil || y > time.Now().Year()+1 {
		return 0
	}
	return y
}

// normalizeBiliCoverURL 把站点里残留的 http:// 与协议相对地址统一成 https，
// 避免 HTTPS 环境下混合内容被浏览器拦掉。
func normalizeBiliCoverURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		return "https:" + raw
	}
	if strings.HasPrefix(raw, "http://") {
		return "https://" + strings.TrimPrefix(raw, "http://")
	}
	return raw
}

// joinBiliNames 去空、去重后用逗号连接。
func joinBiliNames(names []string) string {
	var kept []string
	seen := make(map[string]bool)
	for _, n := range names {
		n = strings.TrimSpace(biliStripTags(n))
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		kept = append(kept, n)
	}
	return strings.Join(kept, ", ")
}

// biliStripTags 先剥掉搜索接口的高亮 <em>，再走公共的剥 HTML 逻辑。
func biliStripTags(s string) string {
	return strings.TrimSpace(html.UnescapeString(stripHTML(biliEmTagRe.ReplaceAllString(s, ""))))
}
