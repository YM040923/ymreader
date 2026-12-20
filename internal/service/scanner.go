package service

import (
	"crypto/md5"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// GetArchivePageCount is imported from comic_parser.go in the same package.

// ============================================================
// Scanner state
// ============================================================

var (
	syncInProgress bool
	syncMu         sync.Mutex
	lastSyncTime   time.Time

	lastDirMtimes      = make(map[string]time.Time)
	lastDirMtimesMu    sync.RWMutex
	nextDirectoryAudit time.Time

	bgSyncStarted bool
	bgSyncMu      sync.Mutex

	// Configurable batch sizes
	statBatchSize = 100
	dbBatchSize   = 500

	// fsnotify watcher
	fsWatcher   *fsnotify.Watcher
	fsWatcherMu sync.Mutex

	// 防抖：文件变更后延迟触发同步
	fsDebounceTicker *time.Timer
	fsDebounceMu     sync.Mutex
)

// 从配置文件读取可配置参数
func getScannerCooldown() time.Duration {
	cfg := config.GetSiteConfig()
	if cfg.ScannerConfig != nil && cfg.ScannerConfig.SyncCooldownSec > 0 {
		return time.Duration(cfg.ScannerConfig.SyncCooldownSec) * time.Second
	}
	return 30 * time.Second
}

func getFSDebounceDelay() time.Duration {
	cfg := config.GetSiteConfig()
	if cfg.ScannerConfig != nil && cfg.ScannerConfig.FSDebounceMs > 0 {
		return time.Duration(cfg.ScannerConfig.FSDebounceMs) * time.Millisecond
	}
	return 2 * time.Second
}

func getFullSyncBatchSize() int {
	cfg := config.GetSiteConfig()
	if cfg.ScannerConfig != nil && cfg.ScannerConfig.FullSyncBatchSize > 0 {
		return cfg.ScannerConfig.FullSyncBatchSize
	}
	return 50
}

func getQuickSyncInterval() time.Duration {
	cfg := config.GetSiteConfig()
	if cfg.ScannerConfig != nil && cfg.ScannerConfig.QuickSyncIntervalSec > 0 {
		return time.Duration(cfg.ScannerConfig.QuickSyncIntervalSec) * time.Second
	}
	return 60 * time.Second
}

func getFullSyncInterval() time.Duration {
	cfg := config.GetSiteConfig()
	if cfg.ScannerConfig != nil && cfg.ScannerConfig.FullSyncIntervalSec > 0 {
		return time.Duration(cfg.ScannerConfig.FullSyncIntervalSec) * time.Second
	}
	return 120 * time.Second
}

func getAllLibraryRootPaths() []string {
	libs, err := store.GetScannableLibraries()
	if err != nil {
		return nil
	}
	var dirs []string
	for _, lib := range libs {
		dirs = append(dirs, lib.RootPaths...)
	}
	return dirs
}

// ============================================================
// Directory change detection
// ============================================================

// A new or deleted subtree also changes an already known parent.
func directoriesChanged() bool {
	lastDirMtimesMu.RLock()
	previous, deadline := lastDirMtimes, nextDirectoryAudit
	lastDirMtimesMu.RUnlock()
	if len(previous) == 0 || !time.Now().Before(deadline) {
		return true
	}
	for _, root := range getAllLibraryRootPaths() {
		if _, known := previous[filepath.Clean(root)]; !known {
			return true
		}
	}
	for dir, modified := range previous {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() || !info.ModTime().Equal(modified) {
			return true
		}
	}
	return false
}

// ResetScannerDirectorySnapshot makes the next periodic scan inspect the new
// exclusion configuration even when no directory modification time changed.
func ResetScannerDirectorySnapshot() {
	lastDirMtimesMu.Lock()
	lastDirMtimes = make(map[string]time.Time)
	lastDirMtimesMu.Unlock()
	syncMu.Lock()
	lastSyncTime = time.Time{}
	syncMu.Unlock()
}

// ============================================================
// 递归扫描目录
// ============================================================

type diskFile struct {
	ID        string
	Filename  string
	Title     string
	FileSize  int64
	Modified  int64
	Root      string
	Source    string // "comics" or "novels" — 来源目录类型
	LibraryID string // 书库ID
}

// fileBelongsToRootPaths 检查文件是否物理存在于某个根目录下。
// 用于防止重叠目录导致文件在书库间反复迁移。
func fileBelongsToRootPaths(filename string, rootPaths []string, rootPathSet map[string]bool) bool {
	// filename 是相对于某个根目录的相对路径，无法直接判断属于哪个根目录
	// 这里用简单的前缀匹配：如果文件名以根目录的 basename 开头，认为可能属于
	// 更准确的做法是检查文件是否真的存在于某个根目录下
	for _, rp := range rootPaths {
		fullPath := filepath.Join(rp, filename)
		if _, err := os.Stat(fullPath); err == nil {
			return true
		}
	}
	return false
}

func walkDirRecursive(libraryID string, root string, enableImageFolder bool, ownership *LibraryOwnership, matcher *ScanExclusionMatcher) ([]diskFile, bool) {
	return scanDirectoryTree(libraryID, root, enableImageFolder, ownership, matcher, nil)
}

func scanDirectoryTree(libraryID string, root string, enableImageFolder bool, ownership *LibraryOwnership, matcher *ScanExclusionMatcher, scan *directoryScan) ([]diskFile, bool) {
	return scanTreeFrom(libraryID, root, "", enableImageFolder, ownership, matcher, scan)
}

func scanTreeFrom(libraryID, root, startRel string, enableImageFolder bool, ownership *LibraryOwnership, matcher *ScanExclusionMatcher, scan *directoryScan) ([]diskFile, bool) {
	if store.IsDrive115Library(libraryID) || store.IsDrive115Root(root) || store.IsDrive115Root(startRel) {
		return nil, false
	}
	var files []diskFile
	complete := true
	canonicalRoot := canonicalPath(root)
	var walk func(string) (int64, bool)
	walk = func(rel string) (int64, bool) {
		dir := filepath.Join(root, rel)
		leaf := scan != nil && rel != ""
		if scan != nil {
			info, err := os.Stat(dir)
			if err != nil || !info.IsDir() {
				complete = false
				return 0, false
			}
			scan.mtimes[dir] = info.ModTime()
			if scan.reuseLeaf(dir, rel, info) {
				return 0, false
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			complete = false
			log.Printf("[scan] Cannot access %s: %v", dir, err)
			return 0, false
		}
		start := len(files)
		canFold := enableImageFolder
		var size int64
		images := 0
		for _, entry := range entries {
			name := entry.Name()
			child := filepath.Join(rel, name)
			path := filepath.Join(root, child)
			owned := ownership == nil || ownership.isCanonicalPathOwnedBy(libraryID, filepath.Join(canonicalRoot, child))
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				leaf = false
			}
			if entry.Type()&os.ModeSymlink != 0 {
				canFold = false
				owned = ownership == nil || ownership.IsOwnedBy(libraryID, path)
			}
			if !owned || matcher.Matches(filepath.ToSlash(child)) {
				canFold = false
				continue
			}
			if entry.IsDir() {
				childSize, pure := walk(child)
				size += childSize
				canFold = canFold && pure
				continue
			}
			book := config.IsSupportedFile(name)
			if !book && (!canFold || rel == "") {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				complete, canFold = false, false
				continue
			}
			size += info.Size()
			if book {
				canFold = false
				key := filepath.ToSlash(child)
				files = append(files, diskFile{Filename: key, Title: store.FilenameToSmartTitle(key), FileSize: info.Size(), Modified: info.ModTime().UnixNano()})
			} else if !strings.HasPrefix(name, ".") && config.IsImageFile(name) {
				images++
			}
		}

		if leaf && len(files) > start && complete {
			modified := scan.mtimes[dir]
			after, err := os.Stat(dir)
			if err != nil || !modified.Equal(after.ModTime()) {
				complete = false
			} else {
				scan.leaves[rel] = store.ScanLeaf{Modified: modified.UnixNano(), Checked: scan.now.Unix(), Sample: filepath.Base(files[start].Filename)}
			}
		}
		// 散图阅读器会递归取图，不能吞掉独立书籍或跨过被跳过的子目录。
		if rel != "" && canFold && images >= 2 {
			files = append(files[:start], diskFile{Filename: filepath.ToSlash(rel) + "/", Title: filepath.Base(dir), FileSize: size})
		}
		return size, canFold
	}
	walk(startRel)
	paths := make([]string, len(files))
	for i := range files {
		paths[i] = files[i].Filename
	}
	ids, err := store.ScannedPathIDs(libraryID, paths)
	if err != nil {
		log.Printf("[scan] cannot resolve file IDs for %s: %v", libraryID, err)
		return nil, false
	}
	for i := range files {
		files[i].ID = ids[i]
		files[i].Root = filepath.Clean(root)
	}
	return files, complete
}

// calcDirSize 计算目录中所有文件的总大小。
func calcDirSize(dirPath string) int64 {
	var total int64
	filepath.WalkDir(dirPath, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// ============================================================
// Quick Sync: scan directories, add new comics, remove stale
// ============================================================

func quickSync() (added, removed int) {
	added, removed, _ = quickSyncWithChanges()
	return added, removed
}

func quickSyncWithChanges() (added, removed int, changedComicIDs []string) {
	result := quickSyncDetailed()
	return result.Added, result.Removed, result.changedIDs
}

type quickSyncResult struct {
	SyncResult
	addedIDs      []string // Only new rows, never replacements or assignment repairs.
	changedIDs    []string
	skippedLeaves int
	err           error
}

func quickSyncDetailed() quickSyncResult {
	return scanLibraries(nil)
}

func scanLibraries(dirty map[string]bool) quickSyncResult {
	matcher, err := currentScanExclusion()
	if err != nil {
		log.Printf("[quick-sync] Invalid exclusion rule: %v", err)
		return quickSyncResult{err: err}
	}
	libraries, err := store.GetAllLibraries()
	if err != nil {
		log.Printf("[quick-sync] Failed to get libraries: %v", err)
		return quickSyncResult{err: err}
	}
	ownership := NewLibraryOwnership(libraries)
	mtimes := make(map[string]time.Time)
	scans := make(map[string]*libraryScan)
	var filesOnDisk []diskFile
	completeLibraries := make(map[string]bool)
	libraryByID := make(map[string]model.Library, len(libraries))

	for _, lib := range libraries {
		if !lib.Enabled || !lib.ScanEnabled || !store.IsLocalLibrary(lib) {
			continue
		}
		libraryByID[lib.ID] = lib
		rootPaths := lib.RootPaths
		if len(rootPaths) == 0 {
			rootPaths = []string{lib.RootPath}
		}

		useFolderComics := lib.Type != "novel"
		source := "comics"
		if lib.Type == "novel" {
			source = "novels"
		} else if lib.Type == "mixed" {
			source = "mixed"
		}

		complete := true
		scan := newLibraryScan(lib.ID, rootPaths, lib.Type+":"+matcher.Pattern(), dirty, mtimes)
		scans[lib.ID] = scan
		for _, mount := range scan.mounts {
			if ownership.RootHasExactConflict(mount.root) || !ownership.IsOwnedBy(lib.ID, mount.root) {
				complete = false
				log.Printf("[quick-sync] Skipping conflicting root %s for library %s", mount.root, lib.ID)
				continue
			}
			var ok bool
			mount.files, ok = scanDirectoryTree(lib.ID, mount.root, useFolderComics, ownership, matcher, mount)
			// An unmounted NAS share can still look like an empty, readable directory.
			if !ok || len(mount.files) == 0 && len(mount.skipped) == 0 {
				complete = false
			}
		}
		files, collected := scan.collect(lib.ID, useFolderComics, ownership, matcher)
		for i := range files {
			files[i].Source = source
			files[i].LibraryID = lib.ID
		}
		filesOnDisk = append(filesOnDisk, files...)
		if complete && collected {
			completeLibraries[lib.ID] = true
		}
	}

	if len(completeLibraries) == 0 && len(filesOnDisk) == 0 {
		if len(libraryByID) > 0 {
			return quickSyncResult{err: fmt.Errorf("no library could be scanned completely")}
		}
		return quickSyncResult{}
	}

	// ============================================================
	// 使用 SQLite 临时表做差异对比（替代内存中两个 map 对比）
	// 优势：万级记录时避免在 Go 中构建两个大 map（省约 20MB 内存）
	// ============================================================
	tx, err := store.DB().Begin()
	if err != nil {
		log.Printf("[quick-sync] Failed to begin transaction: %v", err)
		return quickSyncResult{err: err}
	}
	defer tx.Rollback()

	// 创建临时表（仅在本连接/事务中存在），包含 source/libraryId/relativePath 用于归属修复
	if _, err := tx.Exec(`CREATE TEMP TABLE IF NOT EXISTS "_DiskFiles" ("id" TEXT PRIMARY KEY, "filename" TEXT, "title" TEXT, "fileSize" INTEGER, "source" TEXT, "libraryId" TEXT, "relativePath" TEXT)`); err != nil {
		log.Printf("[quick-sync] Failed to create temp table: %v", err)
		return quickSyncResult{err: err}
	}
	if _, err := tx.Exec(`CREATE TEMP TABLE IF NOT EXISTS "_ScannedLibraries" ("id" TEXT PRIMARY KEY)`); err != nil {
		log.Printf("[quick-sync] Failed to create scanned-library table: %v", err)
		return quickSyncResult{err: err}
	}
	// 清空临时表（防止上次残留）
	tx.Exec(`DELETE FROM "_DiskFiles"`)
	tx.Exec(`DELETE FROM "_ScannedLibraries"`)
	for libraryID := range completeLibraries {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO "_ScannedLibraries" ("id") VALUES (?)`, libraryID); err != nil {
			log.Printf("[quick-sync] Failed to mark scanned library %s: %v", libraryID, err)
		}
	}

	// 批量插入磁盘文件到临时表
	insertStmt, err := tx.Prepare(`INSERT OR IGNORE INTO "_DiskFiles" ("id", "filename", "title", "fileSize", "source", "libraryId", "relativePath") VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		log.Printf("[quick-sync] Failed to prepare insert: %v", err)
		return quickSyncResult{err: err}
	}
	defer insertStmt.Close()

	for _, f := range filesOnDisk {
		relPath := f.Filename
		if _, err := insertStmt.Exec(f.ID, f.Filename, f.Title, f.FileSize, f.Source, f.LibraryID, relPath); err != nil {
			log.Printf("[quick-sync] Failed to insert temp file: %v", err)
			return quickSyncResult{err: err}
		}
	}

	// SQL JOIN: 找出磁盘有但数据库没有的文件（新增）
	rows, err := tx.Query(`SELECT d."id", d."filename", d."title", d."fileSize" FROM "_DiskFiles" d LEFT JOIN "Comic" c ON d."id" = c."id" WHERE c."id" IS NULL`)
	if err != nil {
		log.Printf("[quick-sync] Failed to query new comics: %v", err)
		return quickSyncResult{err: err}
	}
	var toAdd []struct {
		ID       string
		Filename string
		Title    string
		FileSize int64
	}
	for rows.Next() {
		var item struct {
			ID       string
			Filename string
			Title    string
			FileSize int64
		}
		if err := rows.Scan(&item.ID, &item.Filename, &item.Title, &item.FileSize); err != nil {
			rows.Close()
			return quickSyncResult{err: err}
		}
		toAdd = append(toAdd, item)
	}
	if err := rows.Err(); err != nil {
		return quickSyncResult{err: err}
	}

	changedExistingIDs := make([]string, 0)
	changedFileSizes := make(map[string]int64)
	changedRows, err := tx.Query(`
		SELECT d."id", d."fileSize", c."fileSize",
		       d."libraryId", COALESCE(c."libraryId", ''),
		       d."relativePath", COALESCE(NULLIF(c."relativePath", ''), c."filename"),
		       d."source", COALESCE(c."type", '')
		FROM "_DiskFiles" d
		JOIN "Comic" c ON c."id" = d."id"
	`)
	if err != nil {
		log.Printf("[quick-sync] Failed to query changed comics: %v", err)
		return quickSyncResult{err: err}
	}
	for changedRows.Next() {
		var id, diskLibraryID, storedLibraryID, diskRelativePath, storedRelativePath, source, comicType string
		var diskFileSize, storedFileSize int64
		if err := changedRows.Scan(
			&id, &diskFileSize, &storedFileSize,
			&diskLibraryID, &storedLibraryID,
			&diskRelativePath, &storedRelativePath,
			&source, &comicType,
		); err != nil {
			changedRows.Close()
			return quickSyncResult{err: err}
		}
		if isDrive115Source(id, storedLibraryID, storedRelativePath) {
			// Do not let an ID collision reach assignment repair or stamp updates.
			return quickSyncResult{err: ErrDrive115ReadOnly}
		}
		expectedType := comicType
		if source == "comics" {
			expectedType = "comic"
		} else if source == "novels" {
			expectedType = "novel"
		}
		if diskFileSize != storedFileSize || diskLibraryID != storedLibraryID ||
			diskRelativePath != storedRelativePath || expectedType != comicType {
			changedExistingIDs = append(changedExistingIDs, id)
		}
		if diskFileSize != storedFileSize {
			changedFileSizes[id] = diskFileSize
		}
	}
	changedRows.Close()
	if err := changedRows.Err(); err != nil {
		return quickSyncResult{err: err}
	}

	// SQL JOIN: 找出数据库有但磁盘没有的文件（过期待删除）
	rows2, err := tx.Query(`
		SELECT c."id", c."libraryId", COALESCE(NULLIF(c."relativePath", ''), c."filename")
		FROM "Comic" c
		JOIN "_ScannedLibraries" s ON s."id" = c."libraryId"
		LEFT JOIN "_DiskFiles" d ON c."id" = d."id"
		WHERE d."id" IS NULL
	`)
	if err != nil {
		log.Printf("[quick-sync] Failed to query stale comics: %v", err)
		return quickSyncResult{err: err}
	}
	var toRemove []string
	for rows2.Next() {
		var id, libraryID, relativePath string
		if err := rows2.Scan(&id, &libraryID, &relativePath); err != nil {
			rows2.Close()
			return quickSyncResult{err: err}
		} else {
			if isDrive115Source(id, libraryID, relativePath) || scans[libraryID].keepExisting(relativePath) || matcher.Matches(relativePath) {
				continue
			}
			// A historical parent-library record may still point at a real file
			// now delegated to a child library. Keep it until the administrator
			// runs ownership reconciliation so reading state can be merged safely.
			if lib, ok := libraryByID[libraryID]; ok && recordDelegatedToAnotherLibrary(lib, relativePath, ownership) {
				continue
			}
			toRemove = append(toRemove, id)
		}
	}
	rows2.Close()
	if err := rows2.Err(); err != nil {
		return quickSyncResult{err: err}
	}

	// 清理临时表并提交事务
	tx.Exec(`DROP TABLE IF EXISTS "_DiskFiles"`)
	tx.Exec(`DROP TABLE IF EXISTS "_ScannedLibraries"`)
	if err := tx.Commit(); err != nil {
		return quickSyncResult{err: err}
	}

	var result quickSyncResult

	// Batch insert new comics
	if len(toAdd) > 0 {
		// 构建文件 ID 到来源的映射
		fileLibraryMap := make(map[string]string, len(filesOnDisk))
		fileSourceMap := make(map[string]string, len(filesOnDisk))
		for _, f := range filesOnDisk {
			fileSourceMap[f.ID] = f.Source
			fileLibraryMap[f.ID] = f.LibraryID
		}

		for i := 0; i < len(toAdd); i += dbBatchSize {
			end := i + dbBatchSize
			if end > len(toAdd) {
				end = len(toAdd)
			}
			if err := store.BulkCreateComicsWithSource(toAdd[i:end], fileSourceMap, fileLibraryMap); err != nil {
				result.err = fmt.Errorf("insert failed, keeping previous records: %w", err)
				return result
			}
			result.Added = end
		}
	}

	// 修正已有记录的类型和归属：严格按来源目录决定类型和 libraryId
	// 漫画库目录的文件 → comic，电子书目录的文件 → novel
	{
		fileLibraryMap := make(map[string]string, len(filesOnDisk))
		fileSourceMap := make(map[string]string, len(filesOnDisk))
		fileRelPathMap := make(map[string]string, len(filesOnDisk))
		for _, f := range filesOnDisk {
			fileSourceMap[f.ID] = f.Source
			fileLibraryMap[f.ID] = f.LibraryID
			fileRelPathMap[f.ID] = f.Filename
		}
		result.Moved, result.TypeFixed, err = store.ReconcileScanAssignments(fileLibraryMap, fileSourceMap, fileRelPathMap)
		if err != nil {
			result.err = err
			return result
		}
	}

	replaced, updated, err := refreshScanFiles(filesOnDisk, changedFileSizes)
	if err != nil {
		result.err = err
		return result
	}
	result.Updated = updated
	changedExistingIDs = append(changedExistingIDs, replaced...)

	// Batch delete stale comics
	if len(toRemove) > 0 {
		for i := 0; i < len(toRemove); i += dbBatchSize {
			end := i + dbBatchSize
			if end > len(toRemove) {
				end = len(toRemove)
			}
			if err := store.BulkDeleteComicsByIDs(toRemove[i:end]); err != nil {
				result.err = err
				return result
			}
			result.Removed = end
		}
	}

	if len(toAdd) > 0 || len(toRemove) > 0 {
		log.Printf("[quick-sync] Added %d, removed %d", len(toAdd), len(toRemove))
	}

	for _, item := range toAdd {
		result.addedIDs = append(result.addedIDs, item.ID)
	}
	sort.Strings(result.addedIDs)
	result.changedIDs = append(changedExistingIDs, result.addedIDs...)
	sort.Strings(result.changedIDs)
	deadline := time.Now().Add(directoryAuditInterval)
	for id, scan := range scans {
		scan.finish(id, completeLibraries[id])
		if completeLibraries[id] {
			for _, mount := range scan.mounts {
				result.skippedLeaves += len(mount.skipped)
				for _, leaf := range mount.leaves {
					if expires := time.Unix(leaf.Checked, 0).Add(directoryAuditInterval); expires.Before(deadline) {
						deadline = expires
					}
				}
			}
		}
	}
	lastDirMtimesMu.Lock()
	lastDirMtimes, nextDirectoryAudit = mtimes, deadline
	lastDirMtimesMu.Unlock()
	return result
}

func recordDelegatedToAnotherLibrary(lib model.Library, relativePath string, ownership *LibraryOwnership) bool {
	cleanRelative := filepath.Clean(filepath.FromSlash(relativePath))
	if filepath.IsAbs(cleanRelative) || cleanRelative == "." || cleanRelative == ".." || strings.HasPrefix(cleanRelative, ".."+string(filepath.Separator)) {
		return false
	}
	for _, rootPath := range libraryRootPaths(lib) {
		path := filepath.Join(rootPath, cleanRelative)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		owner, ok := ownership.OwnerForPath(path)
		return !ok || owner.LibraryID != lib.ID
	}
	return false
}

// ============================================================
// Full Sync: process archives for actual page counts
// ============================================================

func fullSync() {
	comics, err := pendingLocalScanJobs(false, getFullSyncBatchSize())
	if err != nil || len(comics) == 0 {
		return
	}

	const numWorkers = 4
	type workItem struct {
		ID       string
		Filename string
		Path     string
		Source   string
	}

	jobs := make(chan workItem, len(comics))
	var wg sync.WaitGroup
	var processed int64
	var mu sync.Mutex

	// 启动 worker
	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				func() {
					defer func() {
						if r := recover(); r != nil {
							log.Printf("[full-sync] PANIC processing %s: %v", item.Filename, r)
							_ = store.UpdateComicPageCount(item.ID, -1)
						}
					}()
					archiveType := archive.DetectType(item.Path)
					var kind string
					if archive.IsEbookType(archiveType) {
						if comic, err := store.GetComicByID(item.ID); err == nil && comic != nil {
							kind = comic.ComicType
						}
					}
					pageCount, countErr := sourcePageCount(item.ID, item.Path, kind)

					if countErr != nil || pageCount <= 0 {
						log.Printf("[full-sync] Failed to parse %s: %v", item.Filename, countErr)
						_ = store.UpdateComicPageCount(item.ID, -1)
						return
					}
					if err := store.UpdateComicPageCount(item.ID, pageCount); err != nil {
						log.Printf("[full-sync] Failed to update %s: %v", item.Filename, err)
						_ = store.UpdateComicPageCount(item.ID, -1)
					} else {
						mu.Lock()
						processed++
						mu.Unlock()
					}

					// 对 epub/mobi/azw3 文件检测内容类型：如果以图片为主则标记为漫画
					// 注意：默认仅对"漫画目录"中的电子书做该检测，避免图文混排教材
					// 被错误识别为漫画。可通过 ScannerConfig.EbookTypeAutoDetect 调整。
					if archive.IsEbookType(archiveType) && detectEbookInSource(config.GetSiteConfig().ScannerConfig.EbookAutoDetectMode(), ebookPathSource(item.Source, item.Path)) {
						if archiveType == archive.TypeEpub {
							if archive.IsImageHeavyEpub(item.Path) {
								log.Printf("[full-sync] Detected image-heavy EPUB, marking as comic: %s", item.Filename)
								_ = store.UpdateComicType(item.ID, "comic")
								// Recalculate page count: ebook page count is chapters,
								// but comic mode needs image count
								if imgCount, err := GetArchivePageCount(item.Path, true); err == nil && imgCount > 0 {
									_ = store.UpdateComicPageCount(item.ID, imgCount)
								}
							}
						} else if archiveType == archive.TypeMobi || archiveType == archive.TypeAzw3 {
							// mobi/azw3 使用纯 Go 解析器直接检测内容类型（无需 Calibre）
							if archive.IsMobiImageHeavy(item.Path) {
								log.Printf("[full-sync] Detected image-heavy %s, marking as comic: %s", archiveType, item.Filename)
								_ = store.UpdateComicType(item.ID, "comic")
								// Recalculate page count: ebook page count is chapters,
								// but comic mode needs image count
								if imgCount, err := GetArchivePageCount(item.Path, true); err == nil && imgCount > 0 {
									_ = store.UpdateComicPageCount(item.ID, imgCount)
								}
							}
						}
					}
				}()
			}
		}()
	}

	for _, c := range comics {
		resolved, err := GlobalFileResolver.ResolveContentPath(c.ID)
		if err != nil || resolved.AbsolutePath == "" {
			continue
		}
		jobs <- workItem{ID: c.ID, Filename: c.Filename, Path: resolved.AbsolutePath, Source: resolved.LibraryType}
	}
	close(jobs)
	wg.Wait()

	if processed > 0 {
		log.Printf("[full-sync] Processed %d/%d archives (workers: %d)", processed, len(comics), numWorkers)
	}
}

