package handler

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
)

func (h *ImageHandler) SearchNovel(c *gin.Context) {
	comicID := c.Param("id")
	if err := checkComicAccess(c, comicID); err != nil {
		return
	}
	if len(c.Request.URL.RawQuery) > 4096 {
		c.JSON(http.StatusRequestURITooLong, gin.H{"error": "搜索请求过长"})
		return
	}
	limit := 0
	if raw, ok := c.GetQuery("limit"); ok {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit 必须为正整数"})
			return
		}
		limit = n
	}
	result, err := service.SearchNovel(c.Request.Context(), comicID, c.Query("q"), limit)
	switch err {
	case nil:
		c.JSON(http.StatusOK, result)
	case context.Canceled, context.DeadlineExceeded:
		c.JSON(http.StatusRequestTimeout, gin.H{"error": "搜索已取消或超时"})
	case service.ErrEmptyNovelQuery, service.ErrInvalidNovelQuery, service.ErrNotNovel:
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case service.ErrNovelUnavailable:
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": service.ErrNovelExtraction.Error()})
	}
}
