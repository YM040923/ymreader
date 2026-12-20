package handler

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// ImageHandler handles all image-serving API endpoints.
// checkComicAccess 验证当前用户是否有权访问指定漫画（canView）。
// 返回 nil 表示有权访问；否则已写入 401/403 响应。
func checkComicAccess(c *gin.Context, comicID string) error {
	uid := getUserID(c)
	if uid == "" {
		return nil // 单用户模式兼容
	}
	ok, err := store.UserCanViewComic(uid, comicID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check access"})
		return err
	}
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "You do not have access to this comic"})
		return fmt.Errorf("access denied")
	}
	return nil
}

// checkComicDownloadAccess 验证当前用户是否有权下载指定漫画（canDownload）。
// 返回 nil 表示有权访问；否则已写入 401/403 响应。
func checkComicDownloadAccess(c *gin.Context, comicID string) error {
	uid := getUserID(c)
	if uid == "" {
		return nil // 单用户模式兼容
	}
	ok, err := store.UserCanDownloadComic(uid, comicID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check access"})
		return err
	}
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "You do not have download access to this comic"})
		return fmt.Errorf("download access denied")
	}
	return nil
}

// checkComicManageAccess 验证当前用户是否有权管理指定漫画（canManage）。
// 返回 nil 表示有权访问；否则已写入 401/403 响应。
func checkComicManageAccess(c *gin.Context, comicID string) error {
	uid := getUserID(c)
	if uid == "" {
		return nil // 单用户模式兼容
	}
	ok, err := store.UserCanManageComic(uid, comicID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check access"})
		return err
	}
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "You do not have manage access to this comic"})
		return fmt.Errorf("manage access denied")
	}
	return nil
}

// checkLibraryManageAccess 验证当前用户是否有权管理指定书库（canManage）。
// 返回 nil 表示有权访问；否则已写入 401/403 响应。
func checkLibraryManageAccess(c *gin.Context, libraryID string) error {
	uid := getUserID(c)
	if uid == "" {
		return nil // 单用户模式兼容
	}
	ok, err := store.UserCanManageLibrary(uid, libraryID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check access"})
		return err
	}
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "You do not have manage access to this library"})
		return fmt.Errorf("manage access denied")
	}
	return nil
}

type ImageHandler struct{}

const contextKeyPrivateImageCache = "private_image_cache"

// NewImageHandler creates a new ImageHandler.
func NewImageHandler() *ImageHandler {
	return &ImageHandler{}
}

// ============================================================
// GET /api/comics/:id/pages — Get page list
// ============================================================

