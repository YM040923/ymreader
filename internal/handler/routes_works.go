package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/middleware"
)

func registerWorkRoutes(api *gin.RouterGroup) {
	handler := NewWorkHandler()
	metadata := NewMetadataHandler()
	works := api.Group("/works")
	works.Use(middleware.AuthRequired())
	{
		works.GET("", handler.List)
		works.GET("/tags", handler.TagStats)
		works.GET("/categories", handler.CategoryStats)
		works.POST("/batch", handler.Batch)
		works.PUT("/reorder", handler.Reorder)
		works.POST("/merge", handler.Merge)
		works.POST("/backfill-chapter-titles", middleware.ScraperRequired(), handler.BackfillAllChapterTitles)
		works.POST("/:id/refresh-files", handler.RefreshFiles)
		works.POST("/:id/remove-files", handler.RemoveFiles)
		works.POST("/:id/split", handler.Split)
		works.POST("/:id/restore-auto", handler.RestoreAuto)
		works.POST("/:id/undo-last", handler.UndoLast)
		works.POST("/:id/backfill-chapter-titles", middleware.ScraperRequired(), handler.BackfillChapterTitles)
		works.GET("/:id/units", handler.Units)
		works.PUT("/:id/favorite", handler.SetFavorite)
		works.PUT("/:id/rating", handler.SetRating)
		works.PUT("/:id/reading-status", handler.SetReadingStatus)
		works.PUT("/:id/tags", handler.SetTags)
		works.PUT("/:id/categories", handler.SetCategories)
		works.GET("/:id/cover", handler.Cover)
		works.HEAD("/:id/cover", handler.Cover)
		works.PUT("/:id/cover", handler.UpdateCover)
		works.PUT("/:id/metadata", handler.UpdateMetadata)
		works.POST("/:id/scrape-metadata", middleware.ScraperRequired(), handler.ScrapeMetadata)
		works.POST("/:id/apply-metadata", middleware.ScraperRequired(), handler.ApplyScrapedMetadata)
		works.POST("/:id/translate-metadata", middleware.AdminRequired(), metadata.TranslateWork)
		works.POST("/:id/ai-recognize", middleware.ScraperRequired(), handler.AIRecognize)
		works.DELETE("/:id", handler.Delete)
		works.GET("/:id", handler.Get)
	}
}
