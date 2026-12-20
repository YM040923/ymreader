package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func (h *MetadataHandler) BatchSelected(c *gin.Context) {
	var body struct {
		ComicIDs []string `json:"comicIds"`
		Targets  []struct {
			ID         string `json:"id"`
			EntityType string `json:"entityType"`
		} `json:"targets"`
		Lang        string `json:"lang"`
		UpdateTitle bool   `json:"updateTitle"`
		Mode        string `json:"mode"`
		SkipCover   bool   `json:"skipCover"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || (len(body.ComicIDs) == 0 && len(body.Targets) == 0) {
		c.JSON(400, gin.H{"error": "comicIds or targets required"})
		return
	}
	if body.Lang == "" {
		body.Lang = "en"
	}
	selections := make([]metadataTargetSelection, 0, len(body.ComicIDs)+len(body.Targets))
	for _, id := range body.ComicIDs {
		selections = append(selections, metadataTargetSelection{ID: id, EntityType: "comic"})
	}
	for _, target := range body.Targets {
		selections = append(selections, metadataTargetSelection{ID: target.ID, EntityType: target.EntityType})
	}
	targets, err := discoverMetadataTargets(c, selections)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to resolve metadata targets"})
		return
	}
	if len(targets) == 0 {
		c.JSON(400, gin.H{"error": "No valid metadata targets found"})
		return
	}
	streamMetadataBatch(c, targets, body.Lang, body.UpdateTitle, body.SkipCover, body.Mode == "ai")
}

// POST /api/metadata/clear — 清除选中项的元数据
func (h *MetadataHandler) ClearMetadata(c *gin.Context) {
	var body struct {
		ComicIDs []string `json:"comicIds"`
		Targets  []struct {
			ID         string `json:"id"`
			EntityType string `json:"entityType"`
		} `json:"targets"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || (len(body.ComicIDs) == 0 && len(body.Targets) == 0) {
		c.JSON(400, gin.H{"error": "comicIds or targets required"})
		return
	}

	selections := make([]metadataTargetSelection, 0, len(body.ComicIDs)+len(body.Targets))
	for _, id := range body.ComicIDs {
		selections = append(selections, metadataTargetSelection{ID: id, EntityType: "comic"})
	}
	for _, target := range body.Targets {
		selections = append(selections, metadataTargetSelection{ID: target.ID, EntityType: target.EntityType})
	}
	targets, err := discoverMetadataTargets(c, selections)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to resolve metadata targets"})
		return
	}

	cleared := 0
	for _, target := range targets {
		if target.EntityType == "work" {
			if err := store.ClearLogicalWorkMetadata(target.EntityID); err == nil {
				cleared++
			}
			continue
		}
		err := store.UpdateComicFields(target.EntityID, map[string]interface{}{
			"author":         "",
			"publisher":      "",
			"year":           nil,
			"description":    "",
			"genre":          "",
			"language":       "",
			"metadataSource": "",
			"coverImageUrl":  "",
		})
		if err == nil {
			cleared++
		}
	}

	resetWorkCatalogCache()
	c.JSON(200, gin.H{"success": true, "cleared": cleared})
}

// POST /api/metadata/batch-rename — 批量重命名书籍标题
