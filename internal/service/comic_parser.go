package service

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// ============================================================
// Reader cache pool (LRU, prevents re-opening same archive)
// ============================================================

type cachedReader struct {
	open      sync.Once
	reader    archive.Reader
	err       error
	refs      int // One reference for the pool and one per lease, including pending opens.
	lastUsed  time.Time
	signature string
}

type readerLease struct {
	*cachedReader
	released bool
}

func (lease *readerLease) release() {
	readerPoolMu.Lock()
	defer readerPoolMu.Unlock()
	if !lease.released {
		lease.released = true
		lease.dropRefLocked()
	}
}

func (cached *cachedReader) dropRefLocked() {
	cached.refs--
	if cached.refs == 0 && cached.err == nil {
		cached.reader.Close()
	}
}

func retireReaderLocked(fp string) {
	cached := readerPool[fp]
	delete(readerPool, fp)
	cached.dropRefLocked()
}

var (
	readerPool    = make(map[string]*cachedReader)
	readerPoolMu  sync.Mutex
	readerPoolTTL = 5 * time.Minute // Increased from 60s: TXT/EPUB readers are expensive to create
	readerPoolMax = 8               // Increased from 5: allow more concurrent readers
)

func init() {
	// Periodic cleanup of expired readers
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			cleanExpiredReaders()
		}
	}()
}

func cleanExpiredReaders() {
	readerPoolMu.Lock()
	defer readerPoolMu.Unlock()

	now := time.Now()
	for fp, cached := range readerPool {
		if now.Sub(cached.lastUsed) > readerPoolTTL {
			retireReaderLocked(fp)
		}
	}
}