// ============================================================
// MD5 Sync: 为缺少 MD5 哈希的漫画计算文件 MD5
// ============================================================

func getMD5Workers() int {
	cfg := config.GetSiteConfig()
	if cfg.ScannerConfig != nil && cfg.ScannerConfig.MD5Workers > 0 {
		return cfg.ScannerConfig.MD5Workers
	}
	return 2 // 默认 2 个并发，对网盘映射更友好
}

func md5Sync() {
	// 有活跃阅读会话时跳过 MD5 计算，避免 IO 竞争
	if isReadingActive() {
		log.Println("[md5-sync] Skipped: active reading session")
		return
	}

	comics, err := pendingLocalScanJobs(true, getFullSyncBatchSize())
	if err != nil || len(comics) == 0 {
		return
	}

	numWorkers := getMD5Workers()
	type workItem struct {
		ID       string
		Filename string
		Path     string
	}

	jobs := make(chan workItem, len(comics))
	var wg sync.WaitGroup
	var processed int64
	var mu sync.Mutex

	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				func() {
					defer func() {
						if r := recover(); r != nil {
							log.Printf("[md5-sync] PANIC processing %s: %v", item.Filename, r)
						}
					}()
					// 如果阅读开始了，立即停止 MD5 计算
					if isReadingActive() {
						log.Println("[md5-sync] Paused: active reading session detected")
						return
					}
					f, err := os.Open(item.Path)
					if err != nil {
						log.Printf("[md5-sync] Failed to open %s: %v", item.Filename, err)
						return
					}
					h := md5.New()
					if _, err := io.Copy(h, f); err != nil {
						f.Close()
						log.Printf("[md5-sync] Failed to hash %s: %v", item.Filename, err)
						return
					}
					f.Close()
					hash := fmt.Sprintf("%x", h.Sum(nil))
					if err := store.UpdateComicMD5Hash(item.ID, hash); err != nil {
						log.Printf("[md5-sync] Failed to update %s: %v", item.Filename, err)
					} else {
						mu.Lock()
						processed++
						mu.Unlock()
					}
				}()
			}
		}()
	}

	for _, c := range comics {
		var foundPath string
		if resolved, err := GlobalFileResolver.ResolveContentPath(c.ID); err == nil {
			foundPath = resolved.AbsolutePath
		}
		if foundPath == "" {
			continue
		}
		// 图片文件夹不计算 MD5（文件夹没有单一文件哈希的意义）
		if strings.HasSuffix(c.Filename, "/") {
			// 标记为特殊值，表示不需要 MD5
			_ = store.UpdateComicMD5Hash(c.ID, "folder")
			continue
		}
		jobs <- workItem{ID: c.ID, Filename: c.Filename, Path: foundPath}
	}
	close(jobs)
	wg.Wait()

	if processed > 0 {
		log.Printf("[md5-sync] Computed MD5 for %d/%d files (workers: %d)", processed, len(comics), numWorkers)
	}
}