func (h *ImageHandler) GetPages(c *gin.Context) {
	id := c.Param("id")

	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}

	if err := checkComicAccess(c, id); err != nil {
		return
	}
	start := time.Now()
	var result *service.PagesResult
	indexOnly := store.IsDrive115Comic(id) && c.Query("indexed") == "1"
	if indexOnly {
		result = service.Drive115().IndexedPages(c.Request.Context(), id)
		if result == nil {
			c.Header("Cache-Control", "private, no-store")
			c.Status(http.StatusNoContent)
			return
		}
	} else {
		result, err = service.GetComicPagesContext(c.Request.Context(), id)
	}
	if err != nil {
		log.Printf("[pages] GetComicPagesEx failed for %s (%s) after %v: %v", id, comic.Filename, time.Since(start), err)
		errMsg := err.Error()
		// 为用户提供更友好的错误提示
		if strings.Contains(errMsg, "parse MOBI") || strings.Contains(errMsg, "ebook-convert") {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "MOBI/AZW3 文件解析失败，该文件可能已损坏或使用了不支持的加密/压缩格式。"})
		} else if strings.Contains(errMsg, "PDF page count") {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "无法获取 PDF 总页数，该文件可能已加密或结构异常。请确认服务器已安装 mutool / pdfinfo / pdftoppm。"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": errMsg})
		}
		return
	}
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		log.Printf("[pages] Slow page list for %s (%s): %d pages in %v", id, comic.Filename, len(result.Entries), elapsed)
	}

	// The web reader can address each 115 image by index without transferring all archive paths.
	if store.IsDrive115Comic(id) && c.Query("compact") == "1" && !result.IsNovel {
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, gin.H{
			"comicId": id, "libraryId": comic.LibraryID, "title": comic.Title,
			"totalPages": len(result.Entries), "isPdf": result.IsPdf, "compact": true,
		})
		return
	}

	type pageInfo struct {
		Index       int    `json:"index"`
		Name        string `json:"name"`
		URL         string `json:"url"`
		Title       string `json:"title,omitempty"`
		Level       *int   `json:"level,omitempty"`
		ParentIndex *int   `json:"parentIndex,omitempty"`
		HasChildren bool   `json:"hasChildren,omitempty"`
	}
	pageList := make([]pageInfo, len(result.Entries))
	for i, name := range result.Entries {
		pi := pageInfo{
			Index: i,
			Name:  name,
		}
		if result.IsNovel {
			pi.URL = fmt.Sprintf("/api/comics/%s/chapter/%d", id, i)
			if result.ChapterTitles != nil && i < len(result.ChapterTitles) {
				pi.Title = result.ChapterTitles[i]
			}
			if i < len(result.ChapterInfos) {
				info := result.ChapterInfos[i]
				level := info.Level
				pi.Level = &level
				if info.ParentIndex >= 0 {
					parentIndex := info.ParentIndex
					pi.ParentIndex = &parentIndex
				}
				pi.HasChildren = info.HasChildren
			}
		} else {
			pi.URL = fmt.Sprintf("/api/comics/%s/page/%d", id, i)
		}
		pageList[i] = pi
	}

	if !indexOnly {
		service.SyncParsedFileStats(comic, len(result.Entries))
	}

	c.JSON(http.StatusOK, gin.H{
		"comicId":    id,
		"libraryId":  comic.LibraryID,
		"title":      comic.Title,
		"totalPages": len(result.Entries),
		"pages":      pageList,
		"isNovel":    result.IsNovel,
		"isPdf":      result.IsPdf,
	})
}

// ============================================================
// GET /api/comics/:id/page/:pageIndex — Get page image
// ============================================================

func (h *ImageHandler) GetPageImage(c *gin.Context) {
	id := c.Param("id")
	pageIndexStr := c.Param("pageIndex")

	pageIndex, err := strconv.Atoi(pageIndexStr)
	if err != nil || pageIndex < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid page index"})
		return
	}

	// Verify comic exists
	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}

	if err := checkComicAccess(c, id); err != nil {
		return
	}
	var result *service.PageFile
	preview := c.Query("preview") == "1" && store.IsDrive115Comic(id)
	if preview {
		result = service.Drive115().CachedPageFile(id, pageIndex)
		if result == nil {
			c.Header("Cache-Control", "private, no-store")
			c.Status(http.StatusNoContent)
			return
		}
	} else if c.Query("recall") == "1" && store.IsDrive115Comic(id) {
		result = service.Drive115().CachedPageFile(id, pageIndex)
	} else {
		result, err = service.GetPageFileContext(c.Request.Context(), id, pageIndex)
	}
	if err != nil {
		errMsg := err.Error()
		log.Printf("[page] GetPageImage failed for %s page %d: %v", id, pageIndex, err)
		// PDF渲染工具缺失 → 返回 500 + 友好提示
		if strings.Contains(errMsg, "no PDF renderer available") {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "PDF 阅读需要安装 PDF 渲染工具（mutool / pdftoppm / imagemagick），Docker 镜像已内置。如非 Docker 部署请手动安装。"})
		} else if strings.Contains(errMsg, "render PDF page") {
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("PDF 页面渲染失败: %s", errMsg)})
		} else {
			c.JSON(http.StatusNotFound, gin.H{"error": "Page not found: " + errMsg})
		}
		return
	}
	if result == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Page not found"})
		return
	}

	if c.Query("thumbnail") == "chapter" && !store.IsDrive115Comic(id) {
		c.Set(contextKeyPrivateImageCache, true)
		revision := fmt.Sprintf("%x-%x", result.ModTime.UnixNano(), result.Size)
		name := archive.ChapterThumbnailName(id, revision, pageIndex)
		if serveCachedThumbnail(c, name) {
			return
		}
		if data, readErr := os.ReadFile(result.Path); readErr == nil {
			if thumb, cropErr := archive.CropChapterCover(data); cropErr == nil {
				_ = archive.SaveGeneratedThumbnail(name, thumb)
				writeThumbnail(c, `"`+revision+`"`, archive.ThumbnailMimeType(thumb), thumb)
				return
			}
		}
	}
	file, err := os.Open(result.Path)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Page cache unavailable"})
		return
	}
	defer file.Close()
	c.Header("Content-Type", result.MimeType)
	c.Header("Cache-Control", "private, no-cache")
	c.Header("ETag", result.ETag)
	http.ServeContent(c.Writer, c.Request, filepath.Base(result.Path), result.ModTime, file)
}

