package handler

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// Unlike the general write helper this does not re-seed the entire catalog:
// even a search or a no-op Apply must leave existing cover choices untouched.
func (h *WorkHandler) scrapeTarget(c *gin.Context) (workWriteTarget, bool) {
	catalog, err := h.loadWorkCatalog(c)
	if err != nil {
		writeWorkMutationError(c, err)
		return workWriteTarget{}, false
	}
	work := catalog.ByID[c.Param("id")]
	if work == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Work not found"})
		return workWriteTarget{}, false
	}
	ids := service.PhysicalComicIDs(*work)
	libraries, err := store.GetComicsLibraryIDsByIDs(ids)
	if err != nil {
		writeWorkMutationError(c, err)
		return workWriteTarget{}, false
	}
	scope := make(map[string]bool)
	if work.LibraryID != "" {
		scope[work.LibraryID] = true
	}
	for _, id := range libraries {
		scope[id] = true
	}
	for id := range scope {
		if ok, err := store.UserCanManageLibrary(getUserID(c), id); err != nil || !ok {
			c.JSON(http.StatusForbidden, gin.H{"error": "无权管理作品所属书库"})
			return workWriteTarget{}, false
		}
	}
	return workWriteTarget{Work: *work, ComicIDs: ids}, true
}

func (h *WorkHandler) ScrapeMetadata(c *gin.Context) {
	target, ok := h.scrapeTarget(c)
	if !ok {
		return
	}
	var body struct {
		Query   string   `json:"query"`
		Sources []string `json:"sources"`
		Lang    string   `json:"lang"`
	}
	_ = c.ShouldBindJSON(&body)
	if body.Query == "" {
		body.Query = target.Work.Title
	}
	if body.Lang == "" {
		body.Lang = "zh"
	}
	// 锁定刮削源类型：漫画库固定漫画源，小说库固定小说源，混合库按作品成员多数判断。
	// 请求的 contentType 不能覆盖服务端判断，避免国漫/小说被错误刮削成漫画源导致英文/错乱。
	workContentType := detectWorkScrapeContentType(target)
	body.Sources = filterSeriesMetadataSources(body.Sources, workContentType)
	var results []service.ComicMetadata
	var notice string
	if len(body.Sources) == 0 {
		var err error
		results, err = service.SearchAutomaticMetadata(body.Query, target.Work.LibraryID, body.Lang, workContentType)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	} else {
		results, notice = service.ManualMetadataSearch(body.Query, body.Sources, body.Lang, workContentType)
	}
	if results == nil {
		results = []service.ComicMetadata{}
	}
	c.JSON(http.StatusOK, gin.H{"results": results, "notice": notice, "detectedContentType": workContentType})
}

// detectWorkScrapeContentType 根据作品所属书库类型锁定刮削源类型。
// 漫画库 -> comic，小说库 -> novel，混合库按作品成员类型多数判断，默认 comic。
func detectWorkScrapeContentType(target workWriteTarget) string {
	if target.Work.LibraryID != "" {
		if lib, err := store.GetLibraryByID(target.Work.LibraryID); err == nil && lib != nil {
			switch lib.Type {
			case "novel":
				return "novel"
			case "mixed":
				// 混合库：按成员漫画/小说数量判断
				novels := 0
				comics := 0
				for _, id := range target.ComicIDs {
					if comic, e := store.GetComicByID(id); e == nil && comic != nil {
						if comic.ComicType == "novel" || (comic.ComicType == "" && service.IsNovelFilename(comic.Filename)) {
							novels++
						} else {
							comics++
						}
					}
				}
				if len(target.ComicIDs) > 0 && novels > comics {
					return "novel"
				}
				return "comic"
			case "comic":
				return "comic"
			}
		}
	}
	return "comic"
}

