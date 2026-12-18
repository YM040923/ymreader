package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// Chapter IDs carry relative pages; the file view and history carry absolute pages.
func upstreamPosition(c *gin.Context, page int) (store.ReadingActivityInput, bool) {
	id := c.Param("id")
	user := getUserID(c)
	input := store.ReadingActivityInput{UserID: user, ComicID: id, TrackProgress: true, Page: page}
	if page < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid page"})
		return input, false
	}
	var work *service.Work
	var unit *service.WorkUnit
	if strings.HasPrefix(id, upstreamUnitPrefix) {
		work, unit = upstreamChapter(c)
		if unit == nil {
			return input, false
		}
		if page >= unit.PageCount {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Page outside chapter"})
			return input, false
		}
		input.ComicID, input.Page = unit.ComicID, unit.StartPage+page
	} else if checkComicAccess(c, id) != nil {
		return input, false
	}
	file, err := store.GetComicByIDForUser(input.ComicID, user)
	if err != nil {
		writeWorkReadError(c, err)
		return input, false
	}
	if file == nil || file.PageCount > 0 && input.Page >= file.PageCount {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Page outside file"})
		return input, false
	}
	input.TotalPages = file.PageCount
	if file.ComicType != "comic" {
		return input, true
	}
	if work == nil {
		work, err = readingWorkForFile(user, input.ComicID)
		if err != nil {
			writeWorkReadError(c, err)
			return input, false
		}
		if work == nil {
			return input, true
		}
		for i := range work.Units {
			u := &work.Units[i]
			if u.ComicID == id && page >= u.StartPage && (u.PageCount <= 0 || page-u.StartPage < u.PageCount) {
				unit = u
				break
			}
		}
	}
	if unit == nil {
		return input, true
	}
	if input.TotalPages <= 0 {
		parsed, err := service.GetComicPagesEx(input.ComicID)
		if err != nil || input.Page >= len(parsed.Entries) {
			c.JSON(http.StatusConflict, gin.H{"error": "File no longer readable"})
			return input, false
		}
		input.TotalPages = len(parsed.Entries)
		service.SyncParsedFileStats(file, input.TotalPages)
	}
	input.WorkID, input.UnitID = work.ID, unit.ID
	input.UnitStartPage, input.UnitPageCount = unit.StartPage, unit.PageCount
	if unit.InternalPath == "" {
		input.UnitPageCount = input.TotalPages
	}
	input.RelativePage = input.Page - unit.StartPage
	return input, true
}

func upstreamActivity(c *gin.Context) {
	var body readingActivityRequest
	if c.ShouldBindJSON(&body) != nil || body.ClientSessionID == "" || len(body.ClientSessionID) > 128 || body.Sequence <= 0 || body.ActiveSeconds < 0 ||
		(body.PositionRatio != nil && (*body.PositionRatio < 0 || *body.PositionRatio > 1)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid reading activity"})
		return
	}
	input, ok := upstreamPosition(c, body.Page)
	if !ok {
		return
	}
	input.ClientSessionID, input.Sequence = body.ClientSessionID, body.Sequence
	input.TrackProgress = body.TrackProgress == nil || *body.TrackProgress
	input.ReplayAtMs, input.PositionRatio = body.ReplayAtMs, body.PositionRatio
	input.Finalize, input.ActiveSeconds = body.Finalize, body.ActiveSeconds
	if input.TotalPages <= 0 {
		input.TotalPages = body.TotalPages
	}
	result, err := store.RecordReadingActivityWithWork(input)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Reading activity rejected"})
		return
	}
	total := result.TotalPages
	if strings.HasPrefix(c.Param("id"), upstreamUnitPrefix) {
		total = input.UnitPageCount
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "page": body.Page, "totalPages": total, "positionAccepted": result.PositionAccepted})
}

func upstreamProgress(c *gin.Context) {
	var body struct {
		Page          *int     `json:"page"`
		PositionRatio *float64 `json:"positionRatio"`
	}
	if c.ShouldBindJSON(&body) != nil || body.Page == nil || (body.PositionRatio != nil && (*body.PositionRatio < 0 || *body.PositionRatio > 1)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid position"})
		return
	}
	input, ok := upstreamPosition(c, *body.Page)
	if !ok {
		return
	}
	input.PositionRatio = body.PositionRatio
	saveUpstreamPosition(c, input)
}

func saveUpstreamPosition(c *gin.Context, input store.ReadingActivityInput) {
	input.ClientSessionID, input.Sequence = "position-"+uuid.NewString(), 1
	if err := store.SaveReaderPosition(input); err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "Could not save reading position"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func upstreamFavorite(c *gin.Context) {
	id := c.Param("id")
	if !strings.HasPrefix(id, store.SeriesShelfIDPrefix) {
		upstreamPhysical(NewComicHandler().ToggleFavorite)(c)
		return
	}
	c.Params = gin.Params{{Key: "id", Value: strings.TrimPrefix(id, store.SeriesShelfIDPrefix)}}
	w := NewWorkHandler().findAccessibleWork(c)
	if w == nil {
		return
	}
	ids := make([]string, 0, w.FileCount)
	for _, u := range w.Units {
		ids = append(ids, u.ComicID)
		for _, alt := range u.Editions {
			ids = append(ids, alt.ComicID)
		}
	}
	if err := store.SetWorkFavorite(getUserID(c), ids, !w.IsFavorite); err != nil {
		writeWorkMutationError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "isFavorite": !w.IsFavorite})
}

func upstreamStatus(c *gin.Context) {
	if !strings.HasPrefix(c.Param("id"), upstreamUnitPrefix) {
		NewComicHandler().SetReadingStatus(c)
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if c.ShouldBindJSON(&body) != nil || body.Status != "finished" {
		// A file-level reset would also erase every other chapter in this archive.
		c.JSON(http.StatusConflict, gin.H{"error": "Cannot change the entire archive from a chapter"})
		return
	}
	_, u := upstreamChapter(c)
	if u == nil {
		return
	}
	if input, ok := upstreamPosition(c, u.PageCount-1); ok {
		saveUpstreamPosition(c, input)
	}
}
