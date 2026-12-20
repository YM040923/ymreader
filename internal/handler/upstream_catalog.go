package handler

import (
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

const upstreamUnitPrefix = "ymu."

func upstreamUnitID(w service.Work, u service.WorkUnit) string {
	if u.InternalPath == "" {
		return u.ComicID
	}
	return upstreamUnitPrefix + w.ID + "." + u.ID
}

func upstreamCover(id string) string {
	// The app prefixes these paths with its configured server URL, including /upstream.
	return "/api/comics/" + url.PathEscape(id) + "/thumbnail"
}

func upstreamLibraries(c *gin.Context) {
	libs, err := store.GetAccessibleLibrariesWithCount(getUserID(c))
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	layouts, err := store.LibraryLayouts()
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	items := make([]gin.H, 0, len(libs))
	for _, lib := range libs {
		items = append(items, gin.H{"id": lib.ID, "name": lib.Name, "type": lib.Type, "enabled": lib.Enabled,
			"comicCount": lib.FileCount, "shelfCount": lib.WorkCount, "seriesDepth": max(1, layouts[lib.ID].Depth),
			"canManage": false})
	}
	c.JSON(http.StatusOK, gin.H{"libraries": items})
}

func writeUpstreamDirectories(c *gin.Context, library, parent string, crumbs []workDirectoryBreadcrumb, nodes []workDirectoryNode, total, page, size, pages int) {
	layouts, err := store.LibraryLayouts()
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	depth := max(1, layouts[library].Depth)
	for i := range nodes {
		node := &nodes[i]
		node.Depth = 1 + strings.Count(node.Path, "/")
		if node.CoverComicID != "" {
			node.CoverURL = upstreamCover(node.CoverComicID)
		}
	}
	c.JSON(http.StatusOK, gin.H{"libraryId": library, "parent": parent, "seriesDepth": depth,
		"maxDirectoryDepth": depth - 1, "breadcrumbs": crumbs, "directories": nodes,
		"total": total, "page": page, "pageSize": size, "totalPages": pages})
}

func upstreamUnitSection(u service.WorkUnit) string {
	if first, _, ok := strings.Cut(u.DisplayLabel, " / "); ok {
		return strings.TrimSpace(first)
	}
	if parts := strings.Split(u.InternalPath, "/"); len(parts) > 2 {
		return parts[0]
	}
	return ""
}

func upstreamSeries(w service.Work) gin.H {
	sections := make(map[string]bool)
	for _, u := range w.Units {
		if name := upstreamUnitSection(u); name != "" {
			sections[name] = true
		}
	}
	return gin.H{
		"id": w.ID, "libraryId": w.LibraryID, "contentType": "comic", "rootRelativePath": w.RootPath,
		"title": w.Title, "sortTitle": w.Title, "coverComicId": w.CoverComicID, "coverUrl": upstreamCover(store.SeriesShelfIDPrefix + w.ID),
		"coverAspectRatio": w.CoverAspectRatio, "author": w.Author, "description": w.Description, "year": w.Year,
		"publisher": w.Publisher, "language": w.Language, "genre": w.Genre, "status": w.Status, "metadataSource": w.MetadataSource,
		"externalRating": w.ExternalRating, "externalRatingMax": w.ExternalRatingMax, "externalRatingSource": w.ExternalRatingSource,
		"tags": w.Tags, "categories": w.Categories, "itemCount": len(w.Units), "sectionCount": len(sections),
		"completedItemCount": w.CompletedItemCount, "totalReadTime": w.TotalReadTime, "fileSize": w.FileSize,
		"lastReadAt": w.LastReadAt, "isFavorite": w.IsFavorite, "canManage": false, "manualLocked": w.ManualMembership,
		"createdAt": w.AddedAt, "updatedAt": w.UpdatedAt,
	}
}

func upstreamMetadata(w service.Work) store.ComicListItem {
	item := store.ComicListItem{LibraryID: w.LibraryID, ComicType: "comic", Title: w.Title, TitleSortKey: w.Title,
		Author: w.Author, Publisher: w.Publisher, Year: w.Year, Description: w.Description, Genre: w.Genre,
		Language: w.Language, MetadataSource: w.MetadataSource, ExternalRating: w.ExternalRating,
		ExternalRatingSource: w.ExternalRatingSource, Rating: w.Rating, IsFavorite: w.IsFavorite,
		AddedAt: w.AddedAt, UpdatedAt: w.UpdatedAt, SortOrder: w.SortOrder, Tags: w.Tags, Categories: w.Categories,
		FileSize: w.FileSize, LastReadAt: w.LastReadAt, TotalReadTime: w.TotalReadTime, CoverAspectRatio: w.CoverAspectRatio,
		ReadingStatus: w.ReadingStatus, RelativePath: w.RootPath}
	if w.ExternalRatingMax != nil {
		item.ExternalRatingMax = *w.ExternalRatingMax
	}
	return item
}

type upstreamComic struct {
	store.ComicListItem
	Format           string   `json:"format,omitempty"`
	Formats          []string `json:"formats,omitempty"`
	Editions         []gin.H  `json:"editions,omitempty"`
	EditionCount     int      `json:"editionCount,omitempty"`
	PreferredComicID string   `json:"preferredComicId,omitempty"`
	CanDownload      bool     `json:"canDownload"`
	LastReadRatio    *float64 `json:"lastReadPositionRatio,omitempty"`
}

func upstreamUnitComic(w service.Work, u service.WorkUnit, download bool) upstreamComic {
	book := upstreamComic{ComicListItem: upstreamMetadata(w), CanDownload: download, Format: u.Format}
	book.ID = upstreamUnitID(w, u)
	book.Filename = path.Base(strings.ReplaceAll(u.RelativePath, `\`, "/"))
	if u.InternalPath != "" {
		book.Filename, book.Format = u.ID+".cbz", "CBZ"
	}
	book.Title = w.Title
	if len(w.Units) > 1 {
		book.Title = u.DisplayLabel
	}
	// The Android reader discovers adjacent chapters by prefix, then checks membership by ID.
	book.RelativePath = w.RootPath + "/" + book.Filename
	book.CoverURL = upstreamCover(book.ID)
	book.PageCount, book.FileSize = u.PageCount, u.FileSize
	book.IsFavorite, book.Rating, book.TotalReadTime = u.FileFavorite, u.FileRating, u.FileReadTime
	book.LastReadPage, book.LastReadAt, book.ReadingStatus = u.LastReadPage, u.LastReadAt, u.ReadingStatus
	if u.ReadingStatus == "finished" && u.PageCount > 0 {
		book.LastReadPage = u.PageCount - 1
	}
	if len(u.Editions) > 1 {
		book.PreferredComicID = u.ComicID
		for _, alt := range u.Editions {
			book.Formats = append(book.Formats, alt.Format)
			ed := gin.H{"comicId": alt.ComicID, "title": alt.Title, "format": alt.Format, "editionLabel": alt.Format,
				"isCurrent": alt.ID == u.ID, "isPreferred": alt.ID == u.ID, "fileSize": alt.FileSize,
				"pageCount": alt.PageCount, "lastReadPage": alt.LastReadPage, "lastReadAt": alt.LastReadAt,
				"readingStatus": alt.ReadingStatus, "readerUrl": "/reader/" + url.PathEscape(alt.ComicID)}
			if download {
				ed["downloadUrl"] = "/api/comics/" + url.PathEscape(alt.ComicID) + "/download"
			}
			book.Editions = append(book.Editions, ed)
		}
		book.EditionCount = len(book.Editions)
	}
	return book
}

func upstreamShelfItem(w service.Work, download bool) upstreamComic {
	if len(w.Units) == 1 {
		return upstreamUnitComic(w, w.Units[0], download)
	}
	book := upstreamComic{ComicListItem: upstreamMetadata(w)}
	book.ID, book.Filename = store.SeriesShelfIDPrefix+w.ID, "__series__.cbz"
	book.CoverURL = upstreamCover(book.ID)
	book.PageCount, book.ComicCount, book.LastReadPage = len(w.Units), len(w.Units), w.CompletedItemCount
	return book
}

func upstreamFile(file store.ComicListItem, download bool) upstreamComic {
	file.CoverURL = upstreamCover(file.ID)
	return upstreamComic{ComicListItem: file, Format: store.EditionFormat(file.Filename), CanDownload: download, LastReadRatio: file.PositionRatio}
}

func upstreamFiles(c *gin.Context) {
	ids, scoped, err := resolveWorkLibraryScope(c)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	page, size := parseWorkPagination(c)
	filters := parseWorkFilters(c)
	directory := c.Query("directoryPath")
	if !validWorkDirectory(directory) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid directory"})
		return
	}
	opts := store.ComicListOptions{UserID: getUserID(c), LibraryIDs: ids, FilterLibraryIDs: scoped, DirectoryPath: directory,
		ContentType: c.Query("contentType"), Search: filters.search, FavoritesOnly: filters.favoritesOnly,
		Tags: filters.tags, Untagged: filters.untagged, Category: filters.category, Uncategorized: filters.uncategorized,
		ReadingStatus: filters.readingStatus, MetaFilter: filters.metaFilter, SortBy: c.Query("sortBy"),
		SortOrder: c.Query("sortOrder"), Page: page, PageSize: size}
	load := store.GetAllComics
	if opts.SortBy == "pageCount" {
		load = store.GetAllComicsSortedByPageCount
	}
	result, err := load(opts)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	items := make([]upstreamComic, 0, len(result.Comics))
	download := map[string]bool{}
	for _, file := range result.Comics {
		if _, ok := download[file.LibraryID]; !ok {
			download[file.LibraryID], err = store.UserCanDownloadLibrary(opts.UserID, file.LibraryID)
			if err != nil {
				writeWorkReadError(c, err)
				return
			}
		}
		items = append(items, upstreamFile(file, download[file.LibraryID]))
	}
	c.Header("Cache-Control", "private, no-cache")
	c.JSON(http.StatusOK, gin.H{"comics": items, "page": page, "pageSize": result.PageSize, "total": result.Total,
		"totalPages": result.TotalPages, "hasMore": page < result.TotalPages})
}

func upstreamBooks(c *gin.Context) {
	if c.Query("seriesView") != "true" || c.Query("contentType") == "novel" {
		upstreamFiles(c)
		return
	}
	filters := parseWorkFilters(c)
	if dir, ok := c.GetQuery("directoryPath"); ok {
		if !validWorkDirectory(dir) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid directory"})
			return
		}
		filters.directory, filters.directorySet, filters.recursive = dir, dir != "", true
	}
	page, size := parseWorkPagination(c)
	result, err := listFilteredWorks(c, page, size, "", filters)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	items := make([]upstreamComic, 0, len(result.works))
	download := map[string]bool{}
	for _, w := range result.works {
		if _, found := download[w.LibraryID]; !found {
			download[w.LibraryID], err = store.UserCanDownloadLibrary(getUserID(c), w.LibraryID)
			if err != nil {
				writeWorkReadError(c, err)
				return
			}
		}
		items = append(items, upstreamShelfItem(w, download[w.LibraryID]))
	}
	pages := 1
	if size > 0 {
		pages = 1 + max(result.total-1, 0)/size
	}
	c.Header("Cache-Control", "private, no-cache")
	c.JSON(http.StatusOK, gin.H{"comics": items, "page": page, "pageSize": size, "total": result.total, "totalPages": pages, "hasMore": page < pages})
}

func upstreamSeriesList(c *gin.Context) {
	catalog, err := NewWorkHandler().loadWorkCatalog(c)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	items := []gin.H{}
	for _, w := range catalog.matchingWorks(parseWorkFilters(c)) {
		if len(w.Units) > 1 && c.Query("contentType") != "novel" {
			items = append(items, upstreamSeries(w))
		}
	}
	page, size := parseWorkPagination(c)
	total, pages := len(items), 1
	if size > 0 {
		pages = 1 + max(0, total-1)/size
		start := total
		if page <= pages {
			start = (page - 1) * size
		}
		items = items[start : start+min(total-start, size)]
	}
	c.JSON(http.StatusOK, gin.H{"series": items, "total": total, "page": page, "pageSize": size, "totalPages": pages})
}

func upstreamSeriesDetail(c *gin.Context) {
	w := NewWorkHandler().findAccessibleWork(c)
	if w == nil {
		return
	}
	download, err := store.UserCanDownloadLibrary(getUserID(c), w.LibraryID)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	type section struct {
		Title        string  `json:"title"`
		RelativePath string  `json:"relativePath"`
		Items        []gin.H `json:"items"`
	}
	sections := []section{}
	byName := make(map[string]int)
	unsectioned := []gin.H{}
	for i, unit := range w.Units {
		book := upstreamUnitComic(*w, unit, download)
		name := upstreamUnitSection(unit)
		item := gin.H{"comic": book, "sortIndex": i, "displayLabel": strings.TrimPrefix(unit.DisplayLabel, name+" / "),
			"formats": book.Formats, "editions": book.Editions}
		if name == "" {
			unsectioned = append(unsectioned, item)
			continue
		}
		index, exists := byName[name]
		if !exists {
			index = len(sections)
			byName[name] = index
			sections = append(sections, section{Title: name, RelativePath: w.RootPath + "/" + name})
		}
		sections[index].Items = append(sections[index].Items, item)
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"series": upstreamSeries(*w), "sections": sections, "unsectioned": unsectioned})
}

// Upstream's user collections are not the automatically detected series.
func upstreamGroups(c *gin.Context) {
	id := c.Param("id")
	if id != "" {
		if _, err := strconv.Atoi(id); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid group ID"})
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}
	if strings.HasSuffix(c.FullPath(), "/comic-map") {
		c.JSON(http.StatusOK, gin.H{"map": gin.H{}})
	} else {
		c.JSON(http.StatusOK, gin.H{"groups": []gin.H{}})
	}
}
