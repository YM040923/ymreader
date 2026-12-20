package handler

import (
	"encoding/json"
	"math"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// The original reader uses pageIndex even for novel chapters. Only highlights
// return chapterIndex. Neither the file ID nor the account comes from the body.
type upstreamMark struct {
	ID            string   `json:"id"`
	ComicID       string   `json:"comicId"`
	PageIndex     *int     `json:"pageIndex,omitempty"`
	ChapterIndex  *int     `json:"chapterIndex,omitempty"`
	ChapterTitle  string   `json:"chapterTitle"`
	PositionRatio *float64 `json:"positionRatio,omitempty"`
	Name          *string  `json:"name,omitempty"`
	Note          string   `json:"note"`
	Text          string   `json:"text,omitempty"`
	Color         string   `json:"color,omitempty"`
	StartOffset   *int     `json:"startOffset,omitempty"`
	CreatedAt     int64    `json:"createdAt"`
	Timestamp     int64    `json:"timestamp,omitempty"`
	UpdatedAt     int64    `json:"updatedAt"`
}

type upstreamMarkScope struct {
	user, file, requested, kind string
	start, count                int
}

func resolveUpstreamMarks(c *gin.Context, asset string) *upstreamMarkScope {
	id := c.Param("id")
	s := &upstreamMarkScope{user: readerAccount(c), file: id, requested: id, kind: "comic"}
	if s.user == "" {
		return nil
	}
	if strings.HasPrefix(id, upstreamUnitPrefix) {
		_, u := upstreamChapter(c)
		if u == nil {
			return nil
		}
		s.file, s.start, s.count = u.ComicID, u.StartPage, u.PageCount
	} else if checkComicAccess(c, id) != nil {
		return nil
	}
	file, err := store.GetComicByIDForUser(s.file, s.user)
	if err != nil {
		writeWorkReadError(c, err)
		return nil
	}
	if file == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comic not found"})
		return nil
	}
	novel := file.ComicType == "novel" || (file.ComicType == "" && service.IsNovelFilename(file.Filename))
	total := file.PageCount
	if total <= 0 && !store.IsDrive115Comic(s.file) {
		if pages, err := service.GetComicPagesContext(c.Request.Context(), s.file); err == nil {
			total, novel = len(pages.Entries), pages.IsNovel
		}
	}
	if total <= 0 || s.start > total-s.count || (novel && s.count != 0) {
		c.JSON(http.StatusConflict, gin.H{"error": "Cannot verify page range"})
		return nil
	}
	if s.count == 0 {
		s.count = total
	}
	if novel {
		s.kind = "novel"
	}
	if asset == "highlight" {
		if !novel {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Highlights require a novel"})
			return nil
		}
		s.kind = "highlight"
	}
	return s
}

func (s *upstreamMarkScope) index(m readerMark) int {
	if s.kind == "comic" {
		return *m.PageIndex - s.start
	}
	return *m.ChapterIndex
}

// Flutter deletes using this local ID without waiting for the POST response.
func (s *upstreamMarkScope) publicID(m readerMark) string {
	if s.kind == "comic" {
		return "comic-page-" + strconv.Itoa(s.index(m))
	}
	return m.ID
}

func (s *upstreamMarkScope) project(m readerMark) upstreamMark {
	out := upstreamMark{ID: s.publicID(m), ComicID: s.requested, ChapterTitle: m.ChapterTitle,
		Note: m.Note, CreatedAt: m.Timestamp, UpdatedAt: m.UpdatedAt}
	if s.kind == "highlight" {
		offset := -1 // native highlights are excerpts, not character ranges
		out.ChapterIndex, out.Text, out.Color, out.StartOffset = m.ChapterIndex, m.Text, m.Color, &offset
	} else {
		page := s.index(m)
		out.PageIndex, out.PositionRatio, out.Name = &page, m.PositionRatio, &m.Name
		if out.PositionRatio == nil {
			out.PositionRatio = new(float64)
		}
	}
	return out
}

