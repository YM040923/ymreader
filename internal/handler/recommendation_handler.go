package handler

import (
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type RecommendationHandler struct{}

func NewRecommendationHandler() *RecommendationHandler { return &RecommendationHandler{} }

// Recommendations, including the upstream reader, only use enabled libraries
// even for administrators. An empty intersection must stay an empty scope.
func recommendationLibraryIDs(c *gin.Context) ([]string, error) {
	accessible, err := store.GetUserAccessibleLibraryIDs(getUserID(c))
	requested := append(splitQueryIDs(c.Query("libraryIds")), splitQueryIDs(c.Query("libraryId"))...)
	if err != nil || len(requested) == 0 {
		return accessible, err
	}
	want := make(map[string]bool, len(requested))
	for _, id := range requested {
		want[id] = true
	}
	var ids []string
	for _, id := range accessible {
		if want[id] {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// GET /api/recommendations?view=work&limit=30&shuffle=true&previousIds=...
// Without view=work (including view=files), keep physical file identities.
func (h *RecommendationHandler) GetRecommendations(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	uid := getUserID(c)
	if uid == "" {
		c.JSON(401, gin.H{"error": "Unauthorized"})
		return
	}
	libraryIDs, err := recommendationLibraryIDs(c)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	limit, err := strconv.Atoi(c.Query("limit"))
	if err != nil || limit <= 0 {
		limit = 20
	}
	seed, err := strconv.ParseInt(c.Query("seed"), 10, 64)
	if err != nil {
		seed = 0
	}
	if shuffle := c.Query("shuffle"); (shuffle == "true" || shuffle == "1") && seed == 0 {
		seed = time.Now().UnixNano()
	}
	exclude := c.Query("excludeRead")
	opts := service.RecommendationOptions{
		WorkView:    c.Query("view") == "work",
		ContentType: strings.ToLower(strings.TrimSpace(c.Query("contentType"))),
		Limit:       limit,
		ExcludeRead: exclude == "true" || exclude == "1",
		Seed:        seed,
	}
	var works []service.Work
	if opts.WorkView {
		opts.Limit = min(opts.Limit, 100)
		for _, raw := range c.QueryArray("previousIds") {
			opts.PreviousIDs = append(opts.PreviousIDs, splitQueryIDs(raw)...)
		}
		opts.PreviousIDs = uniqueStrings(opts.PreviousIDs)
		if opts.ContentType != "novel" {
			// Same cached read as WorkHandler.loadWorkCatalog, with the enabled
			// library intersection above shared by comics and novels.
			catalog, err := readScopedWorkCatalog(uid, libraryIDs, true, nil)
			if err != nil {
				writeWorkReadError(c, err)
				return
			}
			works = catalog.visibleWorks()
		}
	}
	var files []store.ComicListItem
	if len(libraryIDs) > 0 && (!opts.WorkView || opts.ContentType != "comic") {
		query := store.ComicListOptions{UserID: uid, LibraryIDs: libraryIDs, FilterLibraryIDs: true}
		if opts.WorkView || opts.ContentType == "novel" {
			query.ContentType = "novel"
		}
		// The legacy file view also accepts empty types as comics. GetAllComics
		// with UserID reads personal state, not the global Comic progress.
		result, err := store.GetAllComics(query)
		if err != nil {
			writeWorkReadError(c, err)
			return
		}
		files = result.Comics
	}
	c.JSON(200, gin.H{"recommendations": service.GetRecommendations(works, files, opts)})
}

// GET /api/recommendations/similar/:id?limit=10
func (h *RecommendationHandler) GetSimilar(c *gin.Context) {
	comicID := c.Param("id")
	if comicID == "" {
		c.JSON(400, gin.H{"error": "comic id required"})
		return
	}
	if err := checkComicAccess(c, comicID); err != nil {
		return
	}

	limit := 10
	if l := c.Query("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = n
		}
	}

	var libraryIDs []string
	filterLibraryIDs := false
	if uid := getUserID(c); uid != "" {
		filterLibraryIDs = true
		if ids, err := store.GetUserAccessibleLibraryIDs(uid); err == nil {
			libraryIDs = ids
		}
	}
	similar, err := service.GetSimilarComics(comicID, limit, filterLibraryIDs, libraryIDs...)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to get similar comics"})
		return
	}

	c.JSON(200, gin.H{"similar": similar})
}
