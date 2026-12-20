package handler

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// Never trust a page offset supplied by a client; resolve both IDs in its current library scope.
func upstreamChapter(c *gin.Context) (*service.Work, *service.WorkUnit) {
	return upstreamChapterByID(c, c.Param("id"))
}

func upstreamChapterByID(c *gin.Context, id string) (*service.Work, *service.WorkUnit) {
	key := strings.TrimPrefix(id, upstreamUnitPrefix)
	wid, uid, ok := strings.Cut(key, ".")
	if ok && strings.HasPrefix(wid, "work_") && strings.HasPrefix(uid, "unit_") {
		catalog, err := NewWorkHandler().readCatalog(c, &store.WorkShelfQuery{WorkID: wid, Limit: 1})
		if err != nil {
			writeWorkReadError(c, err)
			return nil, nil
		}
		if work := catalog.ByID[wid]; work != nil {
			for i := range work.Units {
				u := &work.Units[i]
				if u.ID == uid && u.InternalPath != "" && u.StartPage >= 0 && u.PageCount > 0 {
					if checkComicAccess(c, u.ComicID) != nil {
						return nil, nil
					}
					return work, u
				}
			}
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "Chapter not found"})
	return nil, nil
}

func upstreamPhysical(next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.HasPrefix(c.Param("id"), upstreamUnitPrefix) {
			_, u := upstreamChapter(c)
			if u == nil {
				return
			}
			c.Params = gin.Params{{Key: "id", Value: u.ComicID}}
		}
		next(c)
	}
}

func upstreamDetail(c *gin.Context) {
	id, user := c.Param("id"), getUserID(c)
	if strings.HasPrefix(id, upstreamUnitPrefix) {
		work, unit := upstreamChapter(c)
		if unit == nil {
			return
		}
		download, err := store.UserCanDownloadComic(user, unit.ComicID)
		if err != nil {
			writeWorkReadError(c, err)
			return
		}
		c.JSON(http.StatusOK, upstreamUnitComic(*work, *unit, download))
		return
	}
	if checkComicAccess(c, id) != nil {
		return
	}
	file, err := store.GetComicByIDForUser(id, user)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	if file == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return
	}
	download, err := store.UserCanDownloadComic(user, id)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	book := upstreamFile(*file, download)
	if file.ComicType == "comic" {
		work, err := readingWorkForFile(user, id)
		if err != nil {
			writeWorkReadError(c, err)
			return
		}
		if work != nil {
			for _, u := range work.Units {
				if u.ComicID == id && u.InternalPath == "" {
					book = upstreamUnitComic(*work, u, download)
					break
				}
			}
		}
	}
	c.JSON(http.StatusOK, book)
}

func upstreamPages(c *gin.Context) {
	id := c.Param("id")
	if !strings.HasPrefix(id, upstreamUnitPrefix) {
		NewImageHandler().GetPagesConfigured(c)
		return
	}
	work, unit := upstreamChapter(c)
	if unit == nil {
		return
	}
	parsed, err := service.GetComicPagesContext(c.Request.Context(), unit.ComicID)
	if err != nil || unit.StartPage > len(parsed.Entries)-unit.PageCount {
		c.JSON(http.StatusConflict, gin.H{"error": "Chapter source changed"})
		return
	}
	pages := make([]gin.H, unit.PageCount)
	for i := range pages {
		pages[i] = gin.H{"index": i, "name": parsed.Entries[unit.StartPage+i], "url": fmt.Sprintf("/api/comics/%s/page/%d", id, i)}
	}
	c.JSON(http.StatusOK, gin.H{"comicId": id, "libraryId": work.LibraryID, "title": unit.DisplayLabel,
		"totalPages": len(pages), "pages": pages, "isNovel": false, "isPdf": false})
}

func serveChapterImage(c *gin.Context, u *service.WorkUnit, index int) {
	if index < 0 || index >= u.PageCount {
		c.JSON(http.StatusNotFound, gin.H{"error": "Page outside chapter"})
		return
	}
	c.Params = gin.Params{{Key: "id", Value: u.ComicID}, {Key: "pageIndex", Value: strconv.Itoa(u.StartPage + index)}}
	NewImageHandler().GetPageImage(c)
}

func upstreamPage(c *gin.Context) {
	if !strings.HasPrefix(c.Param("id"), upstreamUnitPrefix) {
		NewImageHandler().GetPageImage(c)
		return
	}
	_, u := upstreamChapter(c)
	if u == nil {
		return
	}
	index, err := strconv.Atoi(c.Param("pageIndex"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid page"})
		return
	}
	serveChapterImage(c, u, index)
}

func upstreamThumbnail(c *gin.Context) {
	id := c.Param("id")
	switch {
	case strings.HasPrefix(id, store.SeriesShelfIDPrefix):
		c.Params = gin.Params{{Key: "id", Value: strings.TrimPrefix(id, store.SeriesShelfIDPrefix)}}
		if w := NewWorkHandler().findAccessibleWork(c); w != nil {
			if w.CoverComicID != "" && checkComicAccess(c, w.CoverComicID) != nil {
				return
			}
			NewKomgaHandler().serveWorkCover(c, *w)
		}
	case strings.HasPrefix(id, upstreamUnitPrefix):
		_, u := upstreamChapter(c)
		if u != nil && store.IsDrive115Comic(u.ComicID) {
			c.Params = gin.Params{{Key: "id", Value: u.ComicID}}
			NewImageHandler().GetThumbnail(c)
		} else if u != nil {
			serveChapterImage(c, u, max(0, u.CoverPage-u.StartPage))
		}
	default:
		NewImageHandler().GetThumbnail(c)
	}
}

func upstreamDownload(c *gin.Context) {
	if !strings.HasPrefix(c.Param("id"), upstreamUnitPrefix) {
		downloadShelfFile(c)
		return
	}
	_, u := upstreamChapter(c)
	if u == nil || checkComicDownloadAccess(c, u.ComicID) != nil {
		return
	}
	NewOPDSHandler().renderVirtualCBZ(c, u.DisplayLabel, []service.WorkUnit{*u})
}

func upstreamWarmup(c *gin.Context) {
	id := c.Param("id")
	if !strings.HasPrefix(id, upstreamUnitPrefix) {
		NewImageHandler().WarmupPages(c)
		return
	}
	_, u := upstreamChapter(c)
	if u == nil {
		return
	}
	var body struct {
		StartPage int    `json:"startPage"`
		Count     int    `json:"count"`
		SessionID string `json:"sessionId"`
	}
	if c.ShouldBindJSON(&body) != nil || body.Count < -1 || body.StartPage < 0 || body.StartPage >= u.PageCount || len(body.SessionID) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid chapter range"})
		return
	}
	if body.Count == 0 {
		body.Count = 8
	}
	n := min(body.Count, 30, u.PageCount-body.StartPage)
	active := service.TouchReadingSession(getUserID(c), u.ComicID, body.SessionID)
	if active && n > 0 {
		service.WarmupPages(u.ComicID, u.StartPage+body.StartPage, n)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "comicId": id, "startPage": body.StartPage, "count": n, "sessionActive": active})
}
