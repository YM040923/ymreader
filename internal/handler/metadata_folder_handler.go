package handler

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// GET /api/metadata/folder-tree — 文件夹树形结构（带元数据状态）
func (h *MetadataHandler) FolderTree(c *gin.Context) {
	tree, err := store.GetMetadataFolderTree()
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to get folder tree"})
		return
	}
	c.JSON(200, tree)
}

// Select using physical paths, then resolve to the same deduplicated Works
// and novel rows as the rest of the batch API. Never open an archive here.
func (h *MetadataHandler) BatchFolder(c *gin.Context) {
	var body struct {
		FolderPath string `json:"folderPath"`
		Mode       string `json:"mode"`
		Scope      string `json:"scope"`
		Lang       string `json:"lang"`
		SkipCover  bool   `json:"skipCover"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.FolderPath == "" {
		c.JSON(400, gin.H{"error": "folderPath is required"})
		return
	}
	if body.Lang == "" {
		body.Lang = "en"
	}
	allComics, err := store.GetAllComicIDsAndFilenames()
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to get comics"})
		return
	}
	selections := make([]metadataTargetSelection, 0)
	for _, comic := range allComics {
		if strings.HasPrefix(comic.Filename, body.FolderPath+"/") || comic.Filename == body.FolderPath {
			selections = append(selections, metadataTargetSelection{ID: comic.ID, EntityType: "comic"})
		}
	}
	targets, err := discoverMetadataTargets(c, selections)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to resolve metadata targets"})
		return
	}
	targets = filterMissingMetadataTargets(targets, body.Scope, body.SkipCover)
	streamMetadataBatch(c, targets, body.Lang, false, body.SkipCover, body.Mode == "ai")
}
