package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func (h *MetadataHandler) Sources(c *gin.Context) {
	prefs, err := service.LoadMetadataSources()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取刮削源设置失败"})
		return
	}
	c.JSON(http.StatusOK, prefs)
}

func (h *MetadataHandler) UpdateSources(c *gin.Context) {
	var body struct {
		LibraryID string                   `json:"libraryId"`
		Inherit   bool                     `json:"inherit"`
		Sources   []service.MetadataSource `json:"sources"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.LibraryID) != body.LibraryID || strings.Contains(body.LibraryID, ",") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的刮削源设置"})
		return
	}
	if body.LibraryID != "" {
		lib, err := store.GetLibraryByID(body.LibraryID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取书库失败"})
			return
		}
		if lib == nil || lib.Type == "novel" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请选择漫画或混合书库"})
			return
		}
	}
	prefs, err := service.SaveMetadataSources(body.LibraryID, body.Inherit, body.Sources)
	if errors.Is(err, service.ErrInvalidMetadataSources) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存刮削源设置失败"})
		return
	}
	c.JSON(http.StatusOK, prefs)
}