// ============================================================
// 重新检测 mobi/azw3 文件的内容类型
// ============================================================

// Only files without a library association should consult the legacy site roots.
func ebookPathSource(libraryType, absPath string) string {
	switch libraryType {
	case "comic":
		return "comics"
	case "novel":
		return "novels"
	case "":
		return config.ClassifyPathSource(absPath)
	default:
		return libraryType
	}
}

func detectEbookInSource(mode, source string) bool {
	return mode == "all" || mode != "off" && source == "comics"
}

// RedetectEbookTypes 重新核对已入库的电子书（EPUB/MOBI/AZW3）类型：
//  1. 把"位于小说目录但被标记为 comic"的电子书回滚为 novel —— 解决历史上图文教材
//     被 image-heavy 检测误识别为漫画的问题（自愈）。
//  2. 在配置允许的范围内，对位于漫画目录的 mobi/azw3 重新做内容检测，
//     若图片占比高则升级为 comic。
//
// 返回总共修正的记录数。
func RedetectEbookTypes() int {
	return redetectEbookTypes(nil)
}

func redetectEbookTypes(ids []string) int {
	items, err := store.EbookScanItems(ids)
	if err != nil {
		log.Printf("[redetect] Failed to load ebooks: %v", err)
		return 0
	}
	mode := config.GetSiteConfig().ScannerConfig.EbookAutoDetectMode()
	fixed := 0
	for _, item := range items {
		if store.IsDrive115Comic(item.ID) || store.IsDrive115Root(item.Filename) {
			continue
		}
		file, err := GlobalFileResolver.ResolveContentPath(item.ID)
		if err != nil || file.AbsolutePath == "" {
			continue
		}
		path := file.AbsolutePath
		kind := item.Kind
		source := ebookPathSource(file.LibraryType, path)
		if source == "novels" && mode != "all" {
			kind = "novel"
		} else if kind == "novel" && detectEbookInSource(mode, source) {
			switch archive.DetectType(path) {
			case archive.TypeEpub:
				if archive.IsImageHeavyEpub(path) {
					kind = "comic"
				}
			case archive.TypeMobi, archive.TypeAzw3:
				if archive.IsMobiImageHeavy(path) {
					kind = "comic"
				}
			}
		}
		if kind == item.Kind && (kind != "comic" || mode == "off") {
			continue
		}
		pages, err := GetArchivePageCount(path, kind == "comic")
		if err != nil || pages <= 0 || (kind == item.Kind && pages == item.PageCount) {
			continue
		}
		if err := store.UpdateEbookScanItem(item, kind, pages); err != nil {
			log.Printf("[redetect] Failed to update %s: %v", item.ID, err)
			continue
		}
		fixed++
	}
	return fixed
}