func (s *upstreamMarkScope) load(c *gin.Context) map[string]readerMark {
	visible := make(map[string]readerMark)
	for after := ""; ; {
		rows, next, err := store.ListReaderMarks(s.user, s.file, s.kind, after)
		if err != nil {
			writeWorkReadError(c, err)
			return nil
		}
		for _, raw := range rows {
			var m readerMark
			if json.Unmarshal(raw, &m) != nil || !m.valid(s.kind) {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid stored reader mark"})
				return nil
			}
			if i := s.index(m); i >= 0 && i < s.count {
				visible[s.publicID(m)] = m
			}
		}
		if next == "" {
			return visible
		}
		after = next
	}
}

func (s *upstreamMarkScope) list(c *gin.Context, asset string, visible map[string]readerMark) {
	items := make([]upstreamMark, 0, len(visible))
	for _, m := range visible {
		items = append(items, s.project(m))
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if s.kind == "highlight" {
			if *a.ChapterIndex != *b.ChapterIndex {
				return *a.ChapterIndex < *b.ChapterIndex
			}
		} else {
			if *a.PageIndex != *b.PageIndex {
				return *a.PageIndex < *b.PageIndex
			}
			if *a.PositionRatio != *b.PositionRatio {
				return *a.PositionRatio < *b.PositionRatio
			}
		}
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		return a.ID < b.ID
	})
	c.JSON(http.StatusOK, gin.H{asset + "s": items})
}

func (s *upstreamMarkScope) native(raw upstreamMark, now int64) (readerMark, bool) {
	index := raw.PageIndex
	if index == nil {
		index = raw.ChapterIndex
	}
	if index == nil || *index < 0 || *index >= s.count || (raw.ChapterIndex != nil && *raw.ChapterIndex != *index) ||
		(raw.PositionRatio != nil && (*raw.PositionRatio < 0 || *raw.PositionRatio > 1)) {
		return readerMark{}, false
	}
	m := readerMark{ID: strings.TrimSpace(raw.ID), Timestamp: raw.CreatedAt, UpdatedAt: raw.UpdatedAt,
		ChapterTitle: raw.ChapterTitle, Note: raw.Note, PositionRatio: raw.PositionRatio}
	if raw.Name != nil {
		m.Name = *raw.Name
	}
	if m.Timestamp <= 0 {
		m.Timestamp = raw.Timestamp
	}
	if m.Timestamp <= 0 {
		m.Timestamp = now
	}
	if m.UpdatedAt == 0 {
		m.UpdatedAt = m.Timestamp
	}
	switch s.kind {
	case "comic":
		page := s.start + *index
		m.PageIndex = &page
		if strings.HasPrefix(m.ID, "comic-page-") && m.ID != s.publicID(m) {
			return readerMark{}, false
		}
		m.ID = "page:" + strconv.Itoa(page)
	case "novel":
		m.ChapterIndex = index
		if m.PositionRatio == nil {
			m.PositionRatio = new(float64)
		}
		if m.ID == "" {
			m.ID = "bm-" + uuid.NewString()
		}
	case "highlight":
		if raw.ChapterIndex == nil {
			return readerMark{}, false
		}
		m.ChapterIndex, m.Text, m.Color = index, raw.Text, raw.Color
		if m.Color == "" {
			m.Color = "#fbbf24"
		}
		if m.ID == "" {
			m.ID = "hl-" + uuid.NewString()
		}
	}
	return m, m.valid(s.kind)
}

// Legacy migration deduplicates by chapter/position or excerpt as well as ID.
// Use the native import-only merge so retries cannot revive deleted IDs.
func (s *upstreamMarkScope) prepare(c *gin.Context, raw []upstreamMark, visible map[string]readerMark, importing bool) ([]readerMark, bool) {
	byPage := make(map[int][]readerMark)
	if importing && s.kind != "comic" {
		for _, m := range visible {
			byPage[s.index(m)] = append(byPage[s.index(m)], m)
		}
	}
	now := time.Now().UnixMilli()
	marks := make([]readerMark, 0, len(raw))
	for _, input := range raw {
		if s.kind == "highlight" && input.StartOffset != nil && *input.StartOffset != -1 {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "Native highlights do not support character offsets"})
			return nil, false
		}
		m, ok := s.native(input, now)
		if !ok || m.UpdatedAt > now+int64(24*time.Hour/time.Millisecond) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid mark or page outside range"})
			return nil, false
		}
		id := s.publicID(m)
		if prev, exists := visible[id]; exists {
			if importing {
				continue
			}
			m.Timestamp = prev.Timestamp
			if input.UpdatedAt == 0 && input.CreatedAt == 0 && input.Timestamp == 0 {
				m.UpdatedAt = max(now, prev.UpdatedAt+1)
			}
		}
		if importing {
			page := s.index(m)
			duplicate := false
			for _, other := range byPage[page] {
				if (s.kind == "novel" && math.Abs(*m.PositionRatio-*other.PositionRatio) <= 0.001) ||
					(s.kind == "highlight" && m.Text == other.Text) {
					duplicate = true
					break
				}
			}
			if duplicate {
				continue
			}
			visible[id] = m
			byPage[page] = append(byPage[page], m)
		}
		marks = append(marks, m)
	}
	return marks, true
}

