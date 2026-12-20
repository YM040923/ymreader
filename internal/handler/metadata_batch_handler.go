package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func (h *MetadataHandler) Batch(c *gin.Context) {
	var body struct {
		Mode        string `json:"mode"`
		Lang        string `json:"lang"`
		UpdateTitle bool   `json:"updateTitle"`
		SkipCover   bool   `json:"skipCover"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(400, gin.H{"error": "invalid request body"})
		return
	}
	if body.Lang == "" {
		body.Lang = "en"
	}
	targets, err := discoverMetadataTargets(c, nil)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to get metadata targets"})
		return
	}
	targets = filterMissingMetadataTargets(targets, body.Mode, body.SkipCover)
	streamStandardMetadataBatch(c, targets, body.Lang, body.UpdateTitle, body.SkipCover)
}

func streamStandardMetadataBatch(c *gin.Context, targets []metadataTarget, lang string, updateTitle, skipCover bool) {
	streamMetadataBatch(c, targets, lang, updateTitle, skipCover, false)
}

func streamMetadataBatch(c *gin.Context, targets []metadataTarget, lang string, updateTitle, skipCover, ai bool) {
	if preferred := config.GetSiteConfig().Language; preferred == "zh-CN" || preferred == "en" {
		lang = preferred
	}
	var cfg service.AIConfig
	if ai {
		cfg = service.LoadAIConfig()
		if !cfg.EnableCloudAI || cfg.CloudAPIKey == "" {
			c.JSON(400, gin.H{"error": "AI not configured"})
			return
		}
	}
	total := len(targets)

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Writer.Flush()
	sendSSE := func(data interface{}) {
		jsonData, _ := json.Marshal(data)
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(jsonData))
		c.Writer.Flush()
	}
	sendSSE(gin.H{"type": "start", "total": total})

	counts := make(map[string]int)
	ctx := c.Request.Context()
	var refs map[string][]metadataReference
	indexed := false
	for index, target := range targets {
		if ctx.Err() != nil {
			return
		}
		progress := metadataProgressEvent(target, index+1, total)
		var source, matchTitle string
		var err error
		target.userID = getUserID(c)
		target.outcome = &metadataOutcome{}
		if target.protected() {
			err = target.protectedReason()
		} else if !canUseMetadataLibrary(target.userID, target.libraryID()) {
			err = service.MetadataWithDetail(service.ErrMetadataProtected, "书库已禁用或无管理权限")
		} else {
			progress["step"], progress["status"] = "search", "running"
			sendSSE(progress)
			if !target.coverOnly && target.Work != nil && store.IsDrive115Library(target.libraryID()) {
				if !indexed {
					refs, indexed = metadataReferences(c), true
				}
				target.local = refs[service.MetadataTitleKey(target.Title, target.Author)]
			}
			if ai {
				source, matchTitle, err = executeAIMetadataTarget(ctx, target, cfg, lang, updateTitle, skipCover)
			} else {
				source, matchTitle, err = executeStandardMetadataTarget(ctx, target, lang, updateTitle, skipCover)
			}
		}
		if target.Work != nil && !target.coverOnly && err != nil && source == "" {
			err = service.MetadataWithDetail(err, service.MetadataWorkGaps(target.LogicalWork, skipCover))
		}
		status := service.MetadataStatus(err)
		counts[status]++
		progress["step"], progress["status"] = "done", status
		progress["source"], progress["matchTitle"] = source, matchTitle
		detail := target.outcome.detail
		if detail != "" {
			progress["searchDetail"] = detail
		}
		if len(target.outcome.fields) > 0 {
			progress["fieldSources"] = target.outcome.fields
			if target.outcome.fields["封面"] != "" {
				progress["coverUrl"] = store.BuildLogicalWorkCoverURL(target.EntityID)
			}
		}
		if err != nil {
			message := err.Error()
			if detail != "" {
				message = strings.Replace(message, "；"+detail, "", 1)
			}
			progress["message"] = message
		}
		sendSSE(progress)
	}
	sendSSE(gin.H{"type": "complete", "total": total, "success": counts["success"], "failed": counts["failed"],
		"partial": counts["warning"], "skipped": counts["skipped"]})
}

// POST /api/metadata/translate-batch — SSE stream（多引擎支持）
func (h *MetadataHandler) TranslateBatch(c *gin.Context) {
	var body struct {
		TargetLang string                  `json:"targetLang"`
		Engine     service.TranslateEngine `json:"engine"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.TargetLang == "" {
		c.JSON(400, gin.H{"error": "targetLang is required"})
		return
	}

	targets, err := discoverMetadataTargets(c, nil)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to get metadata targets"})
		return
	}
	total := len(targets)

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Writer.Flush()

	sendSSE := func(data interface{}) {
		jsonData, _ := json.Marshal(data)
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(jsonData))
		c.Writer.Flush()
	}
	sendSSE(gin.H{"type": "start", "total": total})

	translated, skipped, failed := 0, 0, 0
	for index, target := range targets {
		progress := metadataProgressEvent(target, index+1, total)
		result, translateErr := translateMetadataTarget(target, body.TargetLang, body.Engine)
		if translateErr != nil {
			progress["status"] = "failed"
			progress["error"] = translateErr.Error()
			sendSSE(progress)
			failed++
			continue
		}
		if result == nil || len(result.Fields) == 0 {
			progress["status"] = "skipped"
			sendSSE(progress)
			skipped++
			continue
		}
		if applyErr := applyMetadataTranslation(target, result.Fields); applyErr != nil {
			progress["status"] = "failed"
			progress["error"] = applyErr.Error()
			sendSSE(progress)
			failed++
			continue
		}
		progress["status"] = "translated"
		progress["engine"] = string(result.Engine)
		progress["cached"] = result.Cached
		sendSSE(progress)
		translated++
	}

	sendSSE(gin.H{
		"type":       "done",
		"total":      total,
		"translated": translated,
		"skipped":    skipped,
		"failed":     failed,
	})
}