// ============================================================
// Main sync orchestrator
// ============================================================

// SyncComicsToDatabase runs a quick sync if conditions are met.
func SyncComicsToDatabase() {
	syncMu.Lock()
	now := time.Now()

	// Cooldown check
	if now.Sub(lastSyncTime) < getScannerCooldown() {
		syncMu.Unlock()
		return
	}

	// Already running check
	if syncInProgress {
		syncMu.Unlock()
		return
	}

	initial := lastSyncTime.IsZero()
	syncInProgress = true
	lastSyncTime = now
	syncMu.Unlock()

	defer func() {
		syncMu.Lock()
		syncInProgress = false
		syncMu.Unlock()
	}()

	events := takeDirectoryEvents()
	changed, dirty := scanChangedDirectories()
	if initial || changed || len(events) > 0 || directoriesChanged() {
		if dirty != nil {
			for dir := range events {
				dirty[dir] = true
			}
		}
		result := scanLibraries(dirty)
		if result.err != nil {
			log.Printf("[quick-sync] %v", result.err)
			ResetScannerDirectorySnapshot()
			return
		}
		// Publish even an empty completed scan, but never replay a previous
		// batch on an idle tick. Let type detection and shelf persistence finish first.
		defer RunScanRulesForNewlyAdded(result.addedIDs)
		if len(result.changedIDs) > 0 {
			redetectEbookTypes(result.changedIDs)
		}
	}
	// A write notification may already have refreshed the stamp without changing any directory time.
	if err := persistWorkShelves(nil, true); err != nil {
		log.Printf("[work-sync] Failed to persist detected Works: %v", err)
	}
}

