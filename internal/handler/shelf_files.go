package handler

import (
	"database/sql"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
	"github.com/nowen-reader/nowen-reader/internal/workmodel"
)

func parentDirectory(rel string) string {
	rel = normalizeWorkDirectory(rel)
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return ""
}

func accessibleFiles(c *gin.Context) ([]string, error) {
	ids, err := store.GetUserAccessibleLibraryIDs(getUserID(c))
	if err != nil {
		return nil, err
	}
	requested := append(splitQueryIDs(c.Query("libraryIds")), splitQueryIDs(c.Query("libraryId"))...)
	if len(requested) == 0 {
		return ids, nil
	}
	wanted := make(map[string]bool, len(requested))
	for _, id := range requested {
		wanted[id] = true
	}
	out := ids[:0]
	for _, id := range ids {
		if wanted[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

func loadShelfFiles(q store.ShelfFileQuery, fold bool) ([]store.ShelfFile, int, int, error) {
	page, size := max(1, q.Page), q.Size
	if fold {
		q.Size = 0
	}
	files, total, actual, err := store.ListShelfFiles(q)
	if err != nil {
		return nil, 0, 0, err
	}
	for i := range files {
		f := &files[i]
		f.RelativePath = workmodel.NormalizePath(f.RelativePath)
		f.Format = store.EditionFormat(f.Filename)
		f.CoverURL = "/api/comics/" + url.PathEscape(f.ID) + "/thumbnail"
		if store.IsDrive115Comic(f.ID) {
			f.CoverURL = store.BuildComicCoverURL(f.ID)
		}
		f.EditionMode = "auto"
		if f.GroupID.Valid {
			f.EditionMode = "separate"
			if f.GroupID.String != "" {
				f.EditionMode = "bound"
			}
		}
	}
	if !fold {
		return files, total, actual, nil
	}
	layouts, err := store.LibraryLayouts()
	if err != nil {
		return nil, 0, 0, err
	}
	keys := store.ShelfEditionKeys(files, layouts)
	groups := make(map[string][]store.ShelfFile)
	for _, f := range files {
		if key := keys[f.ID]; key != "" {
			groups[key] = append(groups[key], f)
		}
	}
	out := make([]store.ShelfFile, 0, len(files))
	for _, f := range files {
		focus := f.ID == q.Focus
		if key := keys[f.ID]; key != "" {
			group, ok := groups[key]
			if !ok {
				continue
			}
			delete(groups, key)
			for _, alt := range group {
				focus = focus || q.Focus == alt.ID
				if service.PreferEdition(alt.LastReadAt, f.LastReadAt, alt.Format, f.Format) {
					f = alt
				}
			}
			f.Editions = group
		}
		if focus && size > 0 {
			page = len(out)/size + 1
		}
		out = append(out, f)
	}
	total = len(out)
	if size > 0 {
		page = min(page, 1+max(total-1, 0)/size)
		start := (page - 1) * size
		out = out[start:min(total, start+size)]
	}
	return out, total, page, nil
}

func attachFileTargets(files []store.ShelfFile, libraries []string) error {
	var ids []string
	for _, file := range files {
		if file.Type == "comic" {
			ids = append(ids, file.ID)
		}
		for _, alt := range file.Editions {
			if alt.ID != file.ID && alt.Type == "comic" {
				ids = append(ids, alt.ID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	comics, err := store.GetWorkPageComics(store.ComicListOptions{ContentType: "comic", LibraryIDs: libraries, FilterLibraryIDs: true}, ids)
	if err != nil {
		return err
	}
	works, err := service.BuildLibraryWorks(comics, service.WorkBuildOptions{ProbeInternalArchive: true})
	if err != nil {
		return err
	}
	memberships, err := store.GetWorkMemberships(libraries, true)
	if err != nil {
		return err
	}
	units := make(map[string][]service.WorkUnit)
	for _, work := range works {
		for _, u := range work.Units {
			units[u.ComicID] = append(units[u.ComicID], u)
		}
	}
	attach := func(f *store.ShelfFile) {
		for _, u := range units[f.ID] {
			if f.UnitID == "" || (u.StartPage <= f.LastReadPage && f.LastReadPage < u.StartPage+u.PageCount) {
				f.WorkID, f.UnitID = u.WorkID, u.ID
				if manual := memberships[f.ID]; manual != "" {
					f.WorkID = manual
				}
			}
		}
	}
	for i := range files {
		attach(&files[i])
		for j := range files[i].Editions {
			attach(&files[i].Editions[j])
		}
	}
	return nil
}

// fileReadingWork resolves only the opened file. The ordinary catalog may fall
// back to grouping every library when the shelf is dirty or has manual moves.
func fileReadingWork(c *gin.Context) {
	id := c.Param("id")
	c.Header("Cache-Control", "private, no-store")
	if checkComicAccess(c, id) != nil {
		return
	}
	work, err := readingWorkForFile(getUserID(c), id)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	if work == nil {
		c.Status(http.StatusNoContent)
		return
	}
	c.JSON(http.StatusOK, work)
}

func readingWorkForFile(userID, id string) (*service.Work, error) {
	revision, err := store.LayoutRevision()
	if err != nil {
		return nil, err
	}
	var library, rel, owner, root string
	err = store.DB().QueryRow(`SELECT c.libraryId, COALESCE(NULLIF(c.relativePath,''),c.filename),
		COALESCE(m.workId,''), COALESCE(w.rootPath,'')
		FROM Comic c
		LEFT JOIN WorkMembership m ON m.comicId=c.id
		LEFT JOIN LogicalWork w ON w.id=m.workId AND w.libraryId=c.libraryId
		WHERE c.id=? AND c.type='comic' AND c.libraryId<>''
		AND (m.comicId IS NULL OR (m.libraryId=c.libraryId AND w.id IS NOT NULL))`, id).
		Scan(&library, &rel, &owner, &root)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	layouts, err := store.LibraryLayouts()
	if err != nil {
		return nil, err
	}
	plan, err := store.LibraryFolderPlan(library, layouts[library])
	if err != nil {
		return nil, err
	}
	if owner == "" {
		root = plan[workmodel.NormalizePath(rel)].Root
		if root == "" {
			return nil, nil
		}
		owner = workmodel.StableWorkID(library, root)
	}
	ids, memberships, err := readingWorkMembers(library, owner, root, plan)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	items, err := store.GetWorkPageComics(store.ComicListOptions{
		UserID: userID, ContentType: "comic", LibraryIDs: []string{library}, FilterLibraryIDs: true,
	}, ids)
	if err != nil || len(items) != len(ids) {
		return nil, err
	}
	catalog, err := buildWorkCatalog(items, userID, memberships, true)
	if err != nil {
		return nil, err
	}
	work := catalog.ByID[owner]
	if work == nil || work.LibraryID != library {
		return nil, nil
	}
	current, err := store.LayoutRevision()
	if err != nil || current != revision {
		return nil, err
	}
	view := service.ProjectEditions(*work, "", id)
	for _, unit := range view.Units {
		if unit.ComicID == id && unit.WorkID == owner {
			return &view, nil
		}
	}
	return nil, nil
}

func readingWorkMembers(library, owner, root string, plan map[string]workmodel.Placement) ([]string, map[string]string, error) {
	page, err := store.GetWorkShelfPage(store.WorkShelfQuery{LibraryIDs: []string{library}, WorkID: owner, Limit: 1})
	if err != nil {
		return nil, nil, err
	}
	if page != nil {
		return page.ComicIDs, nil, nil
	}

	// A merge can still receive new automatic chapters. A split, on the
	// other hand, shares its display directory but owns only explicit files.
	if root == "" || workmodel.StableWorkID(library, root) != owner {
		root = ""
	}
	// Index both halves independently. A path prefix is only a candidate:
	// reapply the same depth and grouping rules before opening any archive.
	rows, err := store.DB().Query(`SELECT comicId, '' FROM WorkMembership INDEXED BY WorkMembership_workId_idx
		WHERE workId=? AND libraryId=?
		UNION ALL
		SELECT c.id, COALESCE(NULLIF(c.relativePath,''),c.filename) FROM Comic c INDEXED BY Comic_resolved_path_idx
		WHERE ?<>'' AND COALESCE(c.libraryId,'')=? AND c.type='comic'
		AND COALESCE(NULLIF(c.relativePath,''),c.filename)>=?
		AND COALESCE(NULLIF(c.relativePath,''),c.filename)<?
		AND NOT EXISTS (SELECT 1 FROM WorkMembership m WHERE m.comicId=c.id)`,
		owner, library, root, library, root, root+"\U0010ffff")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var ids []string
	memberships := make(map[string]string)
	for rows.Next() {
		var id, rel string
		if err := rows.Scan(&id, &rel); err != nil {
			return nil, nil, err
		}
		if rel == "" {
			memberships[id] = owner
		} else if plan[workmodel.NormalizePath(rel)].Root != root {
			continue
		}
		ids = append(ids, id)
	}
	return ids, memberships, rows.Err()
}

func listShelfFiles(c *gin.Context) {
	libraries, err := accessibleFiles(c)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	page, size := parseWorkPagination(c)
	if size == 0 {
		size = 40
	}
	size = min(size, 200)
	q := store.ShelfFileQuery{Libraries: libraries, UserID: getUserID(c), Kind: c.Query("contentType"), SortBy: c.Query("sortBy"), SortOrder: c.Query("sortOrder"), Search: c.Query("search"), Focus: c.Query("focus"), Page: page, Size: size}
	view := c.DefaultQuery("view", "files")
	if (view != "files" && view != "editions") || (q.Kind != "" && q.Kind != "comic" && q.Kind != "novel") || len(q.Search) > 512 || len(strings.Fields(q.Search)) > 16 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的文件筛选条件"})
		return
	}
	if dir, set := c.GetQuery("dir"); set {
		if !validWorkDirectory(dir) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效目录"})
			return
		}
		q.Directory = &dir
	}
	files, total, page, err := loadShelfFiles(q, view == "editions")
	if err == nil {
		err = attachFileTargets(files, libraries)
	}
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"files": files, "total": total, "page": page, "pageSize": size, "totalPages": 1 + max(total-1, 0)/size})
}

func fileDirectoryEntries(userID, libraryID string, editions bool) ([]service.Work, error) {
	files, _, _, err := loadShelfFiles(store.ShelfFileQuery{Libraries: []string{libraryID}, UserID: userID}, false)
	if err != nil {
		return nil, err
	}
	entries := make([]service.Work, 0, len(files))
	seen := make(map[string]bool)
	keys := map[string]string{}
	if editions {
		keys = store.ShelfEditionKeys(files, nil)
	}
	for _, f := range files {
		dir := parentDirectory(f.RelativePath)
		if key := keys[f.ID]; key != "" {
			if seen[dir+"\x00"+key] {
				continue
			}
			seen[dir+"\x00"+key] = true
		}
		entries = append(entries, service.Work{RootPath: dir, CoverComicID: f.ID, CoverURL: f.CoverURL})
	}
	return entries, nil
}

func listFileEditions(c *gin.Context) {
	id := c.Param("id")
	if checkComicAccess(c, id) != nil {
		return
	}
	libraries, err := store.GetUserAccessibleLibraryIDs(getUserID(c))
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	files, _, _, err := loadShelfFiles(store.ShelfFileQuery{Libraries: libraries, UserID: getUserID(c), Focus: id, Size: 1}, true)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	if len(files) == 1 && len(files[0].Editions) > 0 {
		files = files[0].Editions
	}
	for _, f := range files {
		if f.ID == id {
			if err := attachFileTargets(files, libraries); err != nil {
				writeWorkReadError(c, err)
				return
			}
			c.Header("Cache-Control", "private, no-store")
			c.JSON(http.StatusOK, gin.H{"editions": files})
			return
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "文件不存在"})
}

func changeFileEditions(c *gin.Context) {
	id := c.Param("id")
	if checkComicAccess(c, id) != nil || checkComicManageAccess(c, id) != nil {
		return
	}
	var body struct {
		ComicIDs []string `json:"comicIds"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
	if c.ShouldBindJSON(&body) != nil || len(body.ComicIDs) > 64 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "版本选择无效"})
		return
	}
	ids := uniqueStrings(append(body.ComicIDs, id))
	revision, err := store.LayoutRevision()
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil || comic.LibraryID == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "文件不存在"})
		return
	}
	var group *string
	switch filepath.Base(c.FullPath()) {
	case "split":
		separate := ""
		group = &separate
	case "bind":
		if len(ids) < 2 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请至少选择两个格式"})
			return
		}
		key := uuid.New().String()
		group = &key
	}
	items, err := store.GetWorkPageComics(store.ComicListOptions{FilterLibraryIDs: true, LibraryIDs: []string{comic.LibraryID}}, ids)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	if len(items) != len(ids) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "只能调整同一书库内的文件"})
		return
	}
	if group != nil && *group != "" {
		formats := map[string]bool{}
		for _, item := range items {
			format := store.EditionFormat(item.Filename)
			if format == "目录" || formats[format] || item.ComicType != comic.ComicType {
				c.JSON(http.StatusBadRequest, gin.H{"error": "请选择不同格式的同类文件"})
				return
			}
			formats[format] = true
		}
		if comic.ComicType == "comic" {
			catalog, err := readScopedWorkCatalog(getUserID(c), []string{comic.LibraryID}, true, nil)
			if err != nil {
				writeWorkReadError(c, err)
				return
			}
			owners := map[string]string{}
			for _, w := range catalog.Works {
				for _, u := range w.Units {
					if u.InternalPath == "" {
						owners[u.ComicID] = w.ID
					}
				}
			}
			for _, selected := range ids {
				if owners[selected] == "" || owners[selected] != owners[id] {
					c.JSON(http.StatusBadRequest, gin.H{"error": "仅能绑定同作品、没有包内分章的完整文件"})
					return
				}
			}
		}
	}
	if err := store.SetEditionChoices(comic.LibraryID, ids, group, revision); err != nil {
		if errors.Is(err, store.ErrLayoutChanged) {
			c.JSON(http.StatusConflict, gin.H{"error": "书库已变化，请刷新后再试"})
		} else {
			writeWorkReadError(c, err)
		}
		return
	}
	completeWorkMutation(c, gin.H{"success": true})
}

func resolvedShelfPath(id string) (string, bool) {
	resolved, err := service.GlobalFileResolver.ResolveContentPath(id)
	if err != nil || resolved.LibraryID == "" {
		return "", false
	}
	root, err := filepath.EvalSymlinks(resolved.RootPath)
	if err != nil {
		return "", false
	}
	file, err := filepath.EvalSymlinks(resolved.AbsolutePath)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(root, file)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", false
	}
	owners, err := service.LoadLibraryOwnership()
	if err != nil || !owners.IsOwnedBy(resolved.LibraryID, file) {
		return "", false
	}
	info, err := os.Stat(file)
	if err != nil || info.IsDir() != resolved.IsFolder || !(info.IsDir() || info.Mode().IsRegular()) {
		return "", false
	}
	return file, resolved.IsFolder
}

func fileLocation(c *gin.Context) {
	id, uid := c.Param("id"), getUserID(c)
	if checkComicAccess(c, id) != nil {
		return
	}
	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "文件不存在"})
		return
	}
	path, folder := resolvedShelfPath(id)
	rel := workmodel.NormalizePath(comic.RelativePath)
	manage, err := store.UserCanManageLibrary(uid, comic.LibraryID)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	download, err := store.UserCanDownloadComic(uid, id)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	result := gin.H{"comicId": id, "libraryId": comic.LibraryID, "relativePath": rel, "directory": parentDirectory(rel), "exists": path != "", "isFolder": folder || strings.HasSuffix(comic.Filename, "/"), "canDownload": download && path != "" && !folder}
	if store.IsDrive115Comic(id) {
		f, lookupErr := store.GetDrive115File(id)
		available := lookupErr == nil && f.Available
		result["exists"] = available
		result["canDownload"] = available && download && len(f.Images) == 0
		result["source"] = "115"
	} else if manage && path != "" {
		result["absolutePath"] = path
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, result)
}

func downloadShelfFile(c *gin.Context) {
	id := c.Param("id")
	if checkComicAccess(c, id) != nil || checkComicDownloadAccess(c, id) != nil {
		return
	}
	if store.IsDrive115Comic(id) {
		serveDriveOriginal(c, id, false)
		return
	}
	path, folder := resolvedShelfPath(id)
	if folder || path == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "没有可下载的原文件"})
		return
	}
	file, err := os.Open(path)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "原文件不可用"})
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		c.JSON(http.StatusNotFound, gin.H{"error": "原文件不可用"})
		return
	}
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name()}))
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	http.ServeContent(c.Writer, c.Request, info.Name(), info.ModTime(), file)
}
