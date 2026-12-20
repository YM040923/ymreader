package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/middleware"
)

func registerLibraryRoutes(api *gin.RouterGroup) {
	// Library management routes (admin only)
	// ============================================================
	library := NewLibraryHandler()

	libraryGroup := api.Group("/admin/libraries")
	libraryGroup.Use(middleware.AdminRequired())
	libraryGroup.Use(middleware.LibraryTypeGuard())
	{
		libraryGroup.GET("", reconcileOwnershipBeforeList(), library.ListLibraries)
		libraryGroup.POST("", library.CreateLibrary)
		libraryGroup.PUT("/order", library.ReorderLibraries)
		libraryGroup.GET("/ownership-preview", library.OwnershipPreview)
		libraryGroup.POST("/ownership-reconcile", library.ReconcileOwnership)
		libraryGroup.PUT("/:id", library.UpdateLibrary)
		libraryGroup.DELETE("/:id", library.DeleteLibrary)
		libraryGroup.POST("/:id/scan", reconcileOwnershipAfterScan(), library.ScanLibrary)
		libraryGroup.POST("/:id/scrape", middleware.ScraperRequired(), library.ScrapeLibrary)
		libraryGroup.POST("/:id/delete-preview", library.DeletePreview)
		libraryGroup.GET("/layout-snapshots", listLibrarySnapshots)
		libraryGroup.GET("/:id/layout", getLibraryLayout)
		libraryGroup.POST("/:id/layout/preview", previewLibraryLayout)
		libraryGroup.POST("/:id/layout/apply", applyLibraryLayout)
		libraryGroup.GET("/:id/layout/snapshots/:snapshotId", exportLibraryLayout)
	}

	// Accessible libraries for the current user (any logged-in user)
	accessibleGroup := api.Group("/libraries")
	accessibleGroup.Use(middleware.AuthRequired())
	{
		accessibleGroup.GET("/accessible", reconcileOwnershipBeforeList(), library.ListAccessibleLibraries)
		accessibleGroup.GET("/:id/directories", library.ListWorkDirectories)
		accessibleGroup.POST("/:id/scan", reconcileOwnershipAfterScan(), library.ScanLibrary)
		accessibleGroup.POST("/:id/scrape", middleware.ScraperRequired(), library.ScrapeLibrary)
	}

	// User library access management (admin only)
	userLibraryGroup := api.Group("/admin/users")
	userLibraryGroup.Use(middleware.AdminRequired())
	{
		userLibraryGroup.GET("/:id/library-access", library.GetUserLibraryAccess)
		userLibraryGroup.PUT("/:id/library-access", library.SetUserLibraryAccess)
	}
}