// SyncResult 保存同步结果的统计信息。
type SyncResult struct {
	Added        int  `json:"added"`
	Updated      int  `json:"updated"`
	Failed       bool `json:"failed,omitempty"`
	Busy         bool `json:"busy,omitempty"`
	Removed      int  `json:"removed"`
	Moved        int  `json:"moved"`     // libraryId 修正数量
	TypeFixed    int  `json:"typeFixed"` // 类型修正数量
	CacheCleared bool `json:"cacheCleared"`
}

// ForceSyncComicsToDatabase 强制执行全量同步，跳过 cooldown 和 directoriesChanged 检查。
// 用于手动触发同步，确保数据库归属、类型、缓存全部修正。
func ForceSyncComicsToDatabase() SyncResult {
	syncMu.Lock()
	if syncInProgress {
		syncMu.Unlock()
		log.Println("[force-sync] Already in progress, skipping")
		return SyncResult{Busy: true}
	}
	syncInProgress = true
	lastSyncTime = time.Now()
	syncMu.Unlock()

	defer func() {
		syncMu.Lock()
		syncInProgress = false
		syncMu.Unlock()
	}()

	log.Println("[force-sync] Starting forced sync (bypassing cooldown & directory check)")

	result := quickSyncDetailed()
	if result.err != nil {
		log.Printf("[force-sync] %v", result.err)
		result.Failed = true
		return result.SyncResult
	}
	added, removed := result.Added, result.Removed

	// 清理服务端缓存
	InvalidateAllCaches()

	if err := PersistDetectedWorksForLibraries(nil); err != nil {
		log.Printf("[work-sync] Failed to persist detected Works: %v", err)
	}

	// 重新检测已入库的 mobi/azw3 文件的内容类型
	reclassified := RedetectEbookTypes()
	RunScanRulesForNewlyAdded(result.addedIDs)

	log.Printf("[force-sync] Complete: added=%d, removed=%d, reclassified=%d", added, removed, reclassified)

	result.CacheCleared = true
	return result.SyncResult
}

