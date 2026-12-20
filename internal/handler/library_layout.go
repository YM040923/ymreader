package handler

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func layoutError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.JSON(http.StatusNotFound, gin.H{"error": "书库或快照不存在"})
	case errors.Is(err, store.ErrLayoutChanged):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrInvalidLayout):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "未能完成书库结构操作，请稍后重试"})
	}
}

func listLibrarySnapshots(c *gin.Context) {
	items, err := store.LibrarySnapshotIndex()
	if err != nil {
		layoutError(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"libraries": items})
}

func getLibraryLayout(c *gin.Context) {
	id := c.Param("id")
	library, err := store.GetLibraryByID(id)
	if err != nil {
		layoutError(c, err)
		return
	}
	if library == nil {
		layoutError(c, sql.ErrNoRows)
		return
	}
	layouts, err := store.LibraryLayouts()
	if err != nil {
		layoutError(c, err)
		return
	}
	snapshots, err := store.LayoutSnapshots(id)
	if err != nil {
		layoutError(c, err)
		return
	}
	layout := layouts[id]
	if layout.EditionScope == "" {
		layout.EditionScope = "directory"
	}
	c.Header("Cache-Control", "private, no-store")
	var folders []service.FolderInfo
	if library.Type != "novel" {
		folders, err = service.LibraryFolders(id, layout)
		if err != nil {
			layoutError(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"depth": layout.Depth, "editionScope": layout.EditionScope, "snapshots": snapshots, "folderRules": layout.FolderRules, "folders": folders})
}

func exportLibraryLayout(c *gin.Context) {
	snapshot, err := store.ReadLayoutSnapshot(c.Param("id"), c.Param("snapshotId"))
	if err != nil {
		layoutError(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="library-layout.json"`)
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, snapshot)
}

func previewLibraryLayout(c *gin.Context) { processLibraryLayout(c, false) }
func applyLibraryLayout(c *gin.Context)   { processLibraryLayout(c, true) }

func processLibraryLayout(c *gin.Context, apply bool) {
	var request service.LayoutRequest
	if c.ShouldBindJSON(&request) != nil || (apply && request.Token == "") {
		layoutError(c, service.ErrInvalidLayout)
		return
	}
	preview, err := service.ChangeLibraryLayout(c.Param("id"), request, apply)
	if err != nil {
		layoutError(c, err)
		return
	}
	if apply {
		completeWorkMutation(c, gin.H{"success": true})
		return
	}
	c.JSON(http.StatusOK, preview)
}
