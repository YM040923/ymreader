package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
)

func (h *ComicHandler) RefreshFile(c *gin.Context) {
	result, err := service.RefreshComicFile(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "无法重新读取文件，请检查书库挂载及文件是否完整"})
		return
	}
	resetWorkCatalogCache()
	c.JSON(http.StatusOK, result)
}

func (h *WorkHandler) RefreshFiles(c *gin.Context) {
	targets, ok := h.requireManageTargets(c, []string{c.Param("id")})
	if !ok {
		return
	}
	ids := targets[0].ComicIDs
	if len(ids) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "作品没有可刷新的文件"})
		return
	}
	var refreshed, updated, failed int
	for _, id := range ids {
		if c.Request.Context().Err() != nil {
			resetWorkCatalogCache()
			c.JSON(http.StatusGatewayTimeout, gin.H{"error": "刷新已中断，请重新打开作品核对已更新的文件", "refreshed": refreshed})
			return
		}
		result, err := service.RefreshComicFile(id)
		if err != nil {
			failed++
			continue
		}
		refreshed++
		if result.Changed {
			updated++
		}
	}
	if refreshed == 0 {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "未能读取作品文件，请检查书库挂载及文件是否完整"})
		return
	}
	completeWorkMutation(c, gin.H{"refreshed": refreshed, "updated": updated, "failed": failed})
}
