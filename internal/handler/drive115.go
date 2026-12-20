package handler

import (
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/middleware"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type driveFolderChoice struct {
	name    string
	expires time.Time
}

type driveFolderKey struct{ admin, account, folder string }

func registerDrive115Routes(api *gin.RouterGroup) {
	api.POST("/drive115/visible", middleware.AuthRequired(), drive115Visible)
	group := api.Group("/admin/drive115", middleware.AdminRequired(), middleware.LibraryTypeGuard())
	group.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		if getUserID(c) == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "请先登录管理员账号"})
			return
		}
		c.Next()
	})
	var mu sync.Mutex
	choices := make(map[driveFolderKey]driveFolderChoice)
	group.GET("/status", func(c *gin.Context) {
		s := service.Drive115()
		account, connected := s.Client.Account()
		libs, err := store.Drive115Libraries()
		if err != nil {
			writeWorkReadError(c, err)
			return
		}
		tasks := make(map[string]service.Drive115Progress)
		mismatch := []string{}
		for _, lib := range libs {
			if connected && account.ID != lib.Account {
				mismatch = append(mismatch, lib.LibraryID)
			}
			if p := s.Progress(lib.LibraryID); p.Running || p.Complete || p.Limited || p.Error != "" {
				tasks[lib.LibraryID] = p
			}
		}
		c.JSON(http.StatusOK, gin.H{"connected": connected, "userName": account.Name, "libraries": libs, "tasks": tasks, "mismatch": mismatch})
	})
	group.POST("/authorize", func(c *gin.Context) {
		id, qr, err := service.Drive115().Client.Start(c.Request.Context(), getUserID(c))
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"id": id, "qrcode": qr, "expiresIn": 240})
	})
	group.POST("/authorize/check", func(c *gin.Context) {
		var req struct {
			ID string `json:"id"`
		}
		if c.ShouldBindJSON(&req) != nil || req.ID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少授权编号"})
			return
		}
		state, err := service.Drive115().Client.Poll(c.Request.Context(), getUserID(c), req.ID)
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"state": state})
	})
	group.DELETE("/authorization", func(c *gin.Context) {
		if err := service.Drive115().Disconnect(); err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		mu.Lock()
		clear(choices)
		mu.Unlock()
		c.Status(http.StatusNoContent)
	})
	group.GET("/folders", func(c *gin.Context) {
		client := service.Drive115().Client
		account, ok := client.Account()
		if !ok {
			c.JSON(http.StatusConflict, gin.H{"error": "请先扫码授权"})
			return
		}
		id := c.DefaultQuery("cid", "0")
		offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
		if err != nil || offset < 0 || offset > 10000000 || len(id) > 32 || id == "" || strings.Trim(id, "0123456789") != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "目录或分页值无效"})
			return
		}
		entries, total, err := client.List(c.Request.Context(), account.ID, id, offset, 500)
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
		if len(entries) == 0 && offset < total {
			c.JSON(http.StatusBadGateway, gin.H{"error": "115 目录不完整，请重新选择"})
			return
		}
		folders := []gin.H{}
		mu.Lock()
		for key, v := range choices {
			if time.Now().After(v.expires) || len(choices) > 4096 {
				delete(choices, key)
			}
		}
		for _, e := range entries {
			if e.Folder && e.ID != "0" && e.Parent == id && service.ValidDriveName(e.Name) {
				folders = append(folders, gin.H{"id": e.ID, "name": e.Name})
				choices[driveFolderKey{getUserID(c), account.ID, e.ID}] = driveFolderChoice{e.Name, time.Now().Add(30 * time.Minute)}
			}
		}
		mu.Unlock()
		out := gin.H{"folders": folders}
		if next := offset + len(entries); next < total {
			out["nextOffset"] = next
		}
		c.JSON(http.StatusOK, out)
	})
	group.POST("/libraries", func(c *gin.Context) {
		var req struct{ Name, FolderID, FolderName string }
		if c.ShouldBindJSON(&req) != nil || strings.TrimSpace(req.Name) == "" || utf8.RuneCountInString(req.Name) > 128 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请填写有效书库名称"})
			return
		}
		account, ok := service.Drive115().Client.Account()
		mu.Lock()
		choice := choices[driveFolderKey{getUserID(c), account.ID, req.FolderID}]
		mu.Unlock()
		if !ok || time.Now().After(choice.expires) || choice.name != req.FolderName {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请重新选择当前 115 账号下的子文件夹"})
			return
		}
		id, err := store.CreateDrive115Library(account.ID, req.FolderID, choice.name, strings.TrimSpace(req.Name))
		if err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "未能创建书库，请检查该文件夹是否已添加"})
			return
		}
		c.JSON(http.StatusCreated, gin.H{"id": id})
	})
	group.Match([]string{"GET", "POST", "DELETE"}, "/libraries/:id/sync", drive115Sync)
	group.POST("/libraries/:id/prepare", drive115Sync)
}

