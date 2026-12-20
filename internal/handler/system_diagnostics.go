package handler

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// ============================================================
// NAS 诊断中心
// ============================================================

// DiagnosticItem 单项诊断结果
type DiagnosticItem struct {
	ID      string `json:"id"`      // 唯一标识
	Name    string `json:"name"`    // 中文名称
	Status  string `json:"status"`  // "ok" | "warning" | "error"
	Message string `json:"message"` // 状态描述
	Detail  string `json:"detail,omitempty"`
	Hint    string `json:"hint,omitempty"` // 修复建议
}

// DiagnosticReport 完整诊断报告
type DiagnosticReport struct {
	GeneratedAt string           `json:"generatedAt"`
	OS          string           `json:"os"`
	Arch        string           `json:"arch"`
	Items       []DiagnosticItem `json:"items"`
	Summary     struct {
		Total    int `json:"total"`
		OK       int `json:"ok"`
		Warnings int `json:"warnings"`
		Errors   int `json:"errors"`
	} `json:"summary"`
}

// GET /api/system/diagnostics
func GetDiagnostics(c *gin.Context) {
	report := DiagnosticReport{
		GeneratedAt: time.Now().Format(time.RFC3339),
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
	}

	var items []DiagnosticItem

	// 1. 扫描目录检查
	items = append(items, checkScanDirs()...)

	// 2. 数据目录检查
	items = append(items, checkDataDir()...)

	// 3. PDF 渲染工具检查
	items = append(items, checkPdfRenderer()...)

	// 4. 缩略图工具检查
	items = append(items, checkThumbnailTools()...)

	// 5. 数据库检查
	items = append(items, checkDatabase()...)

	// 6. Docker / NAS 环境检测
	items = append(items, checkEnvironment()...)

	// 7. 磁盘空间检查
	items = append(items, checkDiskSpace()...)

	// 汇总
	report.Items = items
	for _, item := range items {
		report.Summary.Total++
		switch item.Status {
		case "ok":
			report.Summary.OK++
		case "warning":
			report.Summary.Warnings++
		case "error":
			report.Summary.Errors++
		}
	}

	c.JSON(http.StatusOK, report)
}

// Cloud diagnostics use only the saved association, never a remote folder probe.
func driveLibraryCheck(name string, index int, src store.Drive115Source, account string, lookupErr error) DiagnosticItem {
	item := DiagnosticItem{ID: fmt.Sprintf("cloud-library-%d", index), Name: "115 网盘 · " + name, Status: "warning"}
	switch {
	case lookupErr != nil:
		item.Status, item.Message = "error", "无法读取本机保存的书库配置"
	case src.LibraryID == "" || src.Account == "" || src.Folder == "" || src.Folder == "0":
		item.Status, item.Message = "error", "书库与网盘目录的关联不完整"
		item.Hint = "请在书库管理中检查绑定的文件夹"
	case !src.Enabled:
		item.Status, item.Message = "ok", "书库已停用"
	case account == "":
		item.Message, item.Hint = "未检测到本机绑定", "请在书库管理中确认 115 绑定状态"
	case account != src.Account:
		item.Message, item.Hint = "绑定账号与建库账号不同", "请核对 115 账号，暂勿同步"
	case src.NeedsSync:
		item.Message, item.Hint = "已绑定，等待首次同步", "请在书库管理中手动同步"
	default:
		item.Status, item.Message = "ok", "本机绑定匹配，已有同步记录（未联网）"
	}
	return item
}

