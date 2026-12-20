package handler

import (
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/nowen-reader/nowen-reader/internal/middleware"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type WorkHandler struct{}

func NewWorkHandler() *WorkHandler { return &WorkHandler{} }

// Catalog entries are immutable after publication. Sort and write paths own their copies.
type workCatalog struct {
	Works []service.Work
	ByID  map[string]*service.Work
	Total int
	paged bool

	nextCursor string
	next       *store.WorkShelfCursor

	visibleOnce sync.Once
	visible     []service.Work
	searchOnce  sync.Once
	searchIndex workSearchIndex

	fileStatsOnce sync.Once
	fileStats     *store.FileStats
	folderOnce    sync.Once
	folders       []*store.FolderTreeNode
}

type workCatalogCacheEntry struct {
	fingerprint string
	ready       chan struct{}
	catalog     *workCatalog
	err         error
	used        uint64
}

type workCatalogCache struct {
	mu      sync.Mutex
	entries map[string]*workCatalogCacheEntry
	clock   uint64
	limit   int
}

func newWorkCatalogCache() *workCatalogCache {
	return &workCatalogCache{entries: make(map[string]*workCatalogCacheEntry), limit: 4}
}

var globalWorkCatalogCache = newWorkCatalogCache()
var workPageCache = &workCatalogCache{entries: make(map[string]*workCatalogCacheEntry), limit: 32}

func resetWorkCatalogCache() {
	for _, cache := range []*workCatalogCache{globalWorkCatalogCache, workPageCache} {
		cache.mu.Lock()
		clear(cache.entries)
		cache.mu.Unlock()
	}
}

func (cache *workCatalogCache) get(key, fingerprint string, loader func() (*workCatalog, error)) (*workCatalog, error) {
	cache.mu.Lock()
	cache.clock++
	if entry := cache.entries[key]; entry != nil && entry.fingerprint == fingerprint {
		entry.used = cache.clock
		cache.mu.Unlock()
		<-entry.ready
		return entry.catalog, entry.err
	}
	entry := &workCatalogCacheEntry{fingerprint: fingerprint, ready: make(chan struct{}), used: cache.clock}
	cache.entries[key] = entry
	if len(cache.entries) > cache.limit {
		oldest := key
		for candidate, other := range cache.entries {
			if other.used < cache.entries[oldest].used {
				oldest = candidate
			}
		}
		delete(cache.entries, oldest)
	}
	cache.mu.Unlock()
	defer func() {
		cache.mu.Lock()
		if (entry.err != nil || entry.catalog == nil) && cache.entries[key] == entry {
			delete(cache.entries, key)
		}
		close(entry.ready)
		cache.mu.Unlock()
	}()
	entry.err = fmt.Errorf("catalog load interrupted")
	entry.catalog, entry.err = loader()
	return entry.catalog, entry.err
}

func indexWorkCatalog(works []service.Work) *workCatalog {
	if works == nil {
		works = []service.Work{}
	}
	catalog := &workCatalog{Works: works, Total: len(works), ByID: make(map[string]*service.Work, len(works))}
	for index := range works {
		catalog.ByID[works[index].ID] = &works[index]
	}
	return catalog
}

func (h *WorkHandler) List(c *gin.Context) {
	h.listWithResponseKey(c, "works")
}

func (h *WorkHandler) ListAsComics(c *gin.Context) {
	h.listWithResponseKey(c, "comics")
}

type workListPage struct {
	works          []service.Work
	total          int
	page           int
	nextCursor     string
	cursorAccepted bool
}

// The catalog picker still consumes just the numbered page and total.
func (h *WorkHandler) listPage(c *gin.Context, page, pageSize int) ([]service.Work, int, error) {
	result, err := h.listWorks(c, page, pageSize, "")
	return result.works, result.total, err
}

func (h *WorkHandler) listWorks(c *gin.Context, page, pageSize int, cursor string) (workListPage, error) {
	return listFilteredWorks(c, page, pageSize, cursor, parseWorkFilters(c))
}

func listFilteredWorks(c *gin.Context, page, pageSize int, cursor string, filters workFilters) (workListPage, error) {
	sortBy, sortOrder := c.DefaultQuery("sortBy", "title"), c.DefaultQuery("sortOrder", "asc")
	var query *store.WorkShelfQuery
	if pageSize > 0 && pageSize <= 500 && sortBy != "random" && !strings.ContainsRune(filters.search, 0) {
		maxInt := int(^uint(0) >> 1)
		query = &store.WorkShelfQuery{
			SortBy: sortBy, Descending: strings.EqualFold(sortOrder, "desc"),
			Limit: pageSize, Offset: min(page-1, maxInt/pageSize) * pageSize,
			Filters: store.WorkShelfFilters{
				UserID: getUserID(c), Search: filters.search, ReadingStatus: filters.readingStatus,
				MetaFilter: filters.metaFilter, Directory: filters.directory, DirectorySet: filters.directorySet, Recursive: filters.recursive,
				Tags: filters.tags, Untagged: filters.untagged, Category: filters.category,
				Uncategorized: filters.uncategorized || filters.category == "uncategorized",
			},
		}
		if filters.favoritesOnly {
			query.Filters.FavoriteUser = getUserID(c)
		}
	}
	libraryIDs, filtered, err := resolveWorkLibraryScope(c)
	if err != nil {
		return workListPage{}, err
	}
	_, explicitPage := c.GetQuery("page")
	catalog, err := readScopedWorkPage(getUserID(c), libraryIDs, filtered, query, cursor, !explicitPage)
	if err != nil {
		return workListPage{}, err
	}
	if catalog.paged {
		if query.After != nil {
			page = 1 + query.After.Offset/pageSize
		}
		return workListPage{
			works: catalog.visibleWorks(), total: catalog.Total, page: page,
			nextCursor: catalog.nextCursor, cursorAccepted: query.After != nil,
		}, nil
	}
	works := catalog.matchingWorks(filters)
	total := len(works)
	if total == 0 || (pageSize > 0 && page-1 > (total-1)/pageSize) {
		return workListPage{works: []service.Work{}, total: total, page: page}, nil
	}
	// A single draw needs neither a copy of the full catalog nor a shuffle.
	if sortBy == "random" && pageSize == 1 {
		index := rand.Intn(total)
		if total > 1 && works[index].ID == c.Query("excludeWorkId") {
			index = (index + 1 + rand.Intn(total-1)) % total
		}
		return workListPage{works: []service.Work{works[index]}, total: total, page: page}, nil
	}
	if filters.empty() {
		works = append([]service.Work(nil), works...)
	}
	sortWorks(works, sortBy, sortOrder)
	if pageSize > 0 {
		start := (page - 1) * pageSize
		works = works[start : start+min(total-start, pageSize)]
	}
	return workListPage{works: works, total: total, page: page}, nil
}

func (h *WorkHandler) listWithResponseKey(c *gin.Context, responseKey string) {
	page, pageSize := parseWorkPagination(c)
	result, err := h.listWorks(c, page, pageSize, c.Query("cursor"))
	if err != nil {
		log.Printf("[works] list failed: %v", err)
		writeWorkReadError(c, err)
		return
	}
	totalPages := 1
	if pageSize > 0 && result.total > 0 {
		totalPages = 1 + (result.total-1)/pageSize
	}
	body := gin.H{
		responseKey: result.works, "total": result.total, "page": result.page,
		"pageSize": pageSize, "totalPages": totalPages,
	}
	if result.nextCursor != "" {
		body["nextCursor"] = result.nextCursor
	}
	if c.Query("cursor") != "" {
		body["cursorAccepted"] = result.cursorAccepted
	}
	c.Header("Cache-Control", "private, no-cache")
	c.JSON(http.StatusOK, body)
}

func (h *WorkHandler) Get(c *gin.Context) {
	work := h.findAccessibleWork(c)
	if work == nil {
		return
	}
	if c.Query("recall") == "1" {
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, struct {
			*service.Work
			RecallPages []int `json:"recallPages,omitempty"`
		}{work, workRecallPages(getUserID(c), work)})
		return
	}
	c.JSON(http.StatusOK, work)
}