// ============================================================
// GET /api/comics/:id/thumbnail — Get thumbnail
// ============================================================

func (h *ImageHandler) GetThumbnail(c *gin.Context) {
	id := c.Param("id")

	if strings.HasPrefix(id, "series_") {
		h.serveSeriesCoverThumbnail(c, strings.TrimPrefix(id, "series_"))
		return
	}

	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}

	if err := checkComicAccess(c, id); err != nil {
		return
	}
	if c.Query("cached") == "1" {
		c.Set(contextKeyPrivateImageCache, true)
		if !serveCachedThumbnail(c, archive.ThumbnailCacheName(id)) {
			c.Header("Cache-Control", "private, no-store")
			c.Status(http.StatusNoContent)
		}
		return
	}
	if store.IsDrive115Comic(id) {
		c.Set(contextKeyPrivateImageCache, true)
		service.Drive115().Prioritize(comic.LibraryID, []string{id})
		if raw, ok := c.GetQuery("chapter"); ok {
			page, err := strconv.Atoi(raw)
			if err != nil || page < 0 || page >= comic.PageCount {
				c.Status(http.StatusBadRequest)
				return
			}
			// A thumbnail miss must never turn scrolling into a cloud read.
			f, err := store.GetDrive115File(id)
			if err != nil || !f.Available || !serveCachedThumbnail(c, archive.ChapterThumbnailName(id, f.Revision, page)) {
				c.Header("Cache-Control", "private, no-store")
				c.Status(http.StatusNotFound)
			}
			return
		}
	}
	name := archive.ThumbnailCacheName(id)
	// PDF 的文字占位图需经生成链检查，不能直接返回 304。
	if !strings.EqualFold(filepath.Ext(comic.RelativePath), ".pdf") && !strings.EqualFold(filepath.Ext(comic.Filename), ".pdf") && serveCachedThumbnail(c, name) {
		return
	}
	thumbnail, mimeType, aspectRatio, err := service.GetComicThumbnail(id)
	if err != nil || thumbnail == nil {
		log.Printf("[thumbnail] Failed for %s (%s): %v", id, comic.Filename, err)
		c.JSON(http.StatusNotFound, gin.H{"error": fmt.Sprintf("Thumbnail unavailable: %v", err)})
		return
	}

	// Store aspect ratio to DB if it was detected (non-zero) and comic doesn't have one yet
	if aspectRatio > 0 && comic.CoverAspectRatio == 0 {
		go func() {
			_ = store.UpdateComicFields(id, map[string]interface{}{"coverAspectRatio": aspectRatio})
		}()
	}

	etag := fmt.Sprintf(`"%d"`, len(thumbnail))
	if info, err := archive.StatThumbnail(name); err == nil && info.Size() == int64(len(thumbnail)) {
		etag = thumbnailETag(info)
	}
	writeThumbnail(c, etag, mimeType, thumbnail)
}