// Only reorder a running task. A visit must never start a scan or a cloud read.
func drive115Visible(c *gin.Context) {
	var req struct {
		IDs []string `json:"ids"`
	}
	c.Header("Cache-Control", "private, no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if c.ShouldBindJSON(&req) != nil || len(req.IDs) == 0 || len(req.IDs) > 64 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的可见书目"})
		return
	}
	for _, id := range req.IDs {
		if !store.IsDrive115Comic(id) || len(id) > 80 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的网盘漫画"})
			return
		}
	}
	libs, err := store.GetUserAccessibleLibraryIDs(getUserID(c))
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	allowed := make(map[string]bool, len(libs))
	for _, id := range libs {
		allowed[id] = store.IsDrive115Library(id)
	}
	owners, err := store.GetComicsLibraryIDsByIDs(req.IDs)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	visible := make(map[string][]string)
	for _, id := range req.IDs {
		if lib := owners[id]; allowed[lib] {
			visible[lib] = append(visible[lib], id)
		}
	}
	active := false
	chapterCovers := 0
	covers := make(map[string]string)
	for lib, ids := range visible {
		if service.Drive115().Prioritize(lib, ids) {
			active = true
			chapterCovers += service.Drive115().Progress(lib).ChapterCovers
		}
		for _, id := range ids {
			if url := store.BuildComicCoverURL(id); strings.Contains(url, "?v=") {
				covers[id] = url
			}
		}
	}
	var authorized []string
	for _, ids := range visible {
		authorized = append(authorized, ids...)
	}
	indexed, err := store.IndexedDrive115IDs(authorized)
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"active": active, "covers": covers, "indexed": indexed, "chapterCovers": chapterCovers})
}

func cacheDriveCover(c *gin.Context) {
	id := c.Param("id")
	if !store.IsDrive115Comic(id) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择 115 漫画"})
		return
	}
	if checkComicAccess(c, id) != nil || checkComicManageAccess(c, id) != nil {
		return
	}
	if err := service.Drive115().CacheCover(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"coverUrl": store.BuildComicCoverURL(id)})
}

func serveDriveOriginal(c *gin.Context, id string, pdfOnly bool) {
	if checkComicAccess(c, id) != nil || !pdfOnly && checkComicDownloadAccess(c, id) != nil {
		return
	}
	f, err := store.GetDrive115File(id)
	if err != nil || !f.Available || len(f.Images) > 0 || pdfOnly && !strings.EqualFold(path.Ext(f.Name), ".pdf") {
		c.JSON(http.StatusNotFound, gin.H{"error": "该网盘文件不可用"})
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Accept-Ranges", "bytes")
	if pdfOnly {
		c.Header("Content-Type", "application/pdf")
	} else {
		c.Header("Content-Type", "application/octet-stream")
	}
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Length", strconv.FormatInt(f.Size, 10))
		c.Status(http.StatusOK)
		return
	}
	err = service.Drive115().ReadOriginal(c.Request.Context(), id, pdfOnly, func(file *os.File, name string) {
		info, statErr := file.Stat()
		if statErr != nil || !info.Mode().IsRegular() {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		if pdfOnly {
			servePDFRangeContent(c.Writer, c.Request, file, info)
			return
		}
		c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		http.ServeContent(c.Writer, c.Request, name, info.ModTime(), file)
	})
	if err != nil {
		c.Writer.Header().Del("Content-Type")
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
	}
}

func drive115Sync(c *gin.Context) {
	id := c.Param("id")
	sources, err := store.Drive115Libraries()
	if err != nil {
		writeWorkReadError(c, err)
		return
	}
	s := service.Drive115()
	for _, src := range sources {
		if src.LibraryID != id {
			continue
		}
		switch c.Request.Method {
		case http.MethodPost:
			start := s.Start
			if strings.HasSuffix(c.FullPath(), "/prepare") {
				start = s.Prepare
			}
			state, err := start(src)
			if err != nil {
				c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusAccepted, state)
		case http.MethodDelete:
			c.JSON(http.StatusOK, s.Stop(id))
		default:
			c.JSON(http.StatusOK, s.Progress(id))
		}
		return
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "未找到 115 书库"})
}
