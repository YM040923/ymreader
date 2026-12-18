package service

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// Recently written caches are never treated as orphans: the Work cover writer
// (work_<id>_WxH.webp) and concurrent readers run outside this GC's view.
const orphanCacheMinAge = 24 * time.Hour

func protectedCacheOwner(id string) bool {
	return archive.ProtectedThumbnailOwner(id)
}

// cleanupOrphanContentCaches removes disk caches whose owning Comic row no
// longer exists. It never touches source library files. Group/series cover
// caches are intentionally preserved because they are not keyed by Comic IDs.
func cleanupOrphanContentCaches() {
	ids, err := store.GetAllComicIDs()
	if err != nil {
		log.Printf("[cache-gc] Failed to list content IDs: %v", err)
		return
	}

	valid := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		valid[id] = struct{}{}
	}

	removedThumbnails := cleanupOrphanThumbnails(valid)
	removedPageCaches := cleanupOrphanPageCaches(valid)
	if removedThumbnails > 0 || removedPageCaches > 0 {
		InvalidateAllCaches()
		log.Printf("[cache-gc] Removed orphan caches: thumbnails=%d, pageDirs=%d", removedThumbnails, removedPageCaches)
	}
}

func cleanupOrphanThumbnails(valid map[string]struct{}) int {
	if valid == nil {
		return 0
	}
	removed, _ := archive.RemoveComicThumbnails(func(owner string, info os.FileInfo) bool {
		_, exists := valid[owner]
		return !exists && time.Since(info.ModTime()) >= orphanCacheMinAge
	})
	return removed
}

func thumbnailCacheOwnerID(name string) string {
	return archive.ThumbnailOwner(name)
}

func cleanupOrphanPageCaches(valid map[string]struct{}) int {
	entries, err := os.ReadDir(config.GetPagesCacheDir())
	if err != nil {
		return 0
	}

	removed := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil || time.Since(info.ModTime()) < orphanCacheMinAge {
			continue
		}
		if protectedCacheOwner(entry.Name()) {
			continue
		}
		if _, ok := valid[entry.Name()]; ok {
			continue
		}
		if os.RemoveAll(filepath.Join(config.GetPagesCacheDir(), entry.Name())) == nil {
			removed++
		}
	}
	return removed
}