func workRecallPages(userID string, work *service.Work) []int {
	if userID == "" || work.ContinueComicID == "" || work.ContinueUnitID == "" || work.ContinuePage <= 0 {
		return nil
	}
	// Only the projected chapters belong to this view, not gaps or other editions.
	inUnit := func(page int, unitID string) bool {
		for i := range work.Units {
			u := &work.Units[i]
			if u.WorkID == work.ID && u.ComicID == work.ContinueComicID && (unitID == "" || u.ID == unitID) &&
				u.StartPage >= 0 && page >= u.StartPage && page-u.StartPage < u.PageCount {
				return true
			}
		}
		return false
	}
	if !inUnit(work.ContinuePage, work.ContinueUnitID) {
		return nil
	}
	pages, err := store.GetRecallPages(userID, work.ContinueComicID, work.ContinuePage, func(page int) bool {
		return inUnit(page, "")
	})
	if err != nil {
		return nil
	}
	return pages
}

func (h *WorkHandler) Units(c *gin.Context) {
	work := h.findAccessibleWork(c)
	if work == nil {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"workId": work.ID,
		"title":  work.Title,
		"units":  work.Units,
		"total":  len(work.Units),
	})
}

func (h *WorkHandler) findAccessibleWork(c *gin.Context) *service.Work {
	id := strings.TrimSpace(c.Param("id"))
	catalog, err := h.readCatalog(c, &store.WorkShelfQuery{WorkID: id, Limit: 1})
	if err != nil {
		log.Printf("[works] detail failed: %v", err)
		writeWorkReadError(c, err)
		return nil
	}
	if work := catalog.ByID[id]; work != nil {
		view := service.ProjectEditions(*work, c.Query("unitId"), c.Query("comicId"))
		return &view
	}
	// Do not reveal whether a Work exists in an inaccessible library.
	c.JSON(http.StatusNotFound, gin.H{"error": "Work not found"})
	return nil
}