func thumbnailETag(info os.FileInfo) string {
	return `"` + strconv.FormatInt(info.ModTime().UnixMilli(), 36) + "-" + strconv.FormatInt(info.Size(), 36) + `"`
}

func serveCachedThumbnail(c *gin.Context, name string) bool {
	path, info, err := archive.ResolveThumbnail(name)
	if err != nil {
		return false
	}
	etag := thumbnailETag(info)
	if c.GetHeader("If-None-Match") == etag {
		writeThumbnail(c, etag, "", nil)
		return true
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return false
	}
	writeThumbnail(c, etag, archive.ThumbnailMimeType(data), data)
	return true
}

func writeThumbnail(c *gin.Context, etag, mimeType string, thumbnail []byte) {
	cacheControl := "public, max-age=300, must-revalidate"
	if c.GetBool(contextKeyPrivateImageCache) {
		cacheControl = "private, max-age=300, must-revalidate"
		c.Header("Vary", "Authorization, Cookie")
	}
	c.Header("Cache-Control", cacheControl)

	// Check If-None-Match for 304
	if c.GetHeader("If-None-Match") == etag {
		c.Header("ETag", etag)
		c.Status(http.StatusNotModified)
		return
	}

	c.Header("Content-Type", mimeType)
	c.Header("Content-Length", strconv.Itoa(len(thumbnail)))
	c.Header("ETag", etag)
	c.Data(http.StatusOK, mimeType, thumbnail)
}

func (h *ImageHandler) serveSeriesCoverThumbnail(c *gin.Context, seriesID string) {
	detail, err := store.GetSeriesDetail(seriesID, getUserID(c))
	if err != nil || detail == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "目录作品不存在"})
		return
	}
	allowed, err := store.UserCanViewLibrary(getUserID(c), detail.Series.LibraryID)
	if err != nil || !allowed {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问该书库"})
		return
	}

	if serveCachedThumbnail(c, archive.SeriesCoverCacheName(seriesID)) {
		return
	}

	rawCoverURL, err := store.GetSeriesStoredCoverURL(seriesID)
	if err == nil && (strings.HasPrefix(rawCoverURL, "http://") || strings.HasPrefix(rawCoverURL, "https://")) {
		go service.DownloadSeriesCover(seriesID, rawCoverURL)
		c.Redirect(http.StatusTemporaryRedirect, rawCoverURL)
		return
	}
	if detail.Series.CoverComicID != "" {
		c.Redirect(http.StatusTemporaryRedirect, store.BuildComicCoverURL(detail.Series.CoverComicID))
		return
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "目录作品封面不可用"})
}

// ============================================================
// POST /api/comics/:id/cover — Upload/fetch/reset cover
// ============================================================

