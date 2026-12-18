package handler

import (
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func (h *SeriesHandler) manageableDetail(c *gin.Context) (*store.SeriesDetail, bool) {
	detail, err := store.GetSeriesDetail(c.Param("id"), getUserID(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "目录作品加载失败"})
		return nil, false
	}
	if detail == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "目录作品不存在"})
		return nil, false
	}
	canManage, err := store.UserCanManageLibrary(getUserID(c), detail.Series.LibraryID)
	if err != nil || !canManage {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权管理该目录作品"})
		return nil, false
	}
	return detail, true
}

func (h *SeriesHandler) ScrapeMetadata(c *gin.Context) {
	detail, ok := h.manageableDetail(c)
	if !ok {
		return
	}
	var body struct {
		Query       string   `json:"query"`
		Sources     []string `json:"sources"`
		Lang        string   `json:"lang"`
		ContentType string   `json:"contentType"`
	}
	_ = c.ShouldBindJSON(&body)
	if body.Query == "" {
		body.Query = detail.Series.Title
	}
	if body.Lang == "" {
		body.Lang = "zh"
	}
	body.ContentType = detectSeriesContentType(detail)
	body.Sources = filterSeriesMetadataSources(body.Sources, body.ContentType)
	results, notice := service.ManualMetadataSearch(body.Query, body.Sources, body.Lang, body.ContentType)
	if results == nil {
		results = []service.ComicMetadata{}
	}
	c.JSON(http.StatusOK, gin.H{"results": results, "notice": notice, "detectedContentType": body.ContentType})
}

