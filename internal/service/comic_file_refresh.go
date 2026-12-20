package service

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type FileRefreshResult struct {
	PageCount     int   `json:"pageCount"`
	PrevPageCount int   `json:"prevPageCount"`
	FileSize      int64 `json:"fileSize"`
	Changed       bool  `json:"changed"`
}

func sourcePageCount(id, path, kind string) (int, error) {
	if archive.DetectType(path) == archive.TypeTxt {
		pages, configured, err := GetConfiguredTxtPages(id)
		if err != nil {
			return 0, err
		}
		if configured {
			return len(pages.Entries), nil
		}
	}
	return GetArchivePageCount(path, kind == "comic")
}

func RefreshComicFile(id string) (FileRefreshResult, error) {
	return refreshComicFile(id, "")
}

func refreshComicFile(id, eventPath string) (FileRefreshResult, error) {
	var result FileRefreshResult
	if store.IsDrive115Comic(id) || store.IsDrive115Root(eventPath) {
		return result, ErrDrive115ReadOnly
	}
	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil {
		return result, fmt.Errorf("cannot load comic %s", id)
	}
	if isDrive115Source(comic.ID, comic.LibraryID, comic.Filename) || store.IsDrive115Root(comic.RelativePath) {
		return result, ErrDrive115ReadOnly
	}
	file, err := GlobalFileResolver.ResolveContentPath(id)
	if err != nil {
		return result, err
	}
	path := file.AbsolutePath
	if eventPath != "" && !sameContentFilePath(path, eventPath) {
		return result, fmt.Errorf("source for %s changed", id)
	}
	before, err := os.Stat(path)
	if err != nil {
		return result, err
	}
	InvalidateContentFileCaches(id, path)
	InvalidateConfiguredTxtCache(id)
	archiveProbeCache.Lock()
	delete(archiveProbeCache.items, path)
	archiveProbeCache.Unlock()
	count, err := sourcePageCount(id, path, comic.ComicType)
	if err != nil {
		return result, err
	}
	if count <= 0 {
		return result, fmt.Errorf("no readable pages for %s", id)
	}
	size := before.Size()
	if before.IsDir() {
		size = calcDirSize(path)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return result, fmt.Errorf("file changed while reading %s", id)
	}
	changed := count != comic.PageCount || size != comic.FileSize
	stamp := store.FileStamp{Modified: after.ModTime().UnixNano(), Root: filepath.Clean(file.RootPath)}
	if !after.IsDir() {
		stamps, err := store.ComicScanStamps([]string{id})
		if err != nil {
			return result, err
		}
		if prev, ok := stamps[id]; ok && prev != stamp {
			changed = true
		}
	}
	if err := store.UpdateScannedFile(id, size, count, changed || eventPath != ""); err != nil {
		return result, err
	}
	if !after.IsDir() {
		if err := store.SaveComicScanStamps(map[string]store.FileStamp{id: stamp}); err != nil {
			return result, err
		}
	}
	return FileRefreshResult{PageCount: count, PrevPageCount: comic.PageCount, FileSize: size, Changed: changed}, nil
}

func SyncParsedFileStats(comic *store.ComicListItem, count int) {
	if count <= 0 || comic == nil || isDrive115Source(comic.ID, comic.LibraryID, comic.Filename) {
		return
	}
	path, _, err := FindComicFilePath(comic.ID)
	if err != nil {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	size := info.Size()
	if info.IsDir() {
		if count == comic.PageCount {
			return
		}
		size = calcDirSize(path)
	}
	if count == comic.PageCount && size == comic.FileSize {
		return
	}
	if err := store.UpdateScannedFile(comic.ID, size, count, size != comic.FileSize); err != nil {
		log.Printf("[pages] update %s: %v", comic.ID, err)
	}
}

func refreshResizedFiles(sizes map[string]int64) (int, error) {
	updated := 0
	var pending map[string]int64
	for id, size := range sizes {
		result, err := RefreshComicFile(id)
		if err == ErrDrive115ReadOnly {
			continue
		}
		if err != nil {
			log.Printf("[scan] deferred refresh %s: %v", id, err)
			if pending == nil {
				pending = make(map[string]int64)
			}
			pending[id] = size
		} else if result.Changed {
			updated++
		}
	}
	return updated, store.BulkRefreshChangedComicFiles(pending)
}

func refreshWrittenFile(path string) error {
	ownership, err := LoadLibraryOwnership()
	if err != nil {
		return err
	}
	owner, relative, ok := ownership.RelativePathForOwner(path)
	if !ok {
		return nil
	}
	matcher, err := currentScanExclusion()
	if err != nil || matcher.Matches(relative) {
		return err
	}
	lib, err := store.GetLibraryByID(owner.LibraryID)
	if err != nil || lib == nil || !lib.Enabled || !lib.ScanEnabled {
		return err
	}
	if config.IsImageFile(relative) {
		for dir := filepath.Dir(relative); dir != "."; dir = filepath.Dir(dir) {
			folder := filepath.ToSlash(dir) + "/"
			id := store.PathToID(owner.LibraryID, folder)
			comic, err := store.GetComicByID(id)
			if err != nil {
				return err
			}
			if comic != nil && comic.LibraryID == owner.LibraryID && comic.RelativePath == folder {
				_, err = refreshComicFile(id, filepath.Join(owner.RootPath, folder))
				return err
			}
		}
		return nil
	}
	id := store.PathToID(owner.LibraryID, relative)
	comic, err := store.GetComicByID(id)
	if err != nil || comic == nil || comic.LibraryID != owner.LibraryID || comic.RelativePath != relative {
		return err
	}
	_, err = refreshComicFile(id, filepath.Join(owner.RootPath, relative))
	return err
}

type fileRefreshQueue struct {
	mu      sync.Mutex
	timers  map[string]*time.Timer
	workers chan struct{}
}

func newFileRefreshQueue() *fileRefreshQueue {
	return &fileRefreshQueue{timers: make(map[string]*time.Timer), workers: make(chan struct{}, 2)}
}

func (q *fileRefreshQueue) schedule(path string, delay time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if old := q.timers[path]; old != nil {
		old.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		q.workers <- struct{}{}
		defer func() { <-q.workers }()
		q.mu.Lock()
		if q.timers[path] != timer {
			q.mu.Unlock()
			return
		}
		delete(q.timers, path)
		q.mu.Unlock()
		if err := refreshWrittenFile(path); err != nil {
			log.Printf("[fsnotify] refresh %s: %v", path, err)
		}
	})
	q.timers[path] = timer
}

func (q *fileRefreshQueue) stop() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, timer := range q.timers {
		timer.Stop()
	}
	clear(q.timers)
}
