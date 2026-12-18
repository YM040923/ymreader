package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func (h *WorkHandler) RemoveFiles(c *gin.Context) {
	var req struct {
		Files                 []service.WorkFileSelection `json:"files"`
		DeleteFiles           *bool                       `json:"deleteFiles"`
		ConfirmExpandedDelete bool                        `json:"confirmExpandedDelete"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.DeleteFiles == nil || len(req.Files) == 0 || len(req.Files) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择 1 至 500 个独立文件并明确是否删除原件"})
		return
	}
	id := c.Param("id")
	catalog, err := h.readCatalog(c, &store.WorkShelfQuery{WorkID: id, Limit: 1})
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	work := catalog.ByID[id]
	if work == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到作品"})
		return
	}
	allowed, err := store.UserCanManageLibrary(getUserID(c), work.LibraryID)
	if err != nil || !allowed {
		c.JSON(http.StatusForbidden, gin.H{"error": "没有此书库的管理权限"})
		return
	}
	result, err := service.RemoveSelectedWorkFiles(*work, req.Files, *req.DeleteFiles, req.ConfirmExpandedDelete)
	switch {
	case errors.Is(err, service.ErrWorkDeleteScopeExpanded):
		c.JSON(http.StatusConflict, gin.H{"code": "delete_scope_expanded", "error": "所选文件跨目录，请核对全部路径后再次确认"})
		return
	case errors.Is(err, service.ErrFileSelectionChanged), errors.Is(err, service.ErrScanExclusionBusy):
		c.JSON(http.StatusConflict, gin.H{"code": "selection_unavailable", "error": err.Error()})
		return
	}
	resetWorkCatalogCache()
	if err != nil {
		code := "work_delete_failed"
		if result.DeletedCount > 0 {
			code = "work_delete_partial"
		}
		message := "文件处理失败，请先刷新并核对服务器上的文件"
		if len(result.FileErrors) > 0 || int64(result.DeletedFiles) > result.DeletedCount {
			message = err.Error()
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": code, "error": message,
			"deletedCount": result.DeletedCount, "deletedFiles": result.DeletedFiles})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "deletedCount": result.DeletedCount, "deletedFiles": result.DeletedFiles,
		"workRemoved": int(result.DeletedCount) == len(service.PhysicalComicIDs(*work))})
}