func writeWorkReadError(c *gin.Context, err error) {
	if store.IsSQLiteBusyError(err) {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "database is busy", "code": "database_busy",
		})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{
		"error": "Failed to fetch works", "code": "load_failed",
	})
}

func (h *WorkHandler) loadWorks(c *gin.Context) ([]service.Work, error) {
	catalog, err := h.loadWorkCatalog(c)
	if err != nil {
		return nil, err
	}
	return catalog.Works, nil
}

func (h *WorkHandler) loadWorkCatalog(c *gin.Context) (*workCatalog, error) {
	return h.readCatalog(c, nil)
}

func (h *WorkHandler) readCatalog(c *gin.Context, page *store.WorkShelfQuery) (*workCatalog, error) {
	userID := getUserID(c)
	libraryIDs, filtered, err := resolveWorkLibraryScope(c)
	if err != nil {
		return nil, err
	}
	return readScopedWorkCatalog(userID, libraryIDs, filtered, page)
}

func readScopedWorkCatalog(userID string, libraryIDs []string, filtered bool, page *store.WorkShelfQuery) (*workCatalog, error) {
	return readScopedWorkPage(userID, libraryIDs, filtered, page, "", false)
}

// Opaque handles reference only already-published pages in the bounded page
// cache. Never trust a client-supplied position, total, scope or revision.
func (cache *workCatalogCache) continuation(prefix, fingerprint, token string) *store.WorkShelfCursor {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	for key, entry := range cache.entries {
		if entry.fingerprint != fingerprint || !strings.HasPrefix(key, prefix) {
			continue
		}
		select {
		case <-entry.ready:
			if entry.catalog != nil && entry.catalog.nextCursor == token {
				return entry.catalog.next
			}
		default:
		}
	}
	return nil
}

func readScopedWorkPage(userID string, libraryIDs []string, filtered bool, page *store.WorkShelfQuery, cursor string, inferPage bool) (*workCatalog, error) {
	if filtered && len(libraryIDs) == 0 {
		return indexWorkCatalog(nil), nil
	}
	fingerprint, err := store.GetWorkSourceFingerprint(userID, libraryIDs, filtered)
	if err != nil {
		return nil, err
	}
	key := workCatalogCacheKey(userID, libraryIDs, filtered)
	opts := store.ComicListOptions{ContentType: "comic", SortBy: "title", SortOrder: "asc", UserID: userID, LibraryIDs: libraryIDs, FilterLibraryIDs: filtered}
	if page != nil {
		page.LibraryIDs = libraryIDs
		prefix := fmt.Sprintf("%s|%q|%q|%t|%d|%#v|", key, page.WorkID, page.SortBy, page.Descending, page.Limit, page.Filters)
		page.After = nil
		if cursor != "" && page.WorkID == "" {
			after := workPageCache.continuation(prefix, fingerprint, cursor)
			if after != nil && (inferPage || page.Offset == after.Offset) {
				page.After, page.Offset = after, after.Offset
			}
		}
		// A valid seek and a random jump to the same page are interchangeable.
		pageKey := prefix + strconv.Itoa(page.Offset)
		result, err := workPageCache.get(pageKey, fingerprint, func() (*workCatalog, error) {
			return loadIndexedWorks(opts, *page, fingerprint)
		})
		if err != nil || result != nil {
			return result, err
		}
	}
	return globalWorkCatalogCache.get(key, fingerprint, func() (*workCatalog, error) {
		result, err := store.GetAllComics(opts)
		if err != nil {
			return nil, err
		}
		if err := hydrateWorkLibraryIDs(result.Comics); err != nil {
			return nil, err
		}
		memberships, err := store.GetWorkMemberships(libraryIDs, filtered)
		if err != nil {
			return nil, err
		}
		return buildWorkCatalog(result.Comics, userID, memberships, false)
	})
}