func upstreamMarks(asset string, importing bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		s := resolveUpstreamMarks(c, asset)
		if s == nil {
			return
		}
		visible := s.load(c)
		if visible == nil {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
		var marks []readerMark
		switch c.Request.Method {
		case http.MethodGet:
			s.list(c, asset, visible)
			return
		case http.MethodPost:
			var raw []upstreamMark
			if importing {
				var body map[string][]upstreamMark
				if c.ShouldBindJSON(&body) == nil {
					raw = body[asset+"s"]
				}
			} else {
				var input upstreamMark
				if c.ShouldBindJSON(&input) == nil {
					raw = []upstreamMark{input}
				}
			}
			if raw == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid mark payload"})
				return
			}
			var ok bool
			marks, ok = s.prepare(c, raw, visible, importing)
			if !ok {
				return
			}
		case http.MethodPut, http.MethodDelete:
			id := c.Param("markId")
			if s.kind == "comic" {
				index, err := strconv.Atoi(strings.TrimPrefix(id, "comic-page-"))
				if err != nil || index < 0 || index >= s.count || id != "comic-page-"+strconv.Itoa(index) {
					c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid chapter bookmark ID"})
					return
				}
			}
			m, found := visible[id]
			if !found {
				if c.Request.Method == http.MethodDelete {
					c.JSON(http.StatusOK, gin.H{"success": true})
				} else {
					c.JSON(http.StatusNotFound, gin.H{"error": "Mark not found"})
				}
				return
			}
			if c.Request.Method == http.MethodPut {
				var edit struct{ Name, Note, Color string }
				if c.ShouldBindJSON(&edit) != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid mark update"})
					return
				}
				m.Note = edit.Note
				if s.kind != "highlight" {
					m.Name = edit.Name
				} else if edit.Color != "" {
					m.Color = edit.Color
				}
			}
			m.UpdatedAt = max(time.Now().UnixMilli(), m.UpdatedAt+1)
			marks = []readerMark{m}
		}
		s.save(c, asset, marks, importing)
	}
}

func (s *upstreamMarkScope) save(c *gin.Context, asset string, marks []readerMark, importing bool) {
	deleting := c.Request.Method == http.MethodDelete
	changes := make([]store.ReaderMarkChange, 0, len(marks))
	maxTime := time.Now().Add(24 * time.Hour).UnixMilli()
	for _, m := range marks {
		if !m.valid(s.kind) || m.UpdatedAt > maxTime {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid reader mark"})
			return
		}
		change := store.ReaderMarkChange{ID: m.ID, UpdatedAt: m.UpdatedAt}
		if !deleting {
			payload, err := json.Marshal(m)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid mark content"})
				return
			}
			change.Payload = payload
		}
		changes = append(changes, change)
	}
	if len(changes) > 0 {
		if err := store.MergeReaderMarks(s.user, s.file, s.kind, changes, importing); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Cannot save reader marks"})
			return
		}
	}
	// Merge can ignore a stale write or an import over a tombstone. Never echo
	// the submitted payload as if it had won the native clock comparison.
	visible := s.load(c)
	if visible == nil {
		return
	}
	if importing {
		s.list(c, asset, visible)
		return
	}
	saved, found := visible[s.publicID(marks[0])]
	if deleting && !found {
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}
	if !deleting && found && reflect.DeepEqual(saved, marks[0]) {
		c.JSON(http.StatusOK, gin.H{asset: s.project(saved)})
		return
	}
	c.JSON(http.StatusConflict, gin.H{"error": "Reader mark changed; reload before retrying"})
}