func (h *SeriesHandler) ApplyScrapedMetadata(c *gin.Context) {
	detail, ok := h.manageableDetail(c)
	if !ok {
		return
	}
	var body struct {
		Metadata      service.ComicMetadata `json:"metadata"`
		Fields        []string              `json:"fields"`
		Overwrite     bool                  `json:"overwrite"`
		SyncTags      bool                  `json:"syncTags"`
		SyncToVolumes bool                  `json:"syncToVolumes"`
		SyncRating    bool                  `json:"syncRating"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}

	fields := make(map[string]bool, len(body.Fields))
	for _, field := range body.Fields {
		fields[field] = true
	}
	applyAll := len(fields) == 0
	shouldApply := func(field string) bool { return applyAll || fields[field] }
	meta := body.Metadata
	if !meta.ManualReplacementAllowed() {
		body.Overwrite = false
	}
	if !body.Overwrite && (detail.Series.MetadataLocked || service.ManualMetadata(detail.Series.MetadataSource)) {
		c.JSON(http.StatusOK, gin.H{"success": false, "status": "skipped", "message": "资料已锁定，请勾选覆盖后应用"})
		return
	}
	update := store.SeriesMetadataUpdate{}
	metadataChanged := false

	put := func(key, current, value string, dst **string) {
		value = strings.TrimSpace(value)
		if value != "" && value != current && shouldApply(key) && (body.Overwrite || current == "") {
			*dst = &value
			metadataChanged = true
		}
	}
	put("title", detail.Series.Title, meta.Title, &update.Title)
	put("author", detail.Series.Author, meta.Author, &update.Author)
	put("description", detail.Series.Description, meta.Description, &update.Description)
	put("genre", detail.Series.Genre, meta.Genre, &update.Genre)
	put("publisher", detail.Series.Publisher, meta.Publisher, &update.Publisher)
	put("language", detail.Series.Language, meta.Language, &update.Language)
	if meta.Year != nil && shouldApply("year") && (detail.Series.Year == nil || body.Overwrite && *detail.Series.Year != *meta.Year) {
		update.Year = meta.Year
		metadataChanged = true
	}
	var coverErr error
	if strings.TrimSpace(meta.CoverURL) != "" && shouldApply("cover") && (body.Overwrite || detail.Series.StoredCoverURL == "" && detail.Series.CoverComicID == "") {
		update.CoverAspectRatio, coverErr = service.PrepareSelectedSeriesCover(c.Request.Context(), detail.Series, meta.CoverURL)
		if coverErr == nil {
			update.CoverURL = &meta.CoverURL
			metadataChanged = true
		}
	}
	if meta.ExternalRating != nil && shouldApply("rating") && (body.Overwrite || detail.Series.ExternalRating == nil) {
		update.ExternalRating = meta.ExternalRating
		update.ExternalRatingMax = meta.ExternalRatingMax
		update.ExternalRatingSource = &meta.ExternalRatingSource
		now := time.Now().UTC()
		update.ExternalRatingUpdatedAt = &now
		metadataChanged = true
	}
	var tags []string
	if shouldApply("tags") {
		tags = service.MetadataTagNames(meta)
	}
	if len(tags) > 0 {
		if !body.Overwrite {
			for _, tag := range detail.Series.Tags {
				if !slices.Contains(tags, tag.Name) {
					tags = append(tags, tag.Name)
				}
			}
		}
		if !service.SameMetadataTags(detail.Series.Tags, tags) {
			if err := store.SetSeriesTags(detail.Series.ID, tags); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "保存目录作品标签失败"})
				return
			}
			metadataChanged = true
		}
	}
	if metadataChanged {
		metadataLocked := true
		update.MetadataLocked = &metadataLocked
		if meta.Source != "" && (body.Overwrite || detail.Series.MetadataSource == "") {
			update.MetadataSource = &meta.Source
		}
		if err := store.UpdateSeriesMetadata(detail.Series.ID, update); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "应用目录作品元数据失败"})
			return
		}
	}
	var syncSuccess, syncErrors int
	if body.SyncToVolumes || body.SyncTags && len(tags) > 0 {
		ids, err := store.GetSeriesMemberComicIDs(detail.Series.ID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "目录作品阅读单元加载失败"})
			return
		}
		if !body.SyncTags {
			tags = nil
		}
		if !body.SyncToVolumes {
			meta = service.ComicMetadata{}
		} else if !applyAll {
			meta = service.SelectedMetadata(meta, fields)
		}
		syncSuccess, syncErrors, _ = syncScrapedVolumes(ids, meta, tags, body.Overwrite, body.SyncRating)
	}
	updated, err := store.GetSeriesDetail(detail.Series.ID, getUserID(c))
	if err != nil || updated == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "目录作品元数据已保存，但刷新详情失败"})
		return
	}
	outcome := service.MetadataOutcome(metadataChanged || syncSuccess > 0, coverErr)
	message := ""
	if outcome != nil {
		message = outcome.Error()
	}
	completeWorkMutation(c, gin.H{
		"success":     outcome == nil && syncErrors == 0,
		"status":      service.MetadataStatus(outcome),
		"message":     message,
		"series":      updated.Series,
		"syncSuccess": syncSuccess,
		"syncErrors":  syncErrors,
	})
}

func (h *SeriesHandler) AIRecognize(c *gin.Context) {
	detail, ok := h.manageableDetail(c)
	if !ok {
		return
	}
	var body struct {
		Lang       string `json:"lang"`
		TargetLang string `json:"targetLang"`
	}
	_ = c.ShouldBindJSON(&body)
	lang := body.Lang
	if lang == "" {
		lang = body.TargetLang
	}
	if lang == "" {
		lang = "zh"
	}
	cfg := service.LoadAIConfig()
	if !cfg.EnableCloudAI || cfg.CloudAPIKey == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "AI 未配置"})
		return
	}
	ids, err := store.GetSeriesMemberComicIDs(detail.Series.ID)
	if err != nil || len(ids) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "目录作品中没有可识别的阅读单元"})
		return
	}
	firstComic, err := store.GetComicByID(ids[0])
	if err != nil || firstComic == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "首个阅读单元不可用"})
		return
	}

	var coverData []byte
	if data, _, _, err := service.GetComicThumbnail(firstComic.ID); err == nil {
		coverData = data
	}
	pageImages := make([][]byte, 0, 2)
	for page := 0; page < 2; page++ {
		image, err := service.GetPageImage(firstComic.ID, page)
		if err == nil && image != nil && len(image.Data) > 0 {
			pageImages = append(pageImages, image.Data)
		}
	}
	if len(coverData) == 0 && len(pageImages) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无法获取阅读单元图片数据"})
		return
	}
	recognized, err := service.AIRecognizeComicContent(cfg, coverData, pageImages, lang)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "AI 识别失败: " + err.Error()})
		return
	}
	meta, err := service.AICompleteMetadata(cfg, firstComic.Filename, detail.Series.Title, coverData, lang)
	if err != nil {
		log.Printf("[series] AI metadata completion failed for %s: %v", detail.Series.ID, err)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "recognized": recognized, "metadata": meta})
}

func detectSeriesContentType(detail *store.SeriesDetail) string {
	if detail == nil {
		return "comic"
	}
	if detail.Series.ContentType == "comic" || detail.Series.ContentType == "novel" {
		return detail.Series.ContentType
	}
	items := append([]store.SeriesItemDetail{}, detail.Unsectioned...)
	for _, section := range detail.Sections {
		items = append(items, section.Items...)
	}
	novels := 0
	for _, item := range items {
		if item.Comic.ComicType == "novel" || (item.Comic.ComicType == "" && service.IsNovelFilename(item.Comic.Filename)) {
			novels++
		}
	}
	if len(items) > 0 && novels > len(items)/2 {
		return "novel"
	}
	return "comic"
}

func filterSeriesMetadataSources(sources []string, contentType string) []string {
	if len(sources) == 0 {
		return nil
	}
	allowed := map[string]bool{
		"anilist":      contentType == "comic",
		"bangumi":      contentType == "comic",
		"mangadex":     contentType == "comic",
		"mangaupdates": contentType == "comic",
		"kitsu":        contentType == "comic",
		// 腾讯动漫：中文正版源，只对漫画有意义。
		// 不进默认源列表，避免批量刮削时用中文名覆盖日漫已有元数据。
		"tencent":       contentType == "comic",
		"bilibili":      contentType == "comic",
		"googlebooks":   contentType == "novel",
		"bangumi_novel": contentType == "novel",
		"anilist_novel": contentType == "novel",
	}
	filtered := make([]string, 0, len(sources))
	seen := make(map[string]struct{}, len(sources))
	for _, source := range sources {
		if !allowed[source] {
			continue
		}
		if _, exists := seen[source]; exists {
			continue
		}
		seen[source] = struct{}{}
		filtered = append(filtered, source)
	}
	return filtered
}