// ============================================================
// fsnotify 文件系统监控
// ============================================================

// triggerDebouncedSync 防抖触发同步，避免短时间内大量文件变更触发多次同步。
func triggerDebouncedSync() {
	fsDebounceMu.Lock()
	defer fsDebounceMu.Unlock()

	if fsDebounceTicker != nil {
		fsDebounceTicker.Stop()
	}
	fsDebounceTicker = time.AfterFunc(getFSDebounceDelay(), func() {
		log.Println("[fsnotify] File change detected, triggering sync...")
		// 重置冷却时间以允许立即同步
		syncMu.Lock()
		lastSyncTime = time.Time{}
		syncMu.Unlock()

		SyncComicsToDatabase()
	})
}

// watchDirectoriesRecursive 递归添加目录到 watcher。
func watchDirectoriesRecursive(watcher *fsnotify.Watcher, root, start string, matcher *ScanExclusionMatcher) {
	filepath.WalkDir(start, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if matcher.matchesAbsolute(root, path) {
				return filepath.SkipDir
			}
			if err := watcher.Add(path); err != nil {
				log.Printf("[fsnotify] Failed to watch %s: %v", path, err)
			}
		}
		return nil
	})
}

// startFSWatcher 初始化并启动文件系统监控。
func startFSWatcher() {
	fsWatcherMu.Lock()
	defer fsWatcherMu.Unlock()

	if fsWatcher != nil {
		return // 已启动
	}

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("[fsnotify] Failed to create watcher: %v (falling back to polling)", err)
		return
	}
	fsWatcher = watcher
	matcher, err := currentScanExclusion()
	if err != nil {
		log.Printf("[fsnotify] Invalid exclusion rule: %v", err)
		_ = watcher.Close()
		fsWatcher = nil
		return
	}

	roots := getAllLibraryRootPaths()
	mounted := make(map[string]os.FileInfo)
	watchMountedRoots(watcher, roots, mounted, matcher)

	go func() {
		refreshes := newFileRefreshQueue()
		defer refreshes.stop()
		ticker := time.NewTicker(getQuickSyncInterval())
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if watchMountedRoots(watcher, roots, mounted, matcher) {
					triggerDebouncedSync()
				}
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}

				if event.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename|fsnotify.Write) != 0 {
					name := filepath.Base(event.Name)
					root := scannerPathRoot(event.Name, roots)
					if root == "" || matcher.matchesAbsolute(root, event.Name) {
						continue
					}

					if event.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0 {
						noteDirectoryEvent(event.Name)
					}
					// 新建子目录时也需要监控
					if event.Op&fsnotify.Create != 0 {
						if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
							watchDirectoriesRecursive(watcher, root, event.Name, matcher)
							log.Printf("[fsnotify] New subdirectory detected, watching: %s", event.Name)
						}
					}

					if config.IsSupportedFile(name) || config.IsImageFile(name) {
						if event.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0 {
							triggerDebouncedSync()
						}
						if event.Op&(fsnotify.Write|fsnotify.Create) != 0 {
							refreshes.schedule(event.Name, getFSDebounceDelay())
						}
					}
				}

			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				log.Printf("[fsnotify] Watcher error: %v", err)
			}
		}
	}()

	log.Println("[fsnotify] File system watcher started ✅")
}

func RefreshScanWatcher() {
	fsWatcherMu.Lock()
	if fsWatcher == nil {
		fsWatcherMu.Unlock()
		return
	}
	_ = fsWatcher.Close()
	fsWatcher = nil
	fsWatcherMu.Unlock()
	startFSWatcher()
}

// ============================================================
// Background sync scheduler
// ============================================================

const (
	bgQuickSyncInterval_deprecated = 0 // 已不使用，改为从配置读取
	bgFullSyncInterval_deprecated  = 0
)

// StartBackgroundSync starts the background sync goroutines.
// Safe to call multiple times — only starts once.
func StartBackgroundSync() {
	bgSyncMu.Lock()
	defer bgSyncMu.Unlock()

	if bgSyncStarted {
		return
	}
	bgSyncStarted = true

	// Initial quick sync on startup
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[bg-sync] PANIC in initial sync: %v", r)
			}
		}()
		SyncComicsToDatabase()
	}()

	// 启动 fsnotify 文件监控（实时响应文件变更）
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[bg-sync] PANIC in fsnotify watcher: %v", r)
			}
		}()
		startFSWatcher()
	}()

	// Periodic quick sync (作为 fsnotify 的兜底保障)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[bg-sync] PANIC in periodic quick sync: %v", r)
			}
		}()
		ticker := time.NewTicker(getQuickSyncInterval())
		defer ticker.Stop()
		for range ticker.C {
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[bg-sync] PANIC during quick sync tick: %v", r)
					}
				}()
				SyncComicsToDatabase()
			}()
		}
	}()

	// Periodic full sync (process page counts)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[bg-sync] PANIC in periodic full sync: %v", r)
			}
		}()
		// Wait a bit for initial quick sync to finish
		time.Sleep(5 * time.Second)

		ticker := time.NewTicker(getFullSyncInterval())
		defer ticker.Stop()
		for range ticker.C {
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[bg-sync] PANIC during full sync tick: %v", r)
					}
				}()
				// 有活跃阅读会话时跳过 fullSync，避免 IO 竞争
				if isReadingActive() {
					log.Println("[bg-sync] Skipped full sync: active reading session")
					return
				}
				fullSync()
				md5Sync() // 在 full sync 之后计算 MD5
			}()
		}
	}()

	log.Println("[bg-sync] Background sync scheduler started (fsnotify + polling fallback)")
}