// GET /api/metadata/stats — 元数据统计概览
func (h *MetadataHandler) Stats(c *gin.Context) {
	targets, err := discoverMetadataTargets(c, nil)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to get metadata targets"})
		return
	}
	withMeta, missing := 0, 0
	for _, target := range targets {
		if metadataTargetMissing(target) {
			missing++
		} else {
			withMeta++
		}
	}
	c.JSON(200, gin.H{"total": len(targets), "withMetadata": withMeta, "missing": missing})
}

func executeStandardMetadataTarget(ctx context.Context, target metadataTarget, lang string, updateTitle, skipCover bool) (string, string, error) {
	return executeMetadataTarget(ctx, target, nil, lang, updateTitle, skipCover)
}

func executeAIMetadataTarget(ctx context.Context, target metadataTarget, cfg service.AIConfig, lang string, updateTitle, skipCover bool) (string, string, error) {
	return executeMetadataTarget(ctx, target, &cfg, lang, updateTitle, skipCover)
}

func executeMetadataTarget(ctx context.Context, target metadataTarget, ai *service.AIConfig, lang string, updateTitle, skipCover bool) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if target.protected() {
		return "", "", target.protectedReason()
	}
	if comic := target.Comic; comic != nil && !target.cloud() && strings.EqualFold(filepath.Ext(comic.Filename), ".epub") {
		if file, err := service.GlobalFileResolver.ResolveContentPath(comic.ID); err == nil && file.AbsolutePath != "" {
			if meta, err := service.ExtractEpubMetadata(file.AbsolutePath); err == nil && meta != nil && meta.Title != "" {
				_, err = service.ApplyAutomaticComicMetadata(comic.ID, *meta, lang, updateTitle, skipCover)
				return "epub_opf", meta.Title, err
			}
		}
	}
	query := metadataTargetSearchQuery(target)
	if query == "" || target.cloud() && (strings.ContainsAny(query, `\/`) || strings.ContainsAny(query, "\r\n")) {
		return "", "", service.MetadataWithDetail(service.ErrNoTrustedMetadata, "没有可安全检索的作品标题")
	}
	if target.ContentType != "novel" {
		if err := service.CheckAutomaticMetadataSources(target.libraryID()); err != nil {
			return "", "", err
		}
	}
	if target.Work != nil && target.cloud() && len(metadataFiles(target.userID, target.libraryID(), service.PhysicalComicIDs(*target.Work))) == 0 {
		return "", "", service.MetadataWithDetail(service.ErrMetadataProtected, "115 作品已不可用")
	}
	if target.coverOnly {
		if skipCover || target.Work == nil || !service.CanApplyWorkCover(target.LogicalWork, false) {
			return "", "", service.ErrMetadataProtected
		}
		if err := waitMetadataRateLimit(ctx); err != nil {
			return "", "", err
		}
		report, err := service.SearchWorkCover(ctx, *target.Work, target.LogicalWork, lang)
		if err != nil {
			return "", "", err
		}
		return resolveMetadataResults(ctx, target, report, nil, lang, false, false)
	}
	if len(target.local) > 0 {
		prefs, err := service.LoadMetadataSources()
		if err != nil {
			return "", "", err
		}
		if patch, ok := target.verifiedLocal(prefs, service.ComicMetadata{}); ok && prefs.IsFirstSource(target.libraryID(), patch.Source) && service.LocalMetadataCompletes(target.LogicalWork, patch, skipCover) {
			return applyMetadataMatch(ctx, target, patch, lang, false, skipCover, "已核验同作资料，未请求在线源")
		}
	}
	if err := waitMetadataRateLimit(ctx); err != nil {
		return "", "", err
	}
	var identity service.ComicMetadata
	if target.Work != nil {
		identity = target.Work.MetadataMatchTarget()
	} else if target.Comic != nil {
		identity = service.ComicMatchTarget(target.Comic)
	}
	search := func(q string) (service.MetadataSearchReport, error) {
		return service.SearchMetadataForTarget(ctx, q, target.libraryID(), lang, target.ContentType, identity, target.LogicalWork, skipCover, target.Work)
	}
	report, err := search(query)
	if err != nil {
		return "", "", err
	}
	// Only a local AI batch may use images to retry an empty search; never override a rejected match.
	if ai != nil && target.Work != nil && !target.cloud() && report.EmptyWithoutErrors() && ctx.Err() == nil {
		id := target.Work.RepresentativeComicID
		if id != "" && !store.IsDrive115Comic(id) && len(metadataFiles(target.userID, target.libraryID(), []string{id})) == 1 {
			cover, _, _, _ := service.GetComicThumbnail(id)
			var pages [][]byte
			for page := 0; page < 2 && ctx.Err() == nil; page++ {
				if img, readErr := service.GetPageImage(id, page); readErr == nil && img != nil && len(img.Data) > 0 {
					pages = append(pages, img.Data)
				}
			}
			if ctx.Err() != nil {
				return "", "", ctx.Err()
			}
			recognized, recognizeErr := service.AIRecognizeComicContent(*ai, cover, pages, lang)
			if recognizeErr != nil {
				return "", "", errors.New("在线来源无结果，本地封面识别未成功，请检查图片识别能力或手动搜索")
			}
			if recognized != nil && strings.TrimSpace(recognized.Title) != "" && recognized.Title != query {
				if err := waitMetadataRateLimit(ctx); err != nil {
					return "", "", err
				}
				target.recognized = recognized
				report, err = search(recognized.Title)
				if err != nil {
					return "", "", err
				}
			}
		}
	}
	return resolveMetadataResults(ctx, target, report, ai, lang, updateTitle, skipCover)
}

