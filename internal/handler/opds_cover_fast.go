package handler

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

var opdsCoverReadFile = os.ReadFile
var opdsWorkCoverDownload = service.DownloadWorkCover

// WorkCoverFast serves persisted LogicalWork covers without rebuilding the
// complete downloadable Work catalog. Unpersisted legacy Works retain the old
// indexed compatibility path.
func (h *OPDSHandler) WorkCoverFast(c *gin.Context) {
	workID := c.Param("id")
	work, err := store.GetLogicalWork(workID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get Work"})
		return
	}
	if work == nil {
		h.WorkCover(c)
		return
	}
	if work.ContentType != "comic" || work.MissingSince != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Work not found"})
		return
	}
	allowed, err := store.UserCanDownloadLibrary(getOPDSUserID(c), work.LibraryID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check download permission"})
		return
	}
	if !allowed {
		c.JSON(http.StatusForbidden, gin.H{"error": "Download permission required"})
		return
	}
	h.renderPersistedWorkCover(c, work, false)
}

// PublicWorkCoverFast serves the cover URL embedded in OPDS feeds. Some OPDS
// clients do not repeat Basic authentication for image requests.
func (h *OPDSHandler) PublicWorkCoverFast(c *gin.Context) {
	work, err := store.GetLogicalWork(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get Work"})
		return
	}
	if work == nil || work.ContentType != "comic" || work.MissingSince != nil || store.IsDrive115Library(work.LibraryID) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Work not found"})
		return
	}
	h.renderPersistedWorkCover(c, work, true)
}

// Cover serves the authenticated bookshelf, not the OPDS download catalog.
func (h *WorkHandler) Cover(c *gin.Context) {
	userID := getUserID(c)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	work, err := store.GetLogicalWork(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get Work"})
		return
	}
	if work == nil || work.ContentType != "comic" || work.MissingSince != nil || work.LibraryID == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Work not found"})
		return
	}
	allowed, err := store.UserCanViewLibrary(userID, work.LibraryID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check view permission"})
		return
	}
	if !allowed {
		c.JSON(http.StatusForbidden, gin.H{"error": "View permission required"})
		return
	}
	if c.Query("cached") == "1" {
		c.Set(contextKeyPrivateImageCache, true)
		if work.CoverURL == "" || !serveCachedThumbnail(c, archive.WorkCoverCacheName(work.ID)) {
			c.Status(http.StatusNotFound)
		}
		return
	}
	if serveWorkCoverSource(c, work, false) {
		return
	}

	// A stale representative must not extend the Work's grant to another library.
	if work.CoverComicID == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Work cover unavailable"})
		return
	}
	comic, err := store.GetComicByID(work.CoverComicID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get cover comic"})
		return
	}
	if comic == nil || comic.LibraryID != work.LibraryID {
		c.JSON(http.StatusNotFound, gin.H{"error": "Work cover unavailable"})
		return
	}
	data, mimeType, _, err := service.GetComicThumbnail(comic.ID)
	if err != nil || len(data) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Thumbnail unavailable"})
		return
	}
	etag := fmt.Sprintf(`"%x"`, dataHash(data))
	c.Header("Content-Type", mimeType)
	if !workCoverHeadersOnly(c, false, etag, int64(len(data))) {
		c.Data(http.StatusOK, mimeType, data)
	}
}

func workCoverHeadersOnly(c *gin.Context, public bool, etag string, size int64) bool {
	if public {
		c.Header("Cache-Control", "public, max-age=86400, immutable")
	} else {
		c.Header("Cache-Control", "private, max-age=300, must-revalidate")
		c.Header("Vary", "Authorization, Cookie")
	}
	c.Header("ETag", etag)
	c.Header("Content-Length", strconv.FormatInt(size, 10))
	if c.GetHeader("If-None-Match") == etag {
		c.Status(http.StatusNotModified)
		return true
	}
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		return true
	}
	return false
}

// Call only after authorization. Representative thumbnails use protocol-specific checks.
func serveWorkCoverSource(c *gin.Context, work *store.LogicalWork, public bool) bool {
	if cachePath, info, statErr := archive.ResolveThumbnail(archive.WorkCoverCacheName(work.ID)); statErr == nil {
		if public {
			data, readErr := opdsCoverReadFile(cachePath)
			if readErr == nil && len(data) > 0 {
				if jpegData, convertErr := service.ConvertOPDSImageToJPEG(data); convertErr == nil {
					data = jpegData
				}
				etag := fmt.Sprintf(`"%x"`, dataHash(data))
				c.Header("Content-Type", "image/jpeg")
				if !workCoverHeadersOnly(c, true, etag, int64(len(data))) {
					c.Data(http.StatusOK, "image/jpeg", data)
				}
				return true
			}
		}
		etag := fmt.Sprintf(`"%s-%s"`,
			strconv.FormatInt(info.ModTime().UnixNano(), 36),
			strconv.FormatInt(info.Size(), 36),
		)
		if workCoverHeadersOnly(c, public, etag, info.Size()) {
			return true
		}
		data, readErr := opdsCoverReadFile(cachePath)
		if readErr == nil && len(data) > 0 {
			c.Data(http.StatusOK, archive.ThumbnailMimeType(data), data)
			return true
		}
		c.Writer.Header().Del("Content-Length")
		c.Writer.Header().Del("ETag")
	}
	if strings.HasPrefix(work.CoverURL, "http://") || strings.HasPrefix(work.CoverURL, "https://") {
		if public {
			c.Header("Cache-Control", "public, max-age=300")
		} else {
			c.Header("Cache-Control", "private, no-store")
			c.Header("Vary", "Authorization, Cookie")
		}
		go opdsWorkCoverDownload(work.ID, work.CoverURL)
		c.Redirect(http.StatusTemporaryRedirect, work.CoverURL)
		return true
	}
	return false
}

func (h *OPDSHandler) renderPersistedWorkCover(c *gin.Context, work *store.LogicalWork, public bool) {
	if serveWorkCoverSource(c, work, public) {
		return
	}
	if work.CoverComicID != "" {
		if public {
			comic, ok := getOPDSPublication(work.CoverComicID)
			if ok {
				thumbnail, mimeType, _, thumbErr := service.GetComicThumbnail(comic.ID)
				if thumbErr == nil && len(thumbnail) > 0 {
					if jpegData, convertErr := service.ConvertOPDSImageToJPEG(thumbnail); convertErr == nil {
						thumbnail = jpegData
						mimeType = "image/jpeg"
					}
					h.renderOPDSImage(c, thumbnail, mimeType, 86400)
					return
				}
			}
		} else {
			h.renderCover(c, work.CoverComicID)
			return
		}
	}

	c.JSON(http.StatusNotFound, gin.H{"error": "Work cover unavailable"})
}

func dataHash(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:12]
}