func (h *ImageHandler) UpdateCover(c *gin.Context) {
	id := c.Param("id")

	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}

	cacheName := archive.ThumbnailCacheName(id)

	contentType := c.GetHeader("Content-Type")

	// Case 1: FormData file upload
	if isMultipart(contentType) {
		file, _, err := c.Request.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "No file provided"})
			return
		}
		defer file.Close()

		imgData, err := io.ReadAll(file)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to read file"})
			return
		}

		thumbnail, _, err := archive.ResizeImageToWebP(imgData,
			config.GetThumbnailWidth(), config.GetThumbnailHeight(), 85)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to process image"})
			return
		}

		if err := archive.SaveThumbnail(cacheName, thumbnail); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save thumbnail"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"success": true, "source": "upload"})
		return
	}

	// Case 2: JSON body
	var body struct {
		URL                string `json:"url"`
		Reset              bool   `json:"reset"`
		PageIndex          *int   `json:"pageIndex"`          // 从内页选择（漫画/PDF）
		EmbeddedImageIndex *int   `json:"embeddedImageIndex"` // 从小说内嵌图片选择
		UseFirstPage       bool   `json:"useFirstPage"`       // 一键"使用第一张图"
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	// Reset to default
	if body.Reset {
		archive.ClearThumbnailCache(id)
		c.JSON(http.StatusOK, gin.H{"success": true, "source": "reset"})
		return
	}

	// 一键"使用第一张图"作为封面：
	// - 漫画/图片夹/PDF/EPUB/MOBI/AZW3 都通过 GenerateThumbnail 自动选择最合适的来源
	if body.UseFirstPage {
		if err := generateAndSaveFirstPageCover(id); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "source": "first_page"})
		return
	}

	// 小说内嵌图片选择
	if body.EmbeddedImageIndex != nil {
		img, err := service.GetEmbeddedImageData(id, *body.EmbeddedImageIndex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to extract embedded image: " + err.Error()})
			return
		}
		thumbnail, _, err := archive.ResizeImageToWebP(img.Data,
			config.GetThumbnailWidth(), config.GetThumbnailHeight(), 85)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to process image"})
			return
		}
		if err := archive.SaveThumbnail(cacheName, thumbnail); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save thumbnail"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "source": "embedded", "embeddedImageIndex": *body.EmbeddedImageIndex})
		return
	}

	// P4: Select cover from archive page
	if body.PageIndex != nil {
		imgData, err := service.GetPageImageData(id, *body.PageIndex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to extract page: " + err.Error()})
			return
		}

		thumbnail, _, err := archive.ResizeImageToWebP(imgData,
			config.GetThumbnailWidth(), config.GetThumbnailHeight(), 85)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to process image"})
			return
		}

		if err := archive.SaveThumbnail(cacheName, thumbnail); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save thumbnail"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"success": true, "source": "archive", "pageIndex": *body.PageIndex})
		return
	}

	// Fetch from URL
	if body.URL != "" {
		// Validate URL scheme to prevent SSRF
		if !strings.HasPrefix(body.URL, "http://") && !strings.HasPrefix(body.URL, "https://") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid URL: only http/https schemes are allowed"})
			return
		}
		// Use a client with timeout to prevent hanging on slow/malicious URLs
		safeClient := &http.Client{Timeout: 15 * time.Second}
		resp, err := safeClient.Get(body.URL)
		if err != nil || resp.StatusCode != 200 {
			status := 0
			if resp != nil {
				status = resp.StatusCode
			}
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Failed to fetch image: %d", status)})
			return
		}
		defer resp.Body.Close()

		imgData, err := io.ReadAll(resp.Body)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to read image"})
			return
		}

		thumbnail, _, err := archive.ResizeImageToWebP(imgData,
			config.GetThumbnailWidth(), config.GetThumbnailHeight(), 85)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to process image"})
			return
		}

		if err := archive.SaveThumbnail(cacheName, thumbnail); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save thumbnail"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"success": true, "source": "url"})
		return
	}

	c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
}

// isMultipart checks if a Content-Type header indicates multipart form data.
func isMultipart(ct string) bool {
	return strings.HasPrefix(ct, "multipart/form-data")
}

func generateAndSaveFirstPageCover(comicID string) error {
	fp, _, err := service.FindComicFilePath(comicID)
	if err != nil {
		return fmt.Errorf("file not found: %w", err)
	}
	return archive.ReplaceThumbnail(fp, comicID)
}

// ============================================================
// GET /api/comics/:id/pdf — Stream PDF file for frontend rendering
// ============================================================