func loadIndexedWorks(opts store.ComicListOptions, q store.WorkShelfQuery, fingerprint string) (*workCatalog, error) {
	page, err := store.GetWorkShelfPage(q)
	if err != nil || page == nil {
		return nil, err
	}
	items, err := store.GetWorkPageComics(opts, page.ComicIDs)
	if err != nil || len(items) != len(page.ComicIDs) {
		return nil, err
	}
	catalog, err := buildWorkCatalog(items, opts.UserID, nil, true)
	if err != nil || len(catalog.Works) != len(page.WorkIDs) {
		return nil, err
	}
	// An intervening scan or regrouping must not publish a partially populated page.
	current, err := store.GetWorkSourceFingerprint(opts.UserID, opts.LibraryIDs, opts.FilterLibraryIDs)
	if err != nil || current != fingerprint {
		return nil, err
	}
	ordered := make([]service.Work, 0, len(page.WorkIDs))
	for _, id := range page.WorkIDs {
		work := catalog.ByID[id]
		if work == nil {
			return nil, nil
		}
		ordered = append(ordered, *work)
	}
	catalog = indexWorkCatalog(ordered)
	catalog.Total = page.Total
	catalog.paged = true
	if page.Next != nil {
		catalog.next, catalog.nextCursor = page.Next, uuid.NewString()
	}
	return catalog, nil
}

func buildWorkCatalog(comics []store.ComicListItem, userID string, memberships map[string]string, paged bool) (*workCatalog, error) {
	layouts, err := store.LibraryLayouts()
	if err != nil {
		return nil, err
	}
	var works []service.Work
	if paged {
		works, err = service.BuildLibraryWorks(comics, service.WorkBuildOptions{ProbeInternalArchive: true, Layouts: layouts})
		if err != nil {
			return nil, err
		}
	} else {
		works = service.BuildWorksFromComicList(comics, service.WorkBuildOptions{ProbeInternalArchive: true, Layouts: layouts})
	}
	if len(memberships) > 0 {
		manualIDs := make([]string, 0, len(memberships))
		for _, workID := range memberships {
			manualIDs = append(manualIDs, workID)
		}
		manualRows, err := store.GetLogicalWorksByIDs(manualIDs)
		if err != nil {
			return nil, err
		}
		comicSources := make(map[string]store.ComicListItem, len(comics))
		for _, comic := range comics {
			comicSources[comic.ID] = comic
		}
		works = service.ApplyManualWorkMemberships(works, memberships, manualRows, comicSources)
	}
	workIDs := make([]string, 0, len(works))
	var comicIDs, unitIDs []string
	for _, work := range works {
		workIDs = append(workIDs, work.ID)
		if work.MetadataHostType == "comic" {
			comicIDs = append(comicIDs, work.MetadataHostID)
		}
		if paged {
			for _, unit := range work.Units {
				unitIDs = append(unitIDs, unit.ID)
			}
		}
	}
	statuses, err := store.GetComicWorkStatuses(comicIDs)
	if err != nil {
		return nil, err
	}
	service.ApplyComicWorkStatuses(works, statuses)
	orders, err := store.GetWorkSortOrders(workIDs)
	if err != nil {
		return nil, err
	}
	service.ApplyWorkSortOrders(works, orders)
	if err := service.ApplyPersistedLogicalWorks(works); err != nil {
		return nil, err
	}
	var titles map[string]string
	if paged {
		titles, err = store.GetWorkUnitTitles(unitIDs)
	} else {
		titles, err = store.GetAllWorkUnitTitles()
	}
	if err != nil {
		return nil, err
	}
	service.ApplyChapterTitleOverrides(works, titles)
	progress, err := store.GetUserWorkProgresses(userID, workIDs)
	if err != nil {
		return nil, err
	}
	service.ApplyUserWorkProgress(works, progress)
	if err := service.PrepareWorkEditions(works, comics, layouts); err != nil {
		return nil, err
	}
	return indexWorkCatalog(works), nil
}