func waitMetadataRateLimit(ctx context.Context) error {
	timer := time.NewTimer(1500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// POST /api/metadata/ai-batch — AI 智能批量刮削 (SSE)
// 115 只按书名检索；本地作品可用图像补查。
func (h *MetadataHandler) AIBatch(c *gin.Context) {
	var body struct {
		Mode        string `json:"mode"`
		Lang        string `json:"lang"`
		UpdateTitle bool   `json:"updateTitle"`
		SkipCover   bool   `json:"skipCover"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(400, gin.H{"error": "invalid request body"})
		return
	}
	if body.Lang == "" {
		body.Lang = "zh"
	}
	targets, err := discoverMetadataTargets(c, nil)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to get metadata targets"})
		return
	}
	targets = filterMissingMetadataTargets(targets, body.Mode, body.SkipCover)
	streamMetadataBatch(c, targets, body.Lang, body.UpdateTitle, body.SkipCover, true)
}

func resolveMetadataResults(ctx context.Context, target metadataTarget, report service.MetadataSearchReport, ai *service.AIConfig, lang string, updateTitle, skipCover bool) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if target.protected() {
		return "", "", service.ErrMetadataProtected
	}
	var local service.ComicMetadata
	if target.EntityType == "work" {
		local = target.Work.MetadataMatchTarget()
	} else if target.Comic != nil {
		local = service.ComicMatchTarget(target.Comic)
	}
	// Recheck authorization and the physical edition after the network wait.
	// This evidence is local to selection; it never enters the search query.
	var prefs service.MetadataSourcePreferences
	var verified service.ComicMetadata
	if len(target.local) > 0 {
		var loadErr error
		prefs, loadErr = service.LoadMetadataSources()
		if loadErr != nil {
			return "", "", loadErr
		}
		verified, _ = target.verifiedLocal(prefs, service.ComicMetadata{})
	}
	match, summary, err := report.Resolve(ctx, local, ai)
	if target.outcome != nil {
		target.outcome.detail = summary
	}
	if err != nil {
		if verified.Source != "" && !errors.Is(err, service.ErrMetadataConflict) &&
			(errors.Is(err, service.ErrMetadataSearchUnavailable) || errors.Is(err, service.ErrNoTrustedMetadata)) {
			why := "在线无可信匹配"
			if errors.Is(err, service.ErrMetadataSearchUnavailable) {
				why = "在线检索不完整"
			}
			detail := why + "，仅采用已核验同作资料"
			if summary != "" {
				detail += "；" + summary
			}
			return applyMetadataMatch(ctx, target, verified, lang, false, skipCover, detail)
		}
		return "", "", service.MetadataWithDetail(err, summary)
	}
	if !target.cloud() && target.recognized != nil {
		service.AddRecognizedMetadataTags(&match, target.recognized)
	}
	if verified.Source != "" {
		prefs.SupplementMetadata(target.libraryID(), &match, verified)
	}
	return applyMetadataMatch(ctx, target, match, lang, updateTitle, skipCover, summary)
}

func applyMetadataMatch(ctx context.Context, target metadataTarget, match service.ComicMetadata, lang string, updateTitle, skipCover bool, summary string) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if target.protected() || target.userID != "" && !canUseMetadataLibrary(target.userID, target.libraryID()) {
		return "", "", target.protectedReason()
	}
	if target.outcome != nil {
		target.outcome.detail = summary
	}
	matchTitle := match.Title
	if !updateTitle {
		match.Title = ""
	}
	var err error
	if target.EntityType == "work" {
		if target.EntityID != target.Work.ID {
			return "", "", service.ErrMetadataProtected
		}
		if target.LogicalWork == nil {
			if err := service.PrepareLibraryScrapeWorks([]service.Work{*target.Work}); err != nil {
				return "", "", err
			}
		}
		row, readErr := store.GetLogicalWork(target.EntityID)
		if readErr != nil {
			return "", "", fmt.Errorf("无法复核作品资料")
		}
		if row == nil || row.LibraryID != target.libraryID() || service.MetadataWorkProtected(row) ||
			row.Title != "" && row.Title != target.Title || row.Author != target.Work.Author || !sameMetadataYear(row.Year, target.Work.Year) {
			return "", "", service.MetadataWithDetail(service.ErrMetadataProtected, "检索期间作品资料已变化")
		}
		if target.cloud() && len(metadataFiles(target.userID, row.LibraryID, service.PhysicalComicIDs(*target.Work))) == 0 {
			return "", "", service.MetadataWithDetail(service.ErrMetadataProtected, "115 作品已不可用")
		}
		if target.coverOnly {
			if skipCover || !service.CanApplyWorkCover(row, false) {
				return "", "", service.ErrMetadataProtected
			}
			match, err = match.OnlyCover()
			if err != nil {
				return "", matchTitle, err
			}
		}
		err = service.ApplyWorkMetadataContext(ctx, *target.Work, skipCover || target.Work.CoverLocked, match)
		if !target.coverOnly {
			err = service.WorkScrapeOutcome(target.EntityID, skipCover, err)
		}
		if target.outcome != nil && (err == nil || errors.Is(err, service.ErrMetadataPartial)) {
			if after, readErr := store.GetLogicalWork(target.EntityID); readErr == nil && after != nil {
				target.outcome.fields = changedWorkSources(row, after, match)
			}
		}
	} else {
		_, err = service.ApplyAutomaticComicMetadata(target.EntityID, match, lang, updateTitle, skipCover)
	}
	return match.Source, matchTitle, service.MetadataWithDetail(err, summary)
}

func changedWorkSources(before, after *store.LogicalWork, match service.ComicMetadata) map[string]string {
	fields := make(map[string]string)
	add := func(name string, changed bool) {
		if !changed {
			return
		}
		fields[name] = match.Source
		if source := match.FieldSources[name]; source != "" {
			fields[name] = source
		}
	}
	add("书名", before.Title != after.Title && after.Title == match.Title)
	add("作者", before.Author != after.Author && after.Author == strings.TrimSpace(match.Author))
	add("题材", before.Genre != after.Genre && after.Genre == strings.TrimSpace(match.Genre))
	add("简介", before.Description != after.Description && after.Description == strings.TrimSpace(match.Description))
	add("出版社", before.Publisher != after.Publisher && after.Publisher == strings.TrimSpace(match.Publisher))
	add("语言", before.Language != after.Language && after.Language == strings.TrimSpace(match.Language))
	add("年份", before.Year == nil && after.Year != nil && sameMetadataYear(after.Year, match.Year))
	add("评分", before.ExternalRating == nil && after.ExternalRating != nil && match.ExternalRating != nil && *after.ExternalRating == *match.ExternalRating)
	add("封面", before.CoverURL != after.CoverURL && match.CoverURL != "")
	return fields
}

func sameMetadataYear(a, b *int) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// GET /api/metadata/library — 书库管理列表（带元数据状态过滤）