// ============================================================
// 清理无效漫画（文件已不存在的数据库记录）
// ============================================================

// CleanupInvalidComics 检查数据库中所有漫画记录，删除磁盘上文件已不存在的记录。
// 返回被删除的漫画数量。
// missingGracePeriod is how long a comic can be missing from disk before being deleted.
// This protects against NAS/NFS/CIFS temporary unmounts.
const missingGracePeriod = 24 * time.Hour

// SyncLibraryByID 仅扫描指定书库对应的根目录，并更新该书库的扫描状态。
func SyncLibraryByID(libraryID string) (added, removed int, err error) {
	if store.IsDrive115Library(libraryID) {
		return 0, 0, ErrDrive115ReadOnly
	}
	if !tryBeginLibraryOperation(libraryID) {
		return 0, 0, fmt.Errorf("library operation is already running")
	}
	defer endLibraryOperation(libraryID)
	syncMu.Lock()
	if syncInProgress {
		syncMu.Unlock()
		return 0, 0, fmt.Errorf("another library sync is already running")
	}
	syncInProgress = true
	syncMu.Unlock()
	defer func() {
		syncMu.Lock()
		syncInProgress = false
		syncMu.Unlock()
	}()
	matcher, err := currentScanExclusion()
	if err != nil {
		return 0, 0, err
	}

	lib, err := store.GetLibraryByID(libraryID)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to fetch library: %w", err)
	}
	if lib == nil {
		return 0, 0, fmt.Errorf("library not found")
	}
	if !store.IsLocalLibrary(*lib) {
		return 0, 0, ErrDrive115ReadOnly
	}
	if !lib.Enabled {
		return 0, 0, fmt.Errorf("library is disabled")
	}
	ownership, err := LoadLibraryOwnership()
	if err != nil {
		return 0, 0, fmt.Errorf("failed to build library ownership: %w", err)
	}

	useFolderComics := lib.Type != "novel"

	existing, err := store.GetComicIDsByLibraryID(libraryID)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to query existing comics: %w", err)
	}
	// A misassigned remote row must not be included in the library-wide type update.
	canUpdateTypes := true
	for id := range existing {
		if store.IsDrive115Comic(id) {
			canUpdateTypes = false
			break
		}
	}
	if canUpdateTypes {
		if err := store.UpdateLibraryComicsType(libraryID, lib.Type); err != nil {
			log.Printf("[WARN] Failed to sync comic types for library %s: %v", libraryID, err)
		}
	}

	// 收集所有根目录路径（RootPaths 已包含主路径和额外路径）
	rootPaths := lib.RootPaths
	if len(rootPaths) == 0 {
		rootPaths = []string{lib.RootPath}
	}

	// 遍历所有根目录收集文件
	var allFiles []diskFile
	var missingPaths []string
	scanComplete := true
	scan := newLibraryScan(libraryID, rootPaths, lib.Type+":"+matcher.Pattern(), nil, make(map[string]time.Time))
	for i, rootPath := range rootPaths {
		if ownership.RootHasExactConflict(rootPath) || !ownership.IsOwnedBy(libraryID, rootPath) {
			return 0, 0, fmt.Errorf("root path is assigned to more than one library: %s", rootPath)
		}
		// 检查路径是否存在
		info, err := os.Stat(rootPath)
		if err != nil || !info.IsDir() {
			manualRootComplete(libraryID, rootPath, nil, len(rootPaths), 0)
			missingPaths = append(missingPaths, rootPath)
			scanComplete = false
			continue
		}
		files, walkComplete := scanDirectoryTree(libraryID, rootPath, useFolderComics, ownership, matcher, scan.mounts[i])
		if !walkComplete || !manualRootComplete(libraryID, rootPath, info, len(rootPaths), len(files)) {
			scanComplete = false
		}
		allFiles = append(allFiles, files...)
	}
	if len(rootPaths) > 1 {
		allFiles = firstMountedFiles(allFiles)
	}
	// 如果有缺失的路径，记录警告但不中断扫描
	if len(missingPaths) > 0 {
		fmt.Printf("[WARN] Library %s: %d root path(s) not found or not a directory: %v\n", libraryID, len(missingPaths), missingPaths)
	}

	for i := range allFiles {
		if lib.Type == "novel" {
			allFiles[i].Source = "novels"
		} else if lib.Type == "mixed" {
			allFiles[i].Source = "mixed"
		} else {
			allFiles[i].Source = "comics"
		}
		allFiles[i].LibraryID = libraryID
	}

	fileMap := make(map[string]diskFile, len(allFiles))
	for _, f := range allFiles {
		fileMap[f.ID] = f
	}
	allDiskIDs := make([]string, 0, len(fileMap))
	for id := range fileMap {
		allDiskIDs = append(allDiskIDs, id)
	}
	scanStates, err := store.GetComicScanStatesByIDs(allDiskIDs)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to query comic scan states: %w", err)
	}
	changedExistingIDs := make([]string, 0)
	changedFileSizes := make(map[string]int64)
	for id, file := range fileMap {
		state, exists := scanStates[id]
		if !exists {
			continue
		}
		if isDrive115Source(id, state.LibraryID, state.RelativePath) {
			return 0, 0, ErrDrive115ReadOnly
		}
		if state.FileSize != file.FileSize {
			changedExistingIDs = append(changedExistingIDs, id)
			changedFileSizes[id] = file.FileSize
		}
	}
	sort.Strings(changedExistingIDs)

	var toRemove []string
	if scanComplete {
		existingIDs := make([]string, 0, len(existing))
		for id := range existing {
			if _, found := fileMap[id]; !found {
				existingIDs = append(existingIDs, id)
			}
		}
		identities, identityErr := store.GetComicSourceIdentities(existingIDs)
		if identityErr != nil {
			return 0, 0, fmt.Errorf("failed to inspect stale library records: %w", identityErr)
		}
		for _, identity := range identities {
			if isDrive115Source(identity.ID, identity.LibraryID, identity.RelativePath) || matcher.Matches(identity.RelativePath) {
				continue
			}
			if recordDelegatedToAnotherLibrary(*lib, identity.RelativePath, ownership) {
				continue
			}
			toRemove = append(toRemove, identity.ID)
		}
	}

	// 只查询磁盘上发现的文件是否已存在于数据库（避免加载全库）
	diskIDs := make([]string, 0, len(fileMap))
	for id := range fileMap {
		if _, ok := existing[id]; !ok {
			diskIDs = append(diskIDs, id)
		}
	}
	existingInOther, err := store.GetComicsLibraryIDsByIDs(diskIDs)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to query existing comics by IDs: %w", err)
	}

	// 构建根目录集合，用于判断文件是否真的属于当前书库
	rootPathSet := make(map[string]bool, len(rootPaths))
	for _, rp := range rootPaths {
		rootPathSet[filepath.Clean(rp)] = true
	}

	var toAdd []struct {
		ID       string
		Filename string
		Title    string
		FileSize int64
	}
	var toMove []string // 已在其他书库中的文件ID，需要移动到当前书库

	for id, f := range fileMap {
		if _, ok := existing[id]; !ok {
			if otherLib, existsInOther := existingInOther[id]; existsInOther && otherLib != "" && otherLib != libraryID {
				// 只有当文件物理路径确实属于当前书库根目录时才移动，防止重叠目录导致反复迁移
				if fileBelongsToRootPaths(f.Filename, rootPaths, rootPathSet) {
					toMove = append(toMove, id)
				}
			} else {
				// 文件不存在，需要新增
				toAdd = append(toAdd, struct {
					ID       string
					Filename string
					Title    string
					FileSize int64
				}{ID: f.ID, Filename: f.Filename, Title: f.Title, FileSize: f.FileSize})
			}
		}
	}

	if len(toAdd) > 0 {
		fileSourceMap := make(map[string]string, len(fileMap))
		fileLibraryMap := make(map[string]string, len(fileMap))
		for id, f := range fileMap {
			fileSourceMap[id] = f.Source
			fileLibraryMap[id] = f.LibraryID
		}
		for i := 0; i < len(toAdd); i += dbBatchSize {
			end := i + dbBatchSize
			if end > len(toAdd) {
				end = len(toAdd)
			}
			if err := store.BulkCreateComicsWithSource(toAdd[i:end], fileSourceMap, fileLibraryMap); err != nil {
				return 0, 0, fmt.Errorf("failed to insert comics: %w", err)
			}
		}
	}

	// 移动已在其他书库中的文件到当前书库
	if len(toMove) > 0 {
		comicType := "comic"
		if lib.Type == "novel" {
			comicType = "novel"
		}
		if err := store.BulkUpdateComicLibraryID(toMove, libraryID, comicType); err != nil {
			return 0, 0, fmt.Errorf("failed to move comics to library: %w", err)
		}
	}

	replaced, _, err := refreshScanFiles(allFiles, changedFileSizes)
	if err != nil {
		return len(toAdd) + len(toMove), 0, fmt.Errorf("failed to refresh changed comics: %w", err)
	}
	changedExistingIDs = append(changedExistingIDs, replaced...)

	if len(toRemove) > 0 {
		if err := store.BulkDeleteComicsByIDs(toRemove); err != nil {
			return 0, 0, fmt.Errorf("failed to remove stale library records: %w", err)
		}
		log.Printf("[library-scan] Removed %d stale records from library %s", len(toRemove), libraryID)
	}

	totalAdded := len(toAdd) + len(toMove)
	if err := store.UpdateLibraryScanStatus(libraryID, totalAdded, len(allFiles)); err != nil {
		return totalAdded, len(toRemove), fmt.Errorf("failed to update library scan status: %w", err)
	}

	// 单书库扫描完成后清理缓存
	if totalAdded > 0 || len(toRemove) > 0 || len(changedExistingIDs) > 0 {
		InvalidateAllCaches()
	}

	if err := PersistDetectedWorksForLibraries([]string{libraryID}); err != nil {
		return totalAdded, len(toRemove), fmt.Errorf("failed to persist detected Works: %w", err)
	}
	scan.finish(libraryID, scanComplete)
	// totalAdded also counts ownership repairs. The insert is ON CONFLICT
	// DO NOTHING, so exclude even legacy rows without a library assignment.
	addedIDs := make([]string, 0, len(toAdd))
	for _, item := range toAdd {
		if _, existed := scanStates[item.ID]; !existed {
			addedIDs = append(addedIDs, item.ID)
		}
	}
	sort.Strings(addedIDs)
	RunScanRulesForNewlyAdded(addedIDs)
	return totalAdded, len(toRemove), nil
}

