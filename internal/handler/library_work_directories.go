package handler

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

const (
	defaultWorkDirectoryPageSize = 100
	maxWorkDirectoryPageSize     = 500
)

type workDirectoryBreadcrumb struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type workDirectoryNode struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	WorkCount    int    `json:"workCount"`
	HasChildren  bool   `json:"hasChildren"`
	CoverURL     string `json:"coverUrl,omitempty"`
	CoverComicID string `json:"coverComicId,omitempty"`
	Depth        int    `json:"depth,omitempty"`
}

type workDirectoryListing struct {
	LibraryID   string                    `json:"libraryId"`
	Parent      string                    `json:"parent"`
	Breadcrumbs []workDirectoryBreadcrumb `json:"breadcrumbs"`
	Directories []workDirectoryNode       `json:"directories"`
	Total       int                       `json:"total"`
	Page        int                       `json:"page"`
	PageSize    int                       `json:"pageSize"`
	TotalPages  int                       `json:"totalPages"`
}

// normalizeWorkDirectory converts an API/Work relative path into the canonical
// slash-separated form used by Work.RootPath.
func normalizeWorkDirectory(value string) string {
	return strings.Trim(strings.ReplaceAll(strings.TrimSpace(value), "\\", "/"), "/")
}

func validWorkDirectory(value string) bool {
	if value == "" {
		return true
	}
	if strings.ContainsRune(value, '\\') {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func workDirectoryPath(work service.Work) string {
	return service.WorkDirectoryPath(work)
}

// buildWorkDirectoryNodes derives immediate child directories below parent
// from the Work root paths. Works whose root path equals parent are shown as
// cards by the works endpoint and are not returned as directories.
func buildWorkDirectoryNodes(works []service.Work, parent string) []workDirectoryNode {
	nodes := make(map[string]*workDirectoryNode)
	for _, work := range works {
		root := workDirectoryPath(work)
		if root == "" {
			continue
		}
		var childPath string
		if parent == "" {
			childPath = strings.SplitN(root, "/", 2)[0]
		} else {
			if root == parent {
				continue
			}
			prefix := parent + "/"
			if !strings.HasPrefix(root, prefix) {
				continue
			}
			rest := strings.TrimPrefix(root, prefix)
			if rest == "" {
				continue
			}
			childPath = prefix + strings.SplitN(rest, "/", 2)[0]
		}
		node, ok := nodes[childPath]
		if !ok {
			node = &workDirectoryNode{
				Name: strings.TrimPrefix(childPath, parent+"/"),
				Path: childPath,
			}
			if parent == "" {
				node.Name = childPath
			}
			nodes[childPath] = node
		}
		node.WorkCount++
		if parent == "" {
			if strings.Contains(root, "/") {
				node.HasChildren = true
			}
		} else if strings.HasPrefix(root, childPath+"/") {
			node.HasChildren = true
		}
		if node.CoverURL == "" && strings.TrimSpace(work.CoverURL) != "" {
			node.CoverURL = work.CoverURL
		}
		if node.CoverComicID == "" && strings.TrimSpace(work.CoverComicID) != "" {
			node.CoverComicID = work.CoverComicID
		}
	}
	result := make([]workDirectoryNode, 0, len(nodes))
	for _, node := range nodes {
		result = append(result, *node)
	}
	sort.SliceStable(result, func(i, j int) bool {
		return naturalWorkLess(result[i].Name, result[j].Name)
	})
	return result
}

// ListWorkDirectories returns the immediate classification subdirectories of
// one library for the optional directory browsing mode.
// GET /api/libraries/:id/directories?parent=&page=&pageSize=
func (h *LibraryHandler) ListWorkDirectories(c *gin.Context) {
	uid := getUserID(c)
	if uid == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Login required"})
		return
	}
	libraryID := strings.TrimSpace(c.Param("id"))
	if libraryID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Library ID is required"})
		return
	}
	allowed, err := store.UserCanViewLibrary(uid, libraryID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check library permission"})
		return
	}
	if !allowed {
		c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden: no access to this library"})
		return
	}

	rawParent := strings.TrimSpace(c.Query("parent"))
	if !validWorkDirectory(rawParent) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid directory path"})
		return
	}
	parent := normalizeWorkDirectory(rawParent)

	page := 1
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "page must be a positive integer"})
			return
		}
		page = parsed
	}
	pageSize := defaultWorkDirectoryPageSize
	if raw := strings.TrimSpace(c.Query("pageSize")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "pageSize must be a positive integer"})
			return
		}
		pageSize = parsed
	}
	if pageSize > maxWorkDirectoryPageSize {
		pageSize = maxWorkDirectoryPageSize
	}

	var libraryWorks []service.Work
	switch c.DefaultQuery("view", "works") {
	case "files", "editions":
		libraryWorks, err = fileDirectoryEntries(uid, libraryID, c.Query("view") == "editions")
	case "works":
		indexed, indexErr := store.GetWorkDirectoryPage(libraryID, parent, page, pageSize)
		if indexErr != nil {
			writeWorkReadError(c, indexErr)
			return
		}
		if indexed != nil {
			nodes := make([]workDirectoryNode, 0, len(indexed.Directories))
			for _, child := range indexed.Directories {
				nodes = append(nodes, workDirectoryNode{
					Name: child.Name, Path: strings.TrimPrefix(indexed.Parent+"/"+child.Name, "/"),
					WorkCount: child.WorkCount, HasChildren: child.HasChildren,
					CoverComicID: child.CoverComicID, CoverURL: child.CoverURL,
				})
			}
			writeWorkDirectories(c, libraryID, indexed.Parent, nodes, indexed.Total, indexed.Page, pageSize)
			return
		}
		var catalog *workCatalog
		catalog, err = readScopedWorkCatalog(uid, []string{libraryID}, true, nil)
		if err == nil {
			libraryWorks = catalog.Works
		}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid directory view"})
		return
	}
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	if parent != "" {
		valid := ""
		for _, work := range libraryWorks {
			dir := workDirectoryPath(work)
			candidate := parent
			for len(candidate) > len(valid) {
				if dir == candidate || strings.HasPrefix(dir, candidate+"/") {
					valid = candidate
					break
				}
				candidate = parentDirectory(candidate)
			}
			if valid == parent {
				break
			}
		}
		if parent != valid {
			parent, page = valid, 1
		}
	}
	directories := buildWorkDirectoryNodes(libraryWorks, parent)
	total := len(directories)
	page = min(page, 1+max(0, total-1)/pageSize)
	start := (page - 1) * pageSize
	writeWorkDirectories(c, libraryID, parent, directories[start:min(start+pageSize, total)], total, page, pageSize)
}

func writeWorkDirectories(c *gin.Context, libraryID, parent string, directories []workDirectoryNode, total, page, pageSize int) {
	totalPages := 1 + max(0, total-1)/pageSize
	breadcrumbs := make([]workDirectoryBreadcrumb, 0, 4)
	if parent != "" {
		segments := strings.Split(parent, "/")
		for index, segment := range segments {
			breadcrumbs = append(breadcrumbs, workDirectoryBreadcrumb{
				Name: segment,
				Path: strings.Join(segments[:index+1], "/"),
			})
		}
	}

	c.Header("Cache-Control", "private, no-cache")
	if strings.HasSuffix(c.FullPath(), "/upstream/api/libraries/:id/directories") {
		writeUpstreamDirectories(c, libraryID, parent, breadcrumbs, directories, total, page, pageSize, totalPages)
		return
	}
	c.JSON(http.StatusOK, workDirectoryListing{
		LibraryID:   libraryID,
		Parent:      parent,
		Breadcrumbs: breadcrumbs,
		Directories: directories,
		Total:       total,
		Page:        page,
		PageSize:    pageSize,
		TotalPages:  totalPages,
	})
}
