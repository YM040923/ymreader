package handler

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func readerAccount(c *gin.Context) string {
	c.Header("Cache-Control", "private, no-store")
	userID := getUserID(c)
	if expected := c.Query("account"); userID == "" || (expected != "" && expected != userID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Reading account changed"})
		return ""
	}
	return userID
}

type readerMark struct {
	ID            string   `json:"id"`
	PageIndex     *int     `json:"pageIndex,omitempty"`
	ChapterIndex  *int     `json:"chapterIndex,omitempty"`
	ChapterTitle  string   `json:"chapterTitle"`
	PositionRatio *float64 `json:"positionRatio,omitempty"`
	Name          string   `json:"name"`
	Note          string   `json:"note"`
	Text          string   `json:"text,omitempty"`
	Color         string   `json:"color,omitempty"`
	Timestamp     int64    `json:"timestamp"`
	UpdatedAt     int64    `json:"updatedAt"`
}

func validReaderMarkID(id string) bool {
	return len(id) <= 192 && strings.TrimSpace(id) != "" && !strings.ContainsRune(id, '\x00')
}

func (m readerMark) valid(kind string) bool {
	if !validReaderMarkID(m.ID) || m.Timestamp <= 0 || m.UpdatedAt < m.Timestamp || len(m.Note) > 8192 || len(m.Name) > 512 || len(m.ChapterTitle) > 4096 {
		return false
	}
	if kind == "comic" {
		return m.PageIndex != nil && *m.PageIndex >= 0 && m.ID == "page:"+strconv.Itoa(*m.PageIndex)
	}
	if m.ChapterIndex == nil || *m.ChapterIndex < 0 || (m.PositionRatio != nil && (*m.PositionRatio < 0 || *m.PositionRatio > 1)) {
		return false
	}
	if kind == "highlight" {
		return strings.TrimSpace(m.Text) != "" && len(m.Text) <= 65536 && len(m.Color) <= 32
	}
	return m.PositionRatio != nil
}

func readerMarks(c *gin.Context) {
	userID, comicID, kind := readerAccount(c), c.Param("id"), c.Query("kind")
	if userID == "" || checkComicAccess(c, comicID) != nil {
		return
	}
	if kind != "comic" && kind != "novel" && kind != "highlight" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid bookmark kind"})
		return
	}
	if c.Request.Method == http.MethodGet {
		items, next, err := store.ListReaderMarks(userID, comicID, kind, c.Query("after"))
		if err != nil {
			writeWorkReadError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": items, "next": next})
		return
	}
	var body struct {
		Items      []readerMark `json:"items"`
		Deleted    []readerMark `json:"deleted"`
		ImportOnly bool         `json:"importOnly"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	if err := c.ShouldBindJSON(&body); err != nil || len(body.Items)+len(body.Deleted) > 100 || (body.ImportOnly && len(body.Deleted) > 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid bookmark batch"})
		return
	}
	changes := make([]store.ReaderMarkChange, 0, len(body.Items)+len(body.Deleted))
	maxTime := time.Now().Add(24 * time.Hour).UnixMilli()
	for _, m := range body.Items {
		if m.UpdatedAt == 0 {
			m.UpdatedAt = m.Timestamp
		}
		if !m.valid(kind) || m.UpdatedAt > maxTime {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid bookmark"})
			return
		}
		payload, err := json.Marshal(m)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid bookmark content"})
			return
		}
		changes = append(changes, store.ReaderMarkChange{ID: m.ID, UpdatedAt: m.UpdatedAt, Payload: payload})
	}
	for _, deletion := range body.Deleted {
		if !validReaderMarkID(deletion.ID) || deletion.UpdatedAt <= 0 || deletion.UpdatedAt > maxTime {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid bookmark deletion"})
			return
		}
		changes = append(changes, store.ReaderMarkChange{ID: deletion.ID, UpdatedAt: deletion.UpdatedAt})
	}
	if err := store.MergeReaderMarks(userID, comicID, kind, changes, body.ImportOnly); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Cannot save bookmarks"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func allowPreferenceScope(c *gin.Context, userID, scope string) bool {
	if scope == "global" {
		return true
	}
	kind, id, ok := strings.Cut(scope, ":")
	if !ok || len(id) > 256 || strings.TrimSpace(id) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid preference scope"})
		return false
	}
	var allowed bool
	switch kind {
	case "comic":
		return checkComicAccess(c, id) == nil
	case "library":
		var err error
		allowed, err = store.UserCanViewLibrary(userID, id)
		if err != nil {
			writeWorkReadError(c, err)
			return false
		}
	case "work":
		catalog, err := NewWorkHandler().readCatalog(c, &store.WorkShelfQuery{WorkID: id, Limit: 1})
		if err != nil {
			writeWorkReadError(c, err)
			return false
		}
		allowed = catalog.ByID[id] != nil
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid preference scope"})
		return false
	}
	if !allowed {
		c.JSON(http.StatusForbidden, gin.H{"error": "Cannot access preference scope"})
	}
	return allowed
}

var readerSettingName = regexp.MustCompile(`^[a-z][a-zA-Z0-9]{0,47}$`)

func validSetting(key string, value any) bool {
	if !readerSettingName.MatchString(key) || key == "constructor" || key == "prototype" {
		return false
	}
	switch v := value.(type) {
	case nil, bool:
		return true
	case string:
		return len(v) <= 128
	case float64:
		return v >= -100000 && v <= 100000
	}
	return false
}

func readerPreferences(c *gin.Context) {
	userID, kind, scope := readerAccount(c), c.Query("kind"), c.DefaultQuery("scope", "global")
	if userID == "" {
		return
	}
	if kind != "comic" && kind != "novel" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid preferences kind"})
		return
	}
	if !allowPreferenceScope(c, userID, scope) {
		return
	}
	var patch *store.ReaderPreferencePatch
	if c.Request.Method == http.MethodPut {
		patch = &store.ReaderPreferencePatch{}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32768)
		if err := c.ShouldBindJSON(patch); err != nil || len(patch.Values) > 64 || (patch.ImportOnly && patch.Reset) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid preferences"})
			return
		}
		for key, value := range patch.Values {
			if !validSetting(key, value) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid preference value"})
				return
			}
		}
	}
	values, err := store.ReaderPreferences(userID, kind, scope, patch)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Cannot sync reading preferences"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"values": values})
}
