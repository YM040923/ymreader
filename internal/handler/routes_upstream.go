package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/middleware"
)

// Only the alternate base URL translates Android's series and chapter protocol.
func registerUpstreamRoutes(api *gin.RouterGroup) {
	registerHealthRoutes(api)
	auth := NewAuthHandler()
	api.GET("/auth/me", auth.Me)
	api.POST("/auth/login", middleware.RateLimitAuth(), auth.Login)
	api.POST("/auth/logout", auth.Logout)
	settings := NewSettingsHandler()
	api.GET("/site-settings", settings.GetSettings)
	api.GET("/site-settings/icon", settings.GetIcon)

	read := api.Group("", middleware.AuthRequired())
	read.GET("/comics", upstreamBooks)
	read.GET("/series", upstreamSeriesList)
	read.GET("/series/:id", upstreamSeriesDetail)
	read.GET("/libraries/accessible", upstreamLibraries)
	read.GET("/libraries/:id/directories", NewLibraryHandler().ListWorkDirectories)
	read.GET("/tags", NewTagHandler().ListTags)
	read.GET("/categories", NewCategoryHandler().ListCategories)
	read.GET("/ai/status", NewAIHandler().Status)
	read.GET("/groups", upstreamGroups)
	read.GET("/groups/comic-map", upstreamGroups)
	read.GET("/groups/:id", upstreamGroups)
	read.GET("/recommendations", NewRecommendationHandler().GetRecommendations)
	stats := NewStatsHandler()
	read.GET("/stats", stats.GetStats)
	read.GET("/stats/enhanced", stats.GetEnhancedStats)
	read.GET("/stats/yearly", stats.GetYearlyReport)
	read.GET("/history", stats.GetHistory)
	read.GET("/goals", NewGoalHandler().GetGoalProgress)
	read.POST("/reading/:id/activity", upstreamActivity)

	books := read.Group("/comics/:id")
	books.GET("", upstreamDetail)
	books.GET("/thumbnail", upstreamThumbnail)
	books.GET("/pages", upstreamPages)
	books.GET("/page/:pageIndex", upstreamPage)
	books.GET("/download", upstreamDownload)
	books.POST("/warmup", upstreamWarmup)
	books.POST("/warmup-done", upstreamPhysical(NewImageHandler().WarmupDone))
	books.PUT("/progress", upstreamProgress)
	books.PUT("/favorite", upstreamFavorite)
	books.PUT("/rating", upstreamPhysical(NewComicHandler().UpdateRating))
	books.PUT("/reading-status", upstreamStatus)
	img := NewImageHandler()
	books.GET("/pdf", img.GetPdfFile)
	books.GET("/pdf-range", img.GetPdfRangeFile)
	books.GET("/chapter/:chapterIndex", img.GetChapterContentConfigured)
	books.GET("/search", img.SearchNovel)
	books.GET("/epub-resource/*resourcePath", img.GetEpubResource)
}