func readerSignature(info os.FileInfo) string {
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

// Each successful acquisition must be paired with defer lease.release().
func getPooledReader(fp string) (*readerLease, error) {
	info, err := os.Stat(fp)
	if err != nil {
		return nil, err
	}
	signature := readerSignature(info)
	readerPoolMu.Lock()
	cached := readerPool[fp]
	if cached == nil || cached.signature != signature {
		if cached != nil {
			retireReaderLocked(fp)
		} else if len(readerPool) >= readerPoolMax {
			var oldest string
			for path, entry := range readerPool {
				if oldest == "" || entry.lastUsed.Before(readerPool[oldest].lastUsed) {
					oldest = path
				}
			}
			retireReaderLocked(oldest)
		}
		cached = &cachedReader{signature: signature, refs: 1}
		readerPool[fp] = cached
	}
	cached.refs++
	cached.lastUsed = time.Now()
	readerPoolMu.Unlock()

	// Reserve before opening so invalidation cannot be undone by a slow open.
	cached.open.Do(func() {
		cached.reader, cached.err = archive.NewReader(fp)
		if cached.err != nil {
			readerPoolMu.Lock()
			if readerPool[fp] == cached {
				retireReaderLocked(fp)
			}
			readerPoolMu.Unlock()
		}
	})
	lease := &readerLease{cachedReader: cached}
	if cached.err != nil {
		lease.release()
		return nil, cached.err
	}
	return lease, nil
}

// InvalidateReaderPool closes idle readers immediately and busy readers on last release.
func InvalidateReaderPool() {
	readerPoolMu.Lock()
	defer readerPoolMu.Unlock()

	for fp := range readerPool {
		retireReaderLocked(fp)
	}
}

// ============================================================
// Page list cache
// ============================================================

type pageListCacheEntry struct {
	entries       []string
	coverPage     int
	chapterTitles []string
	chapterInfos  []ChapterInfo
	isPdf         bool
	isNovel       bool
	ts            time.Time
}

var (
	pageListCache    = make(map[string]*pageListCacheEntry)
	pageListCacheMu  sync.RWMutex
	pageListCacheTTL = 5 * time.Minute
)

func pageListCacheKey(comicID, signature string) string {
	return comicID + ":" + signature
}

func cachedPageList(key string, isNovel bool) *pageListCacheEntry {
	pageListCacheMu.RLock()
	defer pageListCacheMu.RUnlock()
	cached := pageListCache[key]
	if cached == nil || cached.isNovel != isNovel || time.Since(cached.ts) >= pageListCacheTTL {
		return nil
	}
	return cached
}

func invalidatePageListCache() {
	pageListCacheMu.Lock()
	defer pageListCacheMu.Unlock()
	pageListCache = make(map[string]*pageListCacheEntry)
}

// InvalidateAllCaches clears all in-memory caches.
func InvalidateAllCaches() {
	archive.ClearZipKindCache("")
	invalidatePageIndexes()
	InvalidateReaderPool()
	invalidatePageListCache()
}

// ============================================================
// Find comic file on disk
// ============================================================

// FindComicFilePath finds the file path for a comic by looking up its filename in DB,
// then searching directories. 优先使用 comic.LibraryID 对应书库的 rootPaths 查找，
// 防止跨书库读取文件。
func FindComicFilePath(comicID string) (string, string, error) {
	resolved, err := GlobalFileResolver.ResolveContentPath(comicID)
	if err != nil {
		return "", "", err
	}
	return resolved.AbsolutePath, resolved.RelativePath, nil
}

// ============================================================
// Get comic pages (list of page entry names)
// ============================================================

// ChapterInfo carries optional hierarchy metadata for a flattened novel TOC.
type ChapterInfo struct {
	Title       string
	Level       int
	ParentIndex int
	HasChildren bool
}

// PagesResult holds page list data with optional chapter info for novels.
type PagesResult struct {
	Entries       []string
	ChapterTitles []string // non-nil only for novel formats
	ChapterInfos  []ChapterInfo
	IsNovel       bool
	IsPdf         bool
}

// GetComicPagesEx returns pages with extended info (chapter titles for novels).
func GetComicPagesEx(comicID string) (*PagesResult, error) {
	return GetComicPagesContext(context.Background(), comicID)
}

func GetComicPagesContext(ctx context.Context, comicID string) (*PagesResult, error) {
	if store.IsDrive115Comic(comicID) {
		return Drive115().pages(ctx, comicID)
	}
	fp, _, err := FindComicFilePath(comicID)
	if err != nil {
		return nil, err
	}

	archiveType := archive.DetectType(fp)

	// 一次性获取 comic 信息，避免重复查询
	comic, dbErr := store.GetComicByID(comicID)

	// 优先使用数据库中的 type 字段判断是否为小说
	// 这样可以正确处理被标记为漫画的 epub 文件（图片为主的 epub）
	isNovel := archive.IsNovelType(archiveType)
	if archive.IsEbookType(archiveType) && dbErr == nil && comic != nil {
		if comic.ComicType == "comic" {
			isNovel = false // 数据库中标记为漫画，覆盖默认的小说判断
		} else if comic.ComicType == "novel" && (archiveType == archive.TypeMobi || archiveType == archive.TypeAzw3) {
			// MOBI/AZW3 文件默认被标记为 novel，但可能实际是图片为主的漫画
			// 在首次打开时进行实时检测，如果是图片为主则自动修正类型（纯 Go，无需 Calibre）
			if archive.IsMobiImageHeavy(fp) {
				log.Printf("[pages] Auto-detected image-heavy %s, reclassifying as comic: %s", archiveType, comic.Filename)
				_ = store.UpdateComicType(comicID, "comic")
				// Recalculate page count: novel mode counts chapters,
				// comic mode needs image count
				if imgCount, err := GetArchivePageCount(fp, true); err == nil && imgCount > 0 {
					_ = store.UpdateComicPageCount(comicID, imgCount)
				}
				isNovel = false
			}
		}
	}

	// Check cache for entries — 使用文件大小和修改时间作为缓存键，避免阅读进度更新导致缓存失效
	cacheKey := comicID
	if stat, statErr := os.Stat(fp); statErr == nil {
		cacheKey = pageListCacheKey(comicID, readerSignature(stat))
	}
	if cached := cachedPageList(cacheKey, isNovel); cached != nil {
		result := &PagesResult{Entries: cached.entries, IsNovel: isNovel, IsPdf: cached.isPdf}
		if isNovel {
			result.ChapterTitles = cached.chapterTitles
			result.ChapterInfos = cached.chapterInfos
		}
		return result, nil
	}

	var entries []string
	var chapterTitles []string
	var chapterInfos []ChapterInfo
	var isPdf bool

	switch {
	case archiveType == archive.TypePdf:
		entries, err = comicPDFPages(fp)
		if err != nil {
			return nil, err
		}
		isPdf = true

	case isNovel:
		lease, err := getPooledReader(fp)
		if err != nil {
			return nil, err
		}
		defer lease.release()
		reader := lease.reader
		cacheKey = pageListCacheKey(comicID, lease.signature)
		// Set comic ID for EPUB image URL rewriting
		if archiveType == archive.TypeEpub || archiveType == archive.TypeMobi || archiveType == archive.TypeAzw3 {
			archive.SetEpubComicID(reader, comicID)
		}
		// For novels, list entries directly (they are virtual chapter files)
		for _, e := range reader.ListEntries() {
			if !e.IsDirectory {
				entries = append(entries, e.Name)
			}
		}
		chapterTitles = getChapterTitles(reader, archiveType)
		chapterInfos = getChapterInfos(reader, archiveType, chapterTitles)

	default:
		lease, err := getPooledReader(fp)
		if err != nil {
			return nil, err
		}
		defer lease.release()
		reader := lease.reader
		cacheKey = pageListCacheKey(comicID, lease.signature)
		// E-book archives in comic mode: treat embedded images as pages
		// (epub/mobi/azw3 readers return chapter entries, not image files)
		if archive.IsEbookType(archiveType) && !isNovel {
			switch archiveType {
			case archive.TypeMobi, archive.TypeAzw3:
				entries = archive.ListMobiEmbeddedImages(reader)
			default:
				entries = archive.ListEpubEmbeddedImages(reader)
			}
		} else {
			entries = archive.GetImageEntries(reader)
		}
	}

	pageListCacheMu.Lock()
	pageListCache[cacheKey] = &pageListCacheEntry{
		entries:       entries,
		chapterTitles: chapterTitles,
		chapterInfos:  chapterInfos,
		isPdf:         isPdf,
		isNovel:       isNovel,
		ts:            time.Now(),
	}
	pageListCacheMu.Unlock()

	// Invalidate disk cache if page order changed (e.g. zip→spine order fix)
	invalidatePageImageCacheIfNeeded(comicID, entries)

	return &PagesResult{
		Entries:       entries,
		ChapterTitles: chapterTitles,
		ChapterInfos:  chapterInfos,
		IsNovel:       isNovel,
		IsPdf:         isPdf,
	}, nil
}

// GetComicPages returns the sorted list of page entry names (backward compatible).
func GetComicPages(comicID string) ([]string, error) {
	result, err := GetComicPagesEx(comicID)
	if err != nil {
		return nil, err
	}
	return result.Entries, nil
}

// getChapterTitles extracts chapter titles from a novel reader.
func getChapterTitles(r archive.Reader, archiveType archive.ArchiveType) []string {
	switch archiveType {
	case archive.TypeTxt:
		return archive.GetTxtChapterTitles(r)
	case archive.TypeEpub:
		return archive.GetEpubChapterTitles(r)
	case archive.TypeMobi, archive.TypeAzw3:
		// 优先尝试 MOBI 原生解析器的章节标题
		if titles := archive.GetMobiChapterTitles(r); titles != nil {
			return titles
		}
		// 回退到 EPUB 解析器（Calibre 转换后的情况）
		return archive.GetEpubChapterTitles(r)
	case archive.TypeHtml:
		return archive.GetHtmlChapterTitles(r)
	}
	return nil
}

func getChapterInfos(r archive.Reader, archiveType archive.ArchiveType, titles []string) []ChapterInfo {
	if archiveType == archive.TypeEpub {
		epubInfos := archive.GetEpubChapterInfos(r)
		infos := make([]ChapterInfo, len(epubInfos))
		for i, info := range epubInfos {
			infos[i] = ChapterInfo{
				Title:       info.Title,
				Level:       info.Level,
				ParentIndex: info.ParentIndex,
				HasChildren: info.HasChildren,
			}
		}
		return infos
	}

	infos := make([]ChapterInfo, len(titles))
	for i, title := range titles {
		infos[i] = ChapterInfo{Title: title, ParentIndex: -1}
	}
	return infos
}

// ============================================================
// Get chapter content (text for novel formats)
// ============================================================

// ChapterContent holds the extracted chapter text.
type ChapterContent struct {
	Content  string `json:"content"`
	Title    string `json:"title"`
	MimeType string `json:"mimeType"`
}

// GetChapterContent extracts a single chapter's text content.
func GetChapterContent(comicID string, chapterIndex int) (*ChapterContent, error) {
	fp, _, err := FindComicFilePath(comicID)
	if err != nil {
		return nil, err
	}

	archiveType := archive.DetectType(fp)
	if !archive.IsNovelType(archiveType) {
		return nil, fmt.Errorf("not a novel format: %s", fp)
	}

	lease, err := getPooledReader(fp)
	if err != nil {
		return nil, err
	}
	defer lease.release()
	reader := lease.reader

	// Set comic ID on EPUB reader for image URL rewriting
	if archiveType == archive.TypeEpub || archiveType == archive.TypeMobi || archiveType == archive.TypeAzw3 {
		archive.SetEpubComicID(reader, comicID)
	}

	allEntries := reader.ListEntries()
	var chapters []string
	for _, e := range allEntries {
		if !e.IsDirectory {
			chapters = append(chapters, e.Name)
		}
	}

	if chapterIndex < 0 || chapterIndex >= len(chapters) {
		return nil, fmt.Errorf("chapter index %d out of range (0-%d)", chapterIndex, len(chapters)-1)
	}

	entryName := chapters[chapterIndex]
	data, err := reader.ExtractEntry(entryName)
	if err != nil {
		return nil, fmt.Errorf("extract chapter %d: %w", chapterIndex, err)
	}

	title := ""
	key := pageListCacheKey(comicID, lease.signature)
	if cached := cachedPageList(key, true); cached != nil && chapterIndex < len(cached.chapterTitles) {
		title = cached.chapterTitles[chapterIndex]
	}
	if title == "" {
		titles := getChapterTitles(reader, archiveType)
		if titles != nil && chapterIndex < len(titles) {
			title = titles[chapterIndex]
		}
	}

	mimeType := "text/plain; charset=utf-8"
	if archiveType == archive.TypeEpub || archiveType == archive.TypeMobi || archiveType == archive.TypeAzw3 || archiveType == archive.TypeHtml {
		mimeType = "text/html; charset=utf-8" // EPUB/HTML returns sanitized HTML for rich rendering
	}

	return &ChapterContent{
		Content:  string(data),
		Title:    title,
		MimeType: mimeType,
	}, nil
}

// ============================================================
// Get EPUB resource (images, etc.)
// ============================================================

// EpubResource holds the extracted resource data from an EPUB.
type EpubResource struct {
	Data     []byte
	MimeType string
}

// GetEpubResource extracts a resource (image, etc.) from an EPUB file.
func GetEpubResource(comicID string, resourcePath string) (*EpubResource, error) {
	fp, _, err := FindComicFilePath(comicID)
	if err != nil {
		return nil, err
	}

	archiveType := archive.DetectType(fp)
	if archiveType != archive.TypeEpub && archiveType != archive.TypeMobi && archiveType != archive.TypeAzw3 {
		return nil, fmt.Errorf("not an EPUB file: %s", fp)
	}

	lease, err := getPooledReader(fp)
	if err != nil {
		return nil, err
	}
	defer lease.release()
	reader := lease.reader

	data, mimeType, err := archive.GetEpubResourceData(reader, resourcePath)
	if err != nil {
		return nil, err
	}

	return &EpubResource{Data: data, MimeType: mimeType}, nil
}

// ============================================================
// Get page image (with disk cache)
// ============================================================

// PageImage holds the extracted page data.
type PageImage struct {
	Data     []byte
	MimeType string
}

// GetPageImage extracts a single page from the archive.
// Uses disk cache to avoid re-extracting.
func GetPageImage(comicID string, pageIndex int) (*PageImage, error) {
	file, err := GetPageFile(comicID, pageIndex)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(file.Path)
	if err != nil {
		return nil, err
	}
	return &PageImage{Data: data, MimeType: file.MimeType}, nil
}

// GetPageImageData extracts raw image bytes for cover selection and converters.
func GetPageImageData(comicID string, pageIndex int) ([]byte, error) {
	img, err := GetPageImage(comicID, pageIndex)
	if err != nil {
		return nil, err
	}
	return img.Data, nil
}

// ============================================================
// Get comic thumbnail
// ============================================================

// GetComicThumbnail returns the thumbnail and cover aspect ratio for a comic.
func GetComicThumbnail(comicID string) ([]byte, string, float64, error) {
	comic, dbErr := store.GetComicByID(comicID)
	name := archive.ThumbnailCacheName(comicID)
	if dbErr == nil && comic != nil {
		pdf := strings.EqualFold(filepath.Ext(comic.RelativePath), ".pdf") || strings.EqualFold(filepath.Ext(comic.Filename), ".pdf")
		if data, err := archive.ReadThumbnail(name); err == nil && len(data) > 0 && (!pdf || !archive.IsPDFPlaceholder(data)) {
			return data, archive.ThumbnailMimeType(data), 0, nil
		}
	}
	if dbErr == nil && comic != nil && strings.TrimSpace(comic.CoverImageURL) != "" {
		if err := cacheCoverAsThumbnail(comicID, comic.CoverImageURL); err == nil {
			if data, readErr := archive.ReadThumbnail(name); readErr == nil && len(data) > 0 {
				return data, archive.ThumbnailMimeType(data), 0, nil
			}
		} else {
			log.Printf("[thumbnail] external cover failed for %s, falling back to archive cover: %v", comicID, err)
		}
	}

	if store.IsDrive115Comic(comicID) {
		return nil, "", 0, errDriveCoverPending
	}
	fp, _, err := FindComicFilePath(comicID)
	if err != nil {
		return nil, "", 0, err
	}
	return archive.GenerateThumbnail(fp, comicID)
}

// ============================================================
// Get page count from archive (used by fullSync)
// ============================================================

// GetArchivePageCount opens an archive and counts image entries (or chapters for novels).
// When isComic is true for ebook formats, it counts embedded images instead of chapters.
func GetArchivePageCount(fp string, isComic ...bool) (int, error) {
	archiveType := archive.DetectType(fp)
	forceComic := len(isComic) > 0 && isComic[0]

	if archiveType == archive.TypePdf {
		return archive.GetPdfPageCount(fp)
	}

	// 图片文件夹漫画：直接使用 Reader 计算图片数量
	if archiveType == archive.TypeImageFolder {
		reader, err := archive.NewReader(fp)
		if err != nil {
			return 0, err
		}
		defer reader.Close()
		images := archive.GetImageEntries(reader)
		return len(images), nil
	}

	reader, err := archive.NewReader(fp)
	if err != nil {
		return 0, err
	}
	defer reader.Close()

	// For ebook archives marked as comic, count embedded images
	if archive.IsEbookType(archiveType) && forceComic {
		switch archiveType {
		case archive.TypeMobi, archive.TypeAzw3:
			return archive.CountMobiEmbeddedImages(reader), nil
		default:
			images := archive.ListEpubEmbeddedImages(reader)
			return len(images), nil
		}
	}

	// For novel formats, count chapters (non-directory entries)
	if archive.IsNovelType(archiveType) {
		count := 0
		for _, e := range reader.ListEntries() {
			if !e.IsDirectory {
				count++
			}
		}
		return count, nil
	}

	images := archive.GetImageEntries(reader)
	return len(images), nil
}

// invalidatePageImageCacheIfNeeded clears the disk-based page image cache
// for a comic when the page list order has changed (e.g., switching from
// zip-ordered to spine-ordered for manga EPUBs).
func invalidatePageImageCacheIfNeeded(comicID string, entries []string) {
	if len(entries) == 0 {
		return
	}

	cacheDir := filepath.Join(config.GetPagesCacheDir(), comicID)

	// Include both page order and source file identity so replacing a file at
	// the same path cannot leave stale extracted or OPDS-PSE pages behind.
	sourceFingerprint := ""
	currentReaderDir := ""
	if sourcePath, _, err := FindComicFilePath(comicID); err == nil {
		if info, statErr := os.Stat(sourcePath); statErr == nil {
			sourceFingerprint = fmt.Sprintf("%d|%d", info.Size(), info.ModTime().UnixNano())
			currentReaderDir = readerCacheDir(comicID, sourcePath, info)
		}
	}
	fingerprint := fmt.Sprintf("%s|%s|%s|%d|%s",
		entries[0],
		entries[len(entries)/2],
		entries[len(entries)-1],
		len(entries),
		sourceFingerprint)

	fpPath := filepath.Join(cacheDir, ".order-fp")
	existing, err := os.ReadFile(fpPath)
	if err == nil && string(existing) == fingerprint {
		return
	}

	entriesOnDisk, err := os.ReadDir(cacheDir)
	if err != nil {
		_ = os.MkdirAll(cacheDir, 0755)
		_ = os.WriteFile(fpPath, []byte(fingerprint), 0644)
		return
	}

	for _, e := range entriesOnDisk {
		if e.Name() == "reader" {
			// Retire older source versions without removing the current version,
			// which another request may already be publishing or serving.
			if currentReaderDir != "" {
				versions, _ := os.ReadDir(filepath.Join(cacheDir, "reader"))
				for _, version := range versions {
					oldDir := filepath.Join(cacheDir, "reader", version.Name())
					if oldDir != currentReaderDir {
						_ = os.RemoveAll(oldDir)
					}
				}
			}
			continue
		}
		if e.Name() == ".order-fp" {
			continue
		}
		_ = os.RemoveAll(filepath.Join(cacheDir, e.Name()))
	}

	_ = os.MkdirAll(cacheDir, 0755)
	_ = os.WriteFile(fpPath, []byte(fingerprint), 0644)

	log.Printf("[cache] Invalidated page image cache for %s (order changed)", comicID)
}