func (h *ImageHandler) GetPdfFile(c *gin.Context) {
	id := c.Param("id")

	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}

	if err := checkComicAccess(c, id); err != nil {
		return
	}
	if store.IsDrive115Comic(id) {
		serveDriveOriginal(c, id, true)
		return
	}
	fp, _, err := service.FindComicFilePath(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "File not found: " + err.Error()})
		return
	}

	// 验证是 PDF 文件
	if archive.DetectType(fp) != archive.TypePdf {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Not a PDF file"})
		return
	}

	// 获取文件信息
	fileInfo, err := os.Stat(fp)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "File not found"})
		return
	}

	// 设置响应头
	c.Header("Content-Type", "application/pdf")
	c.Header("Content-Length", strconv.FormatInt(fileInfo.Size(), 10))
	c.Header("Content-Disposition", "inline") // 防止微信浏览器触发下载
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "public, max-age=86400")
	c.Header("Accept-Ranges", "bytes")

	// 支持 Range 请求（PDF.js 需要）
	c.File(fp)
}

// ============================================================
// GET /api/comics/:id/chapter/:chapterIndex — Get chapter text content
// ============================================================

func (h *ImageHandler) GetChapterContent(c *gin.Context) {
	id := c.Param("id")
	chapterIndexStr := c.Param("chapterIndex")

	chapterIndex, err := strconv.Atoi(chapterIndexStr)
	if err != nil || chapterIndex < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid chapter index"})
		return
	}

	// Verify comic exists
	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}

	if err := checkComicAccess(c, id); err != nil {
		return
	}
	start := time.Now()
	chapter, err := service.GetChapterContent(id, chapterIndex)
	if err != nil {
		log.Printf("[chapter] GetChapterContent failed for %s chapter %d after %v: %v", id, chapterIndex, time.Since(start), err)
		c.JSON(http.StatusNotFound, gin.H{"error": "Chapter not found: " + err.Error()})
		return
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		log.Printf("[chapter] Slow chapter load for %s chapter %d: %v", id, chapterIndex, elapsed)
	}

	c.JSON(http.StatusOK, gin.H{
		"content":  chapter.Content,
		"title":    chapter.Title,
		"mimeType": chapter.MimeType,
	})
}

// ============================================================
// GET /api/comics/:id/epub-resource/*resourcePath — Get EPUB resource (images, etc.)
// ============================================================

func (h *ImageHandler) GetEpubResource(c *gin.Context) {
	id := c.Param("id")
	resourcePath := c.Param("resourcePath")

	// Strip leading slash
	if len(resourcePath) > 0 && resourcePath[0] == '/' {
		resourcePath = resourcePath[1:]
	}

	if resourcePath == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No resource path provided"})
		return
	}

	// Verify comic exists
	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}

	if err := checkComicAccess(c, id); err != nil {
		return
	}
	result, err := service.GetEpubResource(id, resourcePath)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Resource not found: " + err.Error()})
		return
	}

	// Generate ETag
	etag := `"` + archive.ContentMD5(result.Data) + `"`
	if c.GetHeader("If-None-Match") == etag {
		c.Header("ETag", etag)
		c.Status(http.StatusNotModified)
		return
	}

	c.Header("Content-Type", result.MimeType)
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Header("Content-Length", strconv.Itoa(len(result.Data)))
	c.Header("ETag", etag)
	c.Data(http.StatusOK, result.MimeType, result.Data)
}

// ============================================================
// POST /api/comics/:id/warmup — 预热页面缓存（减少阅读时的冷启动延迟）
// ============================================================