func (h *WorkHandler) ApplyScrapedMetadata(c *gin.Context) {
	var body struct {
		Metadata      service.ComicMetadata `json:"metadata"`
		Fields        []string              `json:"fields"`
		ApplyAll      bool                  `json:"applyAll"`
		Overwrite     bool                  `json:"overwrite"`
		SkipCover     bool                  `json:"skipCover"`
		SyncTags      bool                  `json:"syncTags"`
		SyncToVolumes bool                  `json:"syncToVolumes"`
		SyncRating    bool                  `json:"syncRating"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || (!body.ApplyAll && len(body.Fields) == 0) || (body.ApplyAll && body.Fields != nil) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择应用字段或明确指定 applyAll"})
		return
	}
	var fields map[string]bool
	if !body.ApplyAll {
		fields = make(map[string]bool, len(body.Fields))
		for _, field := range body.Fields {
			switch field {
			case "title", "author", "description", "genre", "publisher", "language", "year", "rating", "cover", "tags":
				fields[field] = true
			default:
				c.JSON(http.StatusBadRequest, gin.H{"error": "未知的应用字段"})
				return
			}
		}
	}
	target, ok := h.scrapeTarget(c)
	if !ok {
		return
	}
	if err := service.PrepareLibraryScrapeWorks([]service.Work{target.Work}); err != nil {
		writeWorkMutationError(c, err)
		return
	}
	meta := service.SelectedMetadata(body.Metadata, fields)
	if body.SkipCover {
		meta.CoverURL = ""
	}
	var tags []string
	if body.ApplyAll || fields["tags"] {
		tags = service.MetadataTagNames(body.Metadata)
	}
	overwrite := body.Overwrite && meta.ManualReplacementAllowed()
	changed, err := service.ApplyScrapedWork(c.Request.Context(), target.Work.ID, meta, tags, overwrite, true)
	var syncSuccess, syncErrors int
	if (err == nil || changed) && !errors.Is(err, service.ErrMetadataProtected) && (body.SyncToVolumes || body.SyncTags && len(tags) > 0) {
		if !body.SyncTags {
			tags = nil
		}
		if !body.SyncToVolumes {
			meta = service.ComicMetadata{}
		}
		var syncErr error
		syncSuccess, syncErrors, syncErr = syncScrapedVolumes(target.ComicIDs, meta, tags, overwrite, body.SyncRating)
		changed = changed || syncSuccess > 0
		err = errors.Join(err, syncErr)
	}
	err = service.MetadataOutcome(changed, err)
	status := service.MetadataStatus(err)
	message := ""
	if err != nil {
		message = strings.ReplaceAll(err.Error(), "\n", "；")
	}
	completeWorkMutation(c, gin.H{
		"success": status == "success", "workId": target.Work.ID, "changed": changed,
		"status": status, "message": message, "syncSuccess": syncSuccess, "syncErrors": syncErrors,
	})
}

func (h *WorkHandler) AIRecognize(c *gin.Context) {
	target, ok := h.scrapeTarget(c)
	if !ok {
		return
	}
	if store.IsDrive115Library(target.Work.LibraryID) || len(target.ComicIDs) > 0 && store.IsDrive115Comic(target.ComicIDs[0]) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "115 作品不读取原件，请使用按标题检索的批量刮削"})
		return
	}
	if len(target.ComicIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Work has no readable units"})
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
		c.JSON(http.StatusBadRequest, gin.H{"error": "AI is not configured"})
		return
	}
	firstComic, err := store.GetComicByID(target.ComicIDs[0])
	if err != nil || firstComic == nil || firstComic.DriveUnavailable || store.IsDrive115Library(firstComic.LibraryID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "First readable unit is unavailable"})
		return
	}
	var coverData []byte
	if data, _, _, thumbnailErr := service.GetComicThumbnail(firstComic.ID); thumbnailErr == nil {
		coverData = data
	}
	pageImages := make([][]byte, 0, 2)
	for page := 0; page < 2; page++ {
		image, imageErr := service.GetPageImage(firstComic.ID, page)
		if imageErr == nil && image != nil && len(image.Data) > 0 {
			pageImages = append(pageImages, image.Data)
		}
	}
	if len(coverData) == 0 && len(pageImages) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unable to load readable unit images"})
		return
	}
	recognized, err := service.AIRecognizeComicContent(cfg, coverData, pageImages, lang)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "AI recognition failed: " + err.Error()})
		return
	}
	meta, err := service.AICompleteMetadata(cfg, firstComic.Filename, target.Work.Title, coverData, lang)
	if err != nil {
		log.Printf("[works] AI metadata completion failed for %s: %v", target.Work.ID, err)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "recognized": recognized, "metadata": meta})
}
