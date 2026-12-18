package handler

import (
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type MetadataHandler struct{}

func NewMetadataHandler() *MetadataHandler { return &MetadataHandler{} }

// POST /api/metadata/search
// Also handles GET /api/metadata/search?q=...&sources=...&lang=...
func (h *MetadataHandler) Search(c *gin.Context) {
	var query, lang string
	var sources []string

	var contentType string

	if c.Request.Method == "GET" {
		query = c.Query("q")
		lang = c.DefaultQuery("lang", "en")
		contentType = c.Query("contentType")
		if s := c.Query("sources"); s != "" {
			sources = strings.Split(s, ",")
		}
	} else {
		var body struct {
			Query       string   `json:"query"`
			Sources     []string `json:"sources"`
			Lang        string   `json:"lang"`
			ContentType string   `json:"contentType"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(400, gin.H{"error": "invalid request body"})
			return
		}
		query = body.Query
		sources = body.Sources
		lang = body.Lang
		contentType = body.ContentType
		if lang == "" {
			lang = "en"
		}
	}

	if query == "" {
		c.JSON(400, gin.H{"error": "query is required"})
		return
	}

	results, notice := service.ManualMetadataSearch(query, sources, lang, contentType)
	if results == nil {
		results = []service.ComicMetadata{}
	}
	if c.Query("matchedOnly") == "1" && contentType == "comic" {
		results = service.MatchingComicResults(query, results)
	}
	c.JSON(200, gin.H{"results": results, "notice": notice})
}

// POST /api/metadata/apply
func (h *MetadataHandler) Apply(c *gin.Context) {
	var body struct {
		ComicID   string                `json:"comicId"`
		Metadata  service.ComicMetadata `json:"metadata"`
		Lang      string                `json:"lang"`
		Overwrite bool                  `json:"overwrite"`
		SkipCover bool                  `json:"skipCover"` // P2-A: 不替换封面
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(400, gin.H{"error": "invalid request body"})
		return
	}
	if body.ComicID == "" {
		c.JSON(400, gin.H{"error": "comicId and metadata are required"})
		return
	}

	// 获取修改前的旧值（用于同步日志）
	existing, _ := store.GetComicByID(body.ComicID)
	prevValues := map[string]interface{}{}
	if existing != nil {
		prevValues["title"] = existing.Title
		prevValues["author"] = existing.Author
		prevValues["publisher"] = existing.Publisher
		prevValues["description"] = existing.Description
		prevValues["language"] = existing.Language
		prevValues["genre"] = existing.Genre
		prevValues["metadataSource"] = existing.MetadataSource
		if existing.Year != nil {
			prevValues["year"] = *existing.Year
		}
	}

	overwrite := body.Overwrite && body.Metadata.ManualReplacementAllowed()
	comic, err := service.ApplyMetadata(body.ComicID, body.Metadata, body.Lang, overwrite, service.ApplyOption{SkipCover: body.SkipCover})
	status := service.MetadataStatus(err)
	if status == "skipped" {
		c.JSON(200, gin.H{"comic": comic, "status": status, "message": err.Error()})
		return
	}
	if status == "failed" {
		log.Printf("[metadata] apply failed for comic %s: %v", body.ComicID, err)
		c.JSON(500, gin.H{"error": "Failed to apply metadata: " + err.Error()})
		return
	}

	// Log only committed fields, not incoming values vetoed by overwrite.
	fields := map[string]interface{}{}
	if comic != nil {
		for key, value := range map[string]string{
			"title": comic.Title, "author": comic.Author, "publisher": comic.Publisher,
			"description": comic.Description, "language": comic.Language, "genre": comic.Genre,
			"metadataSource": comic.MetadataSource,
		} {
			if prevValues[key] != value {
				fields[key] = value
			}
		}
		if comic.Year != nil && prevValues["year"] != *comic.Year {
			fields["year"] = *comic.Year
		}
	}
	syncSource := c.GetHeader("X-Sync-Source")
	if syncSource == "" {
		syncSource = "scraper"
	}
	userID, _ := c.Get("userId")
	userIDStr, _ := userID.(string)
	_ = store.InsertSyncLog(body.ComicID, "scrape_apply", syncSource, userIDStr, fields, prevValues)

	message := ""
	if err != nil {
		message = err.Error()
	}
	c.JSON(200, gin.H{"comic": comic, "status": status, "message": message})
}

// POST /api/metadata/scan
func (h *MetadataHandler) Scan(c *gin.Context) {
	var body struct {
		ComicID   string `json:"comicId"`
		Lang      string `json:"lang"`
		SkipCover bool   `json:"skipCover"` // P2-A: 不替换封面
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.ComicID == "" {
		c.JSON(400, gin.H{"error": "comicId is required"})
		return
	}
	if body.Lang == "" {
		body.Lang = "en"
	}

	comic, err := store.GetComicByID(body.ComicID)
	if err != nil || comic == nil {
		c.JSON(404, gin.H{"error": "Comic not found"})
		return
	}
	if service.ManualMetadata(comic.MetadataSource) || store.IsDrive115Comic(comic.ID) || store.IsDrive115Library(comic.LibraryID) {
		respondMetadataScan(c, comic, "none", service.ErrMetadataProtected)
		return
	}

	// Find actual file path
	resolved, err := service.GlobalFileResolver.ResolveContentPath(comic.ID)
	if err != nil || resolved.AbsolutePath == "" {
		c.JSON(404, gin.H{"error": fmt.Sprintf("找不到漫画文件: %s", comic.Filename)})
		return
	}
	filePath := resolved.AbsolutePath

	// Try extracting ComicInfo.xml first
	comicInfo, _ := service.ExtractComicInfoFromArchive(filePath)
	if comicInfo != nil && comicInfo.Title != "" {
		result, err := service.ApplyAutomaticComicMetadata(body.ComicID, *comicInfo, body.Lang, false, body.SkipCover)
		respondMetadataScan(c, result, "comicinfo", err)
		return
	}

	// Fallback: search online — 优先使用标题，回退到文件名
	searchQuery := service.BuildSearchQuery(comic.Title, comic.Filename)
	if searchQuery == "" {
		c.JSON(200, gin.H{
			"comic":   comic,
			"source":  "none",
			"message": "No search query could be derived from filename",
		})
		return
	}

	// 根据文件名自动判断内容类型
	scanContentType := "comic"
	if service.IsNovelFilename(comic.Filename) {
		scanContentType = "novel"
	}

	target := service.ComicMatchTarget(comic)
	report, searchErr := service.SearchMetadataForTarget(c.Request.Context(), searchQuery, comic.LibraryID, body.Lang, scanContentType, target, nil, body.SkipCover, nil)
	if searchErr != nil {
		c.JSON(200, gin.H{"comic": comic, "source": "none", "message": searchErr.Error()})
		return
	}
	match, detail, matchErr := report.Resolve(c.Request.Context(), target, nil)
	matchErr = service.MetadataWithDetail(matchErr, detail)
	if matchErr != nil {
		c.JSON(200, gin.H{
			"comic":   comic,
			"source":  "none",
			"message": matchErr.Error(),
		})
		return
	}

	updated, err := service.ApplyAutomaticComicMetadata(body.ComicID, match, body.Lang, true, body.SkipCover)
	respondMetadataScan(c, updated, match.Source, err)
}

// POST /api/metadata/novel-scan — 小说专用刮削接口
// 优先从 EPUB OPF 提取本地元数据，再通过小说数据源在线搜索。
func (h *MetadataHandler) NovelScan(c *gin.Context) {
	var body struct {
		ComicID   string `json:"comicId"`
		Lang      string `json:"lang"`
		SkipCover bool   `json:"skipCover"` // P2-A: 不替换封面
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.ComicID == "" {
		c.JSON(400, gin.H{"error": "comicId is required"})
		return
	}
	if body.Lang == "" {
		body.Lang = "en"
	}

	comic, err := store.GetComicByID(body.ComicID)
	if err != nil || comic == nil {
		c.JSON(404, gin.H{"error": "Comic not found"})
		return
	}
	if service.ManualMetadata(comic.MetadataSource) || store.IsDrive115Comic(comic.ID) || store.IsDrive115Library(comic.LibraryID) {
		respondMetadataScan(c, comic, "none", service.ErrMetadataProtected)
		return
	}

	// 查找文件路径
	resolved, err := service.GlobalFileResolver.ResolveContentPath(comic.ID)
	if err != nil || resolved.AbsolutePath == "" {
		c.JSON(404, gin.H{"error": fmt.Sprintf("找不到漫画文件: %s", comic.Filename)})
		return
	}
	filePath := resolved.AbsolutePath

	// 步骤1：尝试从 EPUB OPF 提取本地元数据
	ext := strings.ToLower(filepath.Ext(comic.Filename))
	if ext == ".epub" {
		epubMeta, err := service.ExtractEpubMetadata(filePath)
		if err == nil && epubMeta != nil && epubMeta.Title != "" {
			result, err := service.ApplyAutomaticComicMetadata(body.ComicID, *epubMeta, body.Lang, false, body.SkipCover)
			respondMetadataScan(c, result, "epub_opf", err)
			return
		}
	}

	// 步骤2：对于 MOBI/AZW3，尝试先转换为 EPUB 再提取
	if ext == ".mobi" || ext == ".azw3" {
		// MOBI/AZW3 会通过 Calibre 转换为 EPUB，转换后的路径在 cache 中
		// 直接走在线搜索即可（MOBI 内嵌元数据较少且不标准）
	}

	// 步骤3：在线搜索兜底 — 优先使用标题
	searchQuery := service.BuildSearchQuery(comic.Title, comic.Filename)
	if searchQuery == "" {
		c.JSON(200, gin.H{
			"comic":   comic,
			"source":  "none",
			"message": "No search query could be derived from filename",
		})
		return
	}

	report, searchErr := service.SearchAutomaticMetadataReport(searchQuery, comic.LibraryID, body.Lang, "novel")
	if searchErr != nil {
		respondMetadataScan(c, comic, "none", searchErr)
		return
	}
	match, detail, matchErr := report.Resolve(c.Request.Context(), service.ComicMatchTarget(comic), nil)
	matchErr = service.MetadataWithDetail(matchErr, detail)
	if matchErr != nil {
		c.JSON(200, gin.H{
			"comic":   comic,
			"source":  "none",
			"message": matchErr.Error(),
		})
		return
	}

	updated, err := service.ApplyAutomaticComicMetadata(body.ComicID, match, body.Lang, true, body.SkipCover)
	respondMetadataScan(c, updated, match.Source, err)
}

func respondMetadataScan(c *gin.Context, comic *store.ComicListItem, source string, err error) {
	status := service.MetadataStatus(err)
	if status == "failed" {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if status == "skipped" {
		source = "none"
	}
	message := ""
	if err != nil {
		message = err.Error()
	}
	c.JSON(200, gin.H{"comic": comic, "source": source, "status": status, "message": message})
}
