package handler

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type recommendationReasonInput struct {
	ID      string   `json:"id"`
	WorkID  string   `json:"workId"`
	Reasons []string `json:"reasons"`
}

// Resolve metadata server-side. A client-supplied work ID is never proof of
// access to a file, and an accessible but unrelated file cannot stand in for it.
func recommendationReasonItems(c *gin.Context, inputs []recommendationReasonInput) ([]service.RecommendationItem, []string, bool) {
	uid := getUserID(c)
	if uid == "" {
		c.JSON(401, gin.H{"error": "Unauthorized"})
		return nil, nil, false
	}
	libraryIDs, err := recommendationLibraryIDs(c)
	if err != nil {
		writeWorkReadError(c, err)
		return nil, nil, false
	}
	query := store.ComicListOptions{UserID: uid, LibraryIDs: libraryIDs, FilterLibraryIDs: true}
	ids := make([]string, len(inputs))
	for i, input := range inputs {
		ids[i] = input.ID
	}
	if len(ids) == 0 || len(ids) > 10 || len(uniqueStrings(ids)) != len(ids) {
		c.JSON(400, gin.H{"error": "Expected 1 to 10 distinct comic IDs"})
		return nil, nil, false
	}
	// Batch-check every physical ID against the same enabled, accessible
	// libraries as GET. Missing and inaccessible files are indistinguishable.
	files, err := store.GetWorkPageComics(query, ids)
	if err != nil {
		writeWorkReadError(c, err)
		return nil, nil, false
	}
	byID := make(map[string]*store.ComicListItem, len(files))
	for i := range files {
		byID[files[i].ID] = &files[i]
	}
	var catalog *workCatalog
	items := make([]service.RecommendationItem, len(inputs))
	for i, input := range inputs {
		file := byID[input.ID]
		if file == nil {
			c.JSON(403, gin.H{"error": "Recommendation not accessible"})
			return nil, nil, false
		}
		// Short, unique slots avoid fuzzy matching of long, overlapping file
		// IDs in the provider response. Never map reasons by map iteration order.
		items[i] = service.RecommendationItem{
			ID: strconv.Itoa(i), Title: file.Title, Author: file.Author, Genre: file.Genre, Reasons: input.Reasons,
		}
		if input.WorkID == "" {
			continue // novels and existing file clients
		}
		if catalog == nil {
			catalog, err = readScopedWorkCatalog(uid, libraryIDs, true, nil)
			if err != nil {
				writeWorkReadError(c, err)
				return nil, nil, false
			}
		}
		work := catalog.ByID[input.WorkID]
		if work == nil || work.LibraryID != file.LibraryID {
			c.JSON(403, gin.H{"error": "Recommendation not accessible"})
			return nil, nil, false
		}
		view := service.ProjectEditions(*work, "", "")
		rep := service.RecommendationRepresentative(&view)
		if rep == nil || rep.ComicID != input.ID {
			c.JSON(409, gin.H{"error": "Recommendation changed; refresh and retry"})
			return nil, nil, false
		}
		items[i].Title, items[i].Author, items[i].Genre = work.Title, work.Author, work.Genre
	}

	var favorites []string
	if catalog != nil {
		for _, work := range catalog.visibleWorks() {
			if work.IsFavorite {
				favorites = append(favorites, work.Title)
				if len(favorites) == 5 {
					break
				}
			}
		}
		query.ContentType = "novel"
	}
	if len(favorites) < 5 {
		query.FavoritesOnly, query.PageSize = true, 5-len(favorites)
		query.SortBy, query.SortOrder = "lastReadAt", "desc"
		if result, err := store.GetAllComics(query); err == nil {
			for _, file := range result.Comics {
				favorites = append(favorites, file.Title)
			}
		}
	}
	return items, favorites, true
}

func recommendationReasonMap(inputs []recommendationReasonInput, slots map[string]string) map[string]string {
	reasons := make(map[string]string, len(inputs))
	for i, input := range inputs {
		if reason := strings.TrimSpace(slots[strconv.Itoa(i)]); reason != "" {
			reasons[input.ID] = reason
		}
	}
	return reasons
}

func (h *AIHandler) GenerateRecommendationReasons(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	var body struct {
		TargetLang string                      `json:"targetLang"`
		Items      []recommendationReasonInput `json:"items"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(400, gin.H{"error": "invalid request body"})
		return
	}
	if body.TargetLang == "" {
		body.TargetLang = "zh"
	}
	items, favorites, ok := recommendationReasonItems(c, body.Items)
	if !ok {
		return
	}
	cfg := service.LoadAIConfig()
	if !cfg.EnableCloudAI || cfg.CloudAPIKey == "" {
		c.JSON(400, gin.H{"error": "AI not configured"})
		return
	}
	slots, err := service.GenerateRecommendationReasons(cfg, items, favorites, body.TargetLang)
	reasons := recommendationReasonMap(body.Items, slots)
	if err != nil || len(reasons) == 0 {
		c.JSON(502, gin.H{"error": "Failed to generate recommendation reasons"})
		return
	}
	c.JSON(200, gin.H{"success": true, "reasons": reasons})
}

// ============================================================
// Phase 2-3: Prompt 模板管理 API
// ============================================================

// GET /api/ai/prompts — 获取 prompt 模板
func (h *AIHandler) GetPromptTemplates(c *gin.Context) {
	templates := service.LoadPromptTemplates()
	defaults := service.GetDefaultPromptTemplates()
	c.JSON(200, gin.H{
		"templates": templates,
		"defaults":  defaults,
	})
}

// PUT /api/ai/prompts — 保存自定义 prompt 模板
func (h *AIHandler) UpdatePromptTemplates(c *gin.Context) {
	var templates service.PromptTemplates
	if err := c.ShouldBindJSON(&templates); err != nil {
		c.JSON(400, gin.H{"error": "invalid request body"})
		return
	}
	if err := service.SavePromptTemplates(templates); err != nil {
		c.JSON(500, gin.H{"error": "Failed to save prompt templates"})
		return
	}
	c.JSON(200, gin.H{"success": true})
}

// DELETE /api/ai/prompts — 重置 prompt 模板为默认
func (h *AIHandler) ResetPromptTemplates(c *gin.Context) {
	_ = service.ResetPromptTemplates()
	c.JSON(200, gin.H{
		"success":  true,
		"defaults": service.GetDefaultPromptTemplates(),
	})
}