func CleanupInvalidComics() (int, error) {
	roots, err := availableCleanupRoots()
	if err != nil {
		return 0, err
	}
	files, err := store.ListCleanupSources()
	if err != nil {
		return 0, err
	}
	var nowMissingIDs, reappearedIDs []string
	confirmed := make(map[string]bool)
	for _, file := range files {
		paths, known := roots[file.LibraryID]
		if isDrive115Source(file.ID, file.LibraryID, file.Filename) || (known && paths == nil) {
			continue
		}
		if definitelyMissing(paths, file.Filename) {
			confirmed[file.ID] = true
			nowMissingIDs = append(nowMissingIDs, file.ID)
		} else if file.Missing {
			// Restart the grace period after an unverified mount, never age through an outage.
			reappearedIDs = append(reappearedIDs, file.ID)
		}
	}
	if len(reappearedIDs) > 0 {
		if err := store.UnmarkComicsAsMissing(reappearedIDs); err != nil {
			log.Printf("[cleanup] Failed to unmark reappeared comics: %v", err)
		}
	}

	// Mark newly missing comics with a timestamp
	if len(nowMissingIDs) > 0 {
		if err := store.MarkComicsAsMissing(nowMissingIDs); err != nil {
			log.Printf("[cleanup] Failed to mark missing comics: %v", err)
			return 0, err
		}
		log.Printf("[cleanup] Marked %d comics as missing (grace period: %v)", len(nowMissingIDs), missingGracePeriod)
	}

	// Only delete comics that have been missing longer than the grace period
	expiredIDs, err := store.GetMissingComicIDsOlderThan(missingGracePeriod)
	if err != nil {
		log.Printf("[cleanup] Failed to query expired missing comics: %v", err)
		return 0, err
	}

	eligible := expiredIDs[:0]
	for _, id := range expiredIDs {
		if confirmed[id] {
			eligible = append(eligible, id)
		}
	}
	expiredIDs = eligible
	if len(expiredIDs) == 0 {
		return 0, nil
	}

	for i := 0; i < len(expiredIDs); i += dbBatchSize {
		end := i + dbBatchSize
		if end > len(expiredIDs) {
			end = len(expiredIDs)
		}
		if err := store.BulkDeleteComicsByIDs(expiredIDs[i:end]); err != nil {
			log.Printf("[cleanup] Failed to bulk delete expired comics: %v", err)
			return 0, err
		}
	}

	log.Printf("[cleanup] Removed %d expired comics (missing for > %v)", len(expiredIDs), missingGracePeriod)
	return len(expiredIDs), nil
}