func checkScanDirs() []DiagnosticItem {
	libs, err := store.GetAllLibraries()
	if err != nil {
		return []DiagnosticItem{{ID: "scan-dirs-error", Name: "书库配置", Status: "error", Message: "读取书库列表失败"}}
	}
	var items []DiagnosticItem
	type localRoot struct{ name, path string }
	var dirs []localRoot
	var sources map[string]store.Drive115Source
	var lookupErr error
	var account string
	for i, lib := range libs {
		if !store.IsLocalLibrary(lib) {
			if sources == nil {
				sources = make(map[string]store.Drive115Source)
				rows, e := store.Drive115Libraries()
				lookupErr = e
				for _, row := range rows {
					sources[row.LibraryID] = row
				}
				if a, ok := service.Drive115().Client.Account(); ok {
					account = a.ID
				}
			}
			items = append(items, driveLibraryCheck(lib.Name, i, sources[lib.ID], account, lookupErr))
			continue
		}
		for _, dir := range lib.RootPaths {
			if dir != "" && !store.IsDrive115Root(dir) {
				dirs = append(dirs, localRoot{lib.Name, dir})
			}
		}
	}
	if len(dirs) == 0 {
		if len(items) == 0 {
			items = append(items, DiagnosticItem{ID: "scan-dirs-empty", Name: "书库配置", Status: "error", Message: "未配置任何书库", Hint: "请在书库管理中添加书库"})
		}
		return items
	}
	items = append(items, DiagnosticItem{ID: "scan-dirs-count", Name: "本地扫描目录", Status: "ok", Message: fmt.Sprintf("已配置 %d 个本地目录", len(dirs))})
	for i, root := range dirs {
		dir := root.path
		id := fmt.Sprintf("scan-dir:%d", i)
		name := "本地 · " + root.name
		if base := filepath.Base(dir); base != root.name {
			name += " / " + base
		}

		info, err := os.Stat(dir)
		if err != nil {
			if os.IsNotExist(err) {
				items = append(items, DiagnosticItem{
					ID:      id,
					Name:    name,
					Status:  "error",
					Message: "目录不存在",
					Detail:  dir,
					Hint:    "请确认 Docker 挂载路径是否正确，或在书库管理中修正目录路径",
				})
			} else {
				items = append(items, DiagnosticItem{
					ID:      id,
					Name:    name,
					Status:  "error",
					Message: "无法访问目录",
					Detail:  fmt.Sprintf("%s: %v", dir, err),
					Hint:    "请检查目录权限（PUID/PGID），确认容器有读取权限",
				})
			}
			continue
		}

		if !info.IsDir() {
			items = append(items, DiagnosticItem{
				ID:      id,
				Name:    name,
				Status:  "error",
				Message: "路径不是目录",
				Detail:  dir,
			})
			continue
		}

		// 尝试读取目录
		entries, err := os.ReadDir(dir)
		if err != nil {
			items = append(items, DiagnosticItem{
				ID:      id,
				Name:    name,
				Status:  "error",
				Message: "目录不可读",
				Detail:  fmt.Sprintf("%s: %v", dir, err),
				Hint:    "请检查目录权限，确认容器用户有读取权限",
			})
			continue
		}

		items = append(items, DiagnosticItem{
			ID:      id,
			Name:    name,
			Status:  "ok",
			Message: fmt.Sprintf("可读，包含 %d 个子项", len(entries)),
			Detail:  dir,
		})
	}

	return items
}

// checkDataDir 检查数据目录
func checkDataDir() []DiagnosticItem {
	var items []DiagnosticItem

	dataDir := config.DataDir()
	if dataDir == "" {
		items = append(items, DiagnosticItem{
			ID:      "data-dir",
			Name:    "数据目录",
			Status:  "error",
			Message: "数据目录未配置",
		})
		return items
	}

	info, err := os.Stat(dataDir)
	if err != nil {
		items = append(items, DiagnosticItem{
			ID:      "data-dir",
			Name:    "数据目录",
			Status:  "error",
			Message: "数据目录不可访问",
			Detail:  err.Error(),
		})
		return items
	}

	if !info.IsDir() {
		items = append(items, DiagnosticItem{
			ID:      "data-dir",
			Name:    "数据目录",
			Status:  "error",
			Message: "数据目录路径不是目录",
		})
		return items
	}

	// 检查是否可写
	testFile := filepath.Join(dataDir, ".nowen-write-test")
	if err := os.WriteFile(testFile, []byte("test"), 0644); err != nil {
		items = append(items, DiagnosticItem{
			ID:      "data-dir",
			Name:    "数据目录",
			Status:  "error",
			Message: "数据目录不可写",
			Detail:  fmt.Sprintf("%s: %v", dataDir, err),
			Hint:    "请检查目录写入权限（PUID/PGID），确认容器用户有写入权限",
		})
	} else {
		os.Remove(testFile)
		items = append(items, DiagnosticItem{
			ID:      "data-dir",
			Name:    "数据目录",
			Status:  "ok",
			Message: "可读可写",
			Detail:  dataDir,
		})
	}

	// 检查缓存目录
	cacheDir := config.GetPagesCacheDir()
	if cacheDir != "" {
		if _, err := os.Stat(cacheDir); err != nil {
			items = append(items, DiagnosticItem{
				ID:      "cache-dir",
				Name:    "缓存目录",
				Status:  "warning",
				Message: "缓存目录不存在或不可访问",
				Detail:  cacheDir,
				Hint:    "缓存目录会在首次使用时自动创建",
			})
		} else {
			items = append(items, DiagnosticItem{
				ID:      "cache-dir",
				Name:    "缓存目录",
				Status:  "ok",
				Message: "缓存目录正常",
				Detail:  cacheDir,
			})
		}
	}

	return items
}

// checkPdfRenderer 检查 PDF 渲染工具
func checkPdfRenderer() []DiagnosticItem {
	var items []DiagnosticItem

	tools, _ := detectPdfRenderers(exec.LookPath)
	var found []string
	for _, name := range archive.PDFRendererPriority() {
		if tools[name] != "" {
			found = append(found, name)
		}
	}

	if len(found) > 0 {
		items = append(items, DiagnosticItem{
			ID:      "pdf-renderer",
			Name:    "PDF 渲染工具",
			Status:  "ok",
			Message: fmt.Sprintf("已安装: %v", found),
		})
	} else {
		hint := ""
		switch runtime.GOOS {
		case "windows":
			hint = "请下载 mutool（MuPDF）并放入 PATH，或在站点设置中配置 PdfRendererPath"
		case "darwin":
			hint = "建议执行: brew install poppler（优先）或 brew install mupdf-tools"
		default:
			hint = "Docker 镜像已内置。如非 Docker 部署，优先安装 poppler-utils，也可安装 mupdf-tools 或 ImageMagick"
		}
		items = append(items, DiagnosticItem{
			ID:      "pdf-renderer",
			Name:    "PDF 渲染工具",
			Status:  "warning",
			Message: "未检测到 PDF 渲染工具",
			Hint:    hint,
		})
	}

	return items
}