func (h *ImageHandler) WarmupPages(c *gin.Context) {
	id := c.Param("id")

	// 权限校验：检查用户是否有权访问该漫画
	if err := checkComicAccess(c, id); err != nil {
		return
	}

	// Verify comic exists
	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}

	var body struct {
		StartPage int    `json:"startPage"` // 起始页码（0-based）
		Count     int    `json:"count"`     // 预热页数; -1 renews only the reading lease
		SessionID string `json:"sessionId"`
		Drive115  bool   `json:"drive115"` // Explicit reader preheat, not a legacy range or heartbeat.
		Image     bool   `json:"image"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && err != io.EOF {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid warmup request"})
		return
	}
	if body.StartPage < 0 || body.Count < -1 || len(body.SessionID) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid warmup request"})
		return
	}
	owner := getUserID(c)
	if body.Image && (!store.IsDrive115Comic(id) || !body.Drive115 || body.Count != 1) {
		c.Status(http.StatusBadRequest)
		return
	}
	if store.IsDrive115Comic(id) && body.Drive115 && body.Count >= 0 {
		active, ready := service.WarmupDrive115Pages(c.Request.Context(), owner, id, body.SessionID, body.StartPage, body.Count)
		if body.Image {
			c.Header("Cache-Control", "private, no-store")
			if active && ready == 1 && c.Request.Context().Err() == nil {
				if page := service.Drive115().CachedPageFile(id, body.StartPage); page != nil && page.Size <= 64<<20 {
					if file, err := os.Open(page.Path); err == nil {
						defer file.Close()
						c.Header("Content-Type", page.MimeType)
						c.Header("Content-Length", strconv.FormatInt(page.Size, 10))
						c.Writer.Flush()
						_, _ = io.CopyN(c.Writer, file, page.Size)
						return
					}
				}
			}
			c.Status(http.StatusNoContent)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true, "comicId": id, "startPage": body.StartPage,
			"count": ready, "ready": ready, "sessionActive": active,
			"sessionTtlSeconds": int(service.ReadingSessionTTL.Seconds()),
		})
		return
	}
	if body.Count == 0 {
		body.Count = 8
	}
	if body.Count > 30 {
		body.Count = 30 // 限制最大预热页数
	}

	active := service.TouchReadingSession(owner, id, body.SessionID)
	if active && body.Count > 0 {
		service.WarmupPages(id, body.StartPage, body.Count)
	}

	c.JSON(http.StatusOK, gin.H{
		"success":           true,
		"comicId":           id,
		"startPage":         body.StartPage,
		"count":             body.Count,
		"sessionActive":     active,
		"sessionTtlSeconds": int(service.ReadingSessionTTL.Seconds()),
		"message":           "Warmup started in background",
	})
}

// ============================================================
// POST /api/comics/:id/warmup-done — 阅读结束，释放阅读锁
// ============================================================

func (h *ImageHandler) WarmupDone(c *gin.Context) {
	id := c.Param("id")

	// 权限校验：检查用户是否有权访问该漫画
	if err := checkComicAccess(c, id); err != nil {
		return
	}

	var body struct {
		SessionID string `json:"sessionId"`
	}
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&body); err != nil || len(body.SessionID) > 128 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid reading session"})
			return
		}
	}
	service.EndReadingSession(getUserID(c), id, body.SessionID)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// ============================================================
// GET /api/comics/:id/embedded-images — 列出小说类型内嵌图片
// ============================================================

func (h *ImageHandler) GetEmbeddedImages(c *gin.Context) {
	id := c.Param("id")

	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}

	if err := checkComicAccess(c, id); err != nil {
		return
	}
	images, supported, err := service.ListEmbeddedImages(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "supported": supported})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"comicId":   id,
		"supported": supported,
		"total":     len(images),
		"images":    images,
	})
}

// ============================================================
// GET /api/comics/:id/embedded-image/:index — 获取单张内嵌图片
// ============================================================

func (h *ImageHandler) GetEmbeddedImage(c *gin.Context) {
	id := c.Param("id")
	indexStr := c.Param("index")
	index, err := strconv.Atoi(indexStr)
	if err != nil || index < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid image index"})
		return
	}

	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}

	if err := checkComicAccess(c, id); err != nil {
		return
	}
	img, err := service.GetEmbeddedImageData(id, index)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Embedded image not found: " + err.Error()})
		return
	}

	etag := `"` + archive.ContentMD5(img.Data) + `"`
	if c.GetHeader("If-None-Match") == etag {
		c.Header("ETag", etag)
		c.Status(http.StatusNotModified)
		return
	}

	c.Header("Content-Type", img.MimeType)
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Header("Content-Length", strconv.Itoa(len(img.Data)))
	c.Header("ETag", etag)
	c.Data(http.StatusOK, img.MimeType, img.Data)
}