func workCatalogCacheKey(userID string, libraryIDs []string, filterLibraries bool) string {
	ids := append([]string(nil), libraryIDs...)
	sort.Strings(ids)
	return fmt.Sprintf("%q|%t|%q", userID, filterLibraries, ids)
}

func hydrateWorkLibraryIDs(comics []store.ComicListItem) error {
	ids := make([]string, 0, len(comics))
	for _, comic := range comics {
		if comic.LibraryID == "" {
			ids = append(ids, comic.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	libraryByComic, err := store.GetComicsLibraryIDsByIDs(ids)
	if err != nil {
		return err
	}
	for index := range comics {
		if comics[index].LibraryID == "" {
			comics[index].LibraryID = libraryByComic[comics[index].ID]
		}
	}
	return nil
}

func resolveWorkLibraryScope(c *gin.Context) ([]string, bool, error) {
	user := middleware.GetCurrentUser(c)
	if user == nil {
		return nil, true, nil
	}
	requested := append(splitQueryIDs(c.Query("libraryIds")), splitQueryIDs(c.Query("libraryId"))...)
	requested = uniqueStrings(requested)
	if user.Role == "admin" {
		return requested, len(requested) > 0, nil
	}
	accessible, err := store.GetUserAccessibleLibraryIDs(user.ID)
	if err != nil {
		return nil, true, err
	}
	if len(requested) == 0 {
		return accessible, true, nil
	}
	allowed := make(map[string]struct{}, len(accessible))
	for _, id := range accessible {
		allowed[id] = struct{}{}
	}
	intersection := make([]string, 0, len(requested))
	for _, id := range requested {
		if _, ok := allowed[id]; ok {
			intersection = append(intersection, id)
		}
	}
	return intersection, true, nil
}

type workFilters struct {
	search        string
	tags          []string
	favoritesOnly bool
	category      string
	readingStatus string
	metaFilter    string
	uncategorized bool
	untagged      bool
	directory     string
	directorySet  bool
	recursive     bool
}

func parseWorkFilters(c *gin.Context) workFilters {
	directory, directorySet := c.GetQuery("dir")
	return workFilters{
		search:        strings.TrimSpace(c.Query("search")),
		tags:          splitQueryIDs(c.Query("tags")),
		favoritesOnly: c.Query("favorites") == "true",
		category:      strings.TrimSpace(c.Query("category")),
		readingStatus: strings.TrimSpace(c.Query("readingStatus")),
		metaFilter:    strings.TrimSpace(c.Query("metaFilter")),
		uncategorized: c.Query("uncategorized") == "true",
		untagged:      c.Query("untagged") == "true",
		directory:     normalizeWorkDirectory(directory),
		directorySet:  directorySet,
	}
}

func (filters workFilters) empty() bool {
	return filters.search == "" && len(filters.tags) == 0 && !filters.favoritesOnly &&
		filters.category == "" && filters.readingStatus == "" && filters.metaFilter == "" &&
		!filters.uncategorized && !filters.untagged && !filters.directorySet
}

func filterWorks(works []service.Work, filters workFilters) []service.Work {
	if filters.empty() {
		return works
	}
	terms := strings.Fields(strings.ToLower(filters.search))
	result := make([]service.Work, 0, len(works))
	for _, work := range works {
		if !workMatchesFilters(work, filters, terms) {
			continue
		}
		result = append(result, work)
	}
	return result
}

func workMatchesFilters(work service.Work, filters workFilters, terms []string) bool {
	if filters.directorySet {
		dir := workDirectoryPath(work)
		if dir != filters.directory && !(filters.recursive && strings.HasPrefix(dir, filters.directory+"/")) {
			return false
		}
	}
	for _, term := range terms {
		if !workContainsSearch(work, term) {
			return false
		}
	}
	if filters.favoritesOnly && !work.IsFavorite {
		return false
	}
	if filters.readingStatus != "" && !strings.EqualFold(work.ReadingStatus, filters.readingStatus) {
		return false
	}
	hasMetadata := workHasMetadata(work)
	if filters.metaFilter == "with" && !hasMetadata {
		return false
	}
	if filters.metaFilter == "missing" && hasMetadata {
		return false
	}
	if filters.untagged && len(work.Tags) > 0 {
		return false
	}
	if len(filters.tags) > 0 && !workHasAnyTag(work, filters.tags) {
		return false
	}
	if filters.uncategorized || filters.category == "uncategorized" {
		if len(work.Categories) > 0 {
			return false
		}
	} else if filters.category != "" && !workHasCategory(work, filters.category) {
		return false
	}
	return true
}

func workHasMetadata(work service.Work) bool {
	return service.WorkHasMetadata(work)
}

func workContainsSearch(work service.Work, query string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	for _, value := range []string{
		work.Title, work.RootPath, work.Author, work.Publisher,
		work.Description, work.Genre,
	} {
		if strings.Contains(strings.ToLower(value), query) {
			return true
		}
	}
	for _, unit := range work.Units {
		if strings.Contains(strings.ToLower(unit.DisplayLabel), query) ||
			strings.Contains(strings.ToLower(unit.Title), query) {
			return true
		}
	}
	return false
}

func workHasAnyTag(work service.Work, requested []string) bool {
	tags := make(map[string]struct{}, len(work.Tags))
	for _, tag := range work.Tags {
		tags[strings.ToLower(strings.TrimSpace(tag.Name))] = struct{}{}
	}
	for _, tag := range requested {
		if _, ok := tags[strings.ToLower(strings.TrimSpace(tag))]; ok {
			return true
		}
	}
	return false
}

func workHasCategory(work service.Work, requested string) bool {
	requested = strings.ToLower(strings.TrimSpace(requested))
	for _, category := range work.Categories {
		if strings.EqualFold(category.Slug, requested) || strings.EqualFold(category.Name, requested) {
			return true
		}
	}
	return false
}

func sortWorks(works []service.Work, sortBy, sortOrder string) {
	if sortBy == "random" {
		rand.Shuffle(len(works), func(i, j int) { works[i], works[j] = works[j], works[i] })
		return
	}
	descending := strings.EqualFold(sortOrder, "desc")
	sort.SliceStable(works, func(i, j int) bool {
		left, right := works[i], works[j]
		less := false
		switch sortBy {
		case "addedAt":
			less = left.AddedAt < right.AddedAt
		case "updatedAt":
			less = left.UpdatedAt < right.UpdatedAt
		case "custom":
			less = left.SortOrder < right.SortOrder
		case "lastReadAt":
			less = compareOptionalStrings(left.LastReadAt, right.LastReadAt) < 0
		case "rating":
			less = compareOptionalInts(left.Rating, right.Rating) < 0
		case "fileSize":
			less = left.FileSize < right.FileSize
		case "pageCount":
			less = left.PageCount < right.PageCount
		default:
			less = naturalWorkLess(left.Title, right.Title)
		}
		if descending {
			return !less && !workSortEqual(left, right, sortBy)
		}
		return less
	})
}

func naturalWorkLess(left, right string) bool {
	return service.NaturalLess(left, right)
}

func workSortEqual(left, right service.Work, sortBy string) bool {
	switch sortBy {
	case "addedAt":
		return left.AddedAt == right.AddedAt
	case "updatedAt":
		return left.UpdatedAt == right.UpdatedAt
	case "custom":
		return left.SortOrder == right.SortOrder
	case "lastReadAt":
		return compareOptionalStrings(left.LastReadAt, right.LastReadAt) == 0
	case "rating":
		return compareOptionalInts(left.Rating, right.Rating) == 0
	case "fileSize":
		return left.FileSize == right.FileSize
	case "pageCount":
		return left.PageCount == right.PageCount
	default:
		return !naturalWorkLess(left.Title, right.Title) && !naturalWorkLess(right.Title, left.Title)
	}
}

func compareOptionalStrings(left, right *string) int {
	if left == nil && right == nil {
		return 0
	}
	if left == nil {
		return -1
	}
	if right == nil {
		return 1
	}
	return strings.Compare(*left, *right)
}

func compareOptionalInts(left, right *int) int {
	if left == nil && right == nil {
		return 0
	}
	if left == nil {
		return -1
	}
	if right == nil {
		return 1
	}
	if *left < *right {
		return -1
	}
	if *left > *right {
		return 1
	}
	return 0
}

func parseWorkPagination(c *gin.Context) (int, int) {
	page := 1
	pageSize := 0
	if value, err := strconv.Atoi(c.DefaultQuery("page", "1")); err == nil && value > 0 {
		page = value
	}
	if value, err := strconv.Atoi(c.Query("pageSize")); err == nil && value > 0 {
		pageSize = value
	}
	return page, pageSize
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