// checkThumbnailTools 检查缩略图生成工具
func checkThumbnailTools() []DiagnosticItem {
	return checkThumbnailToolsWithLookup(exec.LookPath)
}

func checkThumbnailToolsWithLookup(lookPath executableLookup) []DiagnosticItem {
	var found []string
	for _, name := range archive.ThumbnailEncoderPriority() {
		if _, err := lookPath(name); err == nil {
			found = append(found, name)
		}
	}

	if len(found) > 0 {
		return []DiagnosticItem{{
			ID:      "thumbnail-tools",
			Name:    "缩略图工具",
			Status:  "ok",
			Message: fmt.Sprintf("外部编码器可用: %v；Go 原生兜底可用", found),
		}}
	}

	return []DiagnosticItem{{
		ID:      "thumbnail-tools",
		Name:    "缩略图工具",
		Status:  "ok",
		Message: "未检测到 cwebp 或 ffmpeg，将使用 Go 原生 JPEG 兜底",
		Hint:    "可选安装 libwebp-tools（cwebp），以获得更好的质量和内存表现",
	}}
}

// checkDatabase 检查数据库状态
func checkDatabase() []DiagnosticItem {
	var items []DiagnosticItem

	// 检查数据库连接
	stats := store.GetDBStats()
	if stats == nil {
		items = append(items, DiagnosticItem{
			ID:      "database",
			Name:    "数据库连接",
			Status:  "error",
			Message: "无法获取数据库状态",
		})
		return items
	}

	items = append(items, DiagnosticItem{
		ID:      "database",
		Name:    "数据库",
		Status:  "ok",
		Message: "数据库连接正常",
		Detail:  stats.Path,
	})

	// 检查漫画数量
	comicCount, err := store.CountComics()
	if err == nil {
		items = append(items, DiagnosticItem{
			ID:      "comic-count",
			Name:    "漫画/小说数量",
			Status:  "ok",
			Message: fmt.Sprintf("共 %d 部", comicCount),
		})
	}

	return items
}

// checkEnvironment 检查运行环境
func checkEnvironment() []DiagnosticItem {
	var items []DiagnosticItem

	// Docker 检测
	isDocker := false
	if _, err := os.Stat("/.dockerenv"); err == nil {
		isDocker = true
	}
	if data, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		if strings.Contains(string(data), "docker") || strings.Contains(string(data), "kubepods") {
			isDocker = true
		}
	}

	if isDocker {
		items = append(items, DiagnosticItem{
			ID:      "docker",
			Name:    "Docker 环境",
			Status:  "ok",
			Message: "检测到 Docker 环境",
		})

		// 检查 PUID/PGID
		puid := os.Getenv("PUID")
		pgid := os.Getenv("PGID")
		if puid != "" || pgid != "" {
			items = append(items, DiagnosticItem{
				ID:      "docker-puid-pgid",
				Name:    "PUID/PGID",
				Status:  "ok",
				Message: fmt.Sprintf("PUID=%s, PGID=%s", puid, pgid),
			})
		} else {
			items = append(items, DiagnosticItem{
				ID:      "docker-puid-pgid",
				Name:    "PUID/PGID",
				Status:  "warning",
				Message: "未设置 PUID/PGID 环境变量",
				Hint:    "建议在 Docker 配置中设置 PUID 和 PGID，确保文件权限正确。示例: -e PUID=1000 -e PGID=1000",
			})
		}
	} else {
		items = append(items, DiagnosticItem{
			ID:      "environment",
			Name:    "运行环境",
			Status:  "ok",
			Message: "非 Docker 环境",
		})
	}

	// Go 版本
	items = append(items, DiagnosticItem{
		ID:      "go-version",
		Name:    "Go 版本",
		Status:  "ok",
		Message: runtime.Version(),
	})

	return items
}

// checkDiskSpace 检查磁盘空间
func checkDiskSpace() []DiagnosticItem {
	return checkDiskSpacePlatform()
}

// formatBytes 格式化字节数为人类可读格式
func formatBytes(bytes int64) string {
	const (
		KB = 1024
		MB = KB * 1024
		GB = MB * 1024
		TB = GB * 1024
	)
	switch {
	case bytes >= TB:
		return fmt.Sprintf("%.1f TB", float64(bytes)/float64(TB))
	case bytes >= GB:
		return fmt.Sprintf("%.1f GB", float64(bytes)/float64(GB))
	case bytes >= MB:
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(MB))
	case bytes >= KB:
		return fmt.Sprintf("%.1f KB", float64(bytes)/float64(KB))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}
