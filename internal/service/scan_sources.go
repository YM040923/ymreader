package service

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func watchMountedRoots(watcher *fsnotify.Watcher, roots []string, mounted map[string]os.FileInfo, matcher *ScanExclusionMatcher) bool {
	restored := false
	for _, root := range roots {
		if store.IsDrive115Root(root) {
			continue
		}
		info, err := os.Stat(root)
		previous := mounted[root]
		if err != nil || !info.IsDir() {
			if previous != nil {
				delete(mounted, root)
				_ = watcher.Remove(root)
			}
			continue
		}
		if previous != nil && os.SameFile(previous, info) {
			continue
		}
		if previous != nil {
			_ = watcher.Remove(root)
		}
		watchDirectoriesRecursive(watcher, root, root, matcher)
		if os.SameFile(info, info) {
			mounted[root] = info
		}
		restored = true
	}
	return restored
}

var manualRoots sync.Map

func manualRootComplete(libraryID, root string, info os.FileInfo, roots, files int) bool {
	if roots != 1 {
		return files > 0
	}
	key := libraryID + "\x00" + filepath.Clean(root)
	if info == nil {
		manualRoots.Delete(key)
		return false
	}
	if files > 0 {
		// On Windows SameFile may need to open the original directory to obtain its ID.
		if os.SameFile(info, info) {
			manualRoots.Store(key, info)
		}
		return true
	}
	previous, ok := manualRoots.Load(key)
	return ok && os.SameFile(previous.(os.FileInfo), info)
}

func availableCleanupRoots() (map[string][]string, error) {
	libs, err := store.GetAllLibraries()
	if err != nil {
		return nil, err
	}
	available := make(map[string][]string)
	for _, lib := range libs {
		if store.IsDrive115Library(lib.ID) {
			continue
		}
		if !store.IsLocalLibrary(lib) {
			// Distinguish a malformed local library from an offline mount, whose
			// missing grace period needs to be reset.
			available[lib.ID] = nil
			continue
		}
		if !lib.Enabled || !lib.ScanEnabled {
			continue
		}
		ready := len(lib.RootPaths) > 0
		for _, root := range lib.RootPaths {
			dir, err := os.Open(root)
			if err != nil {
				ready = false
				break
			}
			_, err = dir.ReadDir(1)
			dir.Close()
			if err != nil {
				ready = false
				break
			}
		}
		if ready {
			available[lib.ID] = lib.RootPaths
		}
	}
	return available, nil
}

func definitelyMissing(roots []string, filename string) bool {
	if len(roots) == 0 || store.IsDrive115Root(filename) || !filepath.IsLocal(filename) {
		return false
	}
	for _, root := range roots {
		if store.IsDrive115Root(root) {
			return false
		}
		if _, err := os.Stat(filepath.Join(root, filename)); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

// Apply the batch limit after filtering: an unchanging queue of remote rows
// with no MD5/page count must not starve local books on every background tick.
type localScanJob struct {
	ID, Filename string
}

func pendingLocalScanJobs(hash bool, limit int) ([]localScanJob, error) {
	query := `SELECT id, filename, COALESCE(libraryId, '') FROM Comic WHERE pageCount IN (0, -1)`
	if hash {
		query = `SELECT id, filename, COALESCE(libraryId, '') FROM Comic WHERE md5Hash = ''`
	}
	rows, err := store.DB().Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []localScanJob
	for len(jobs) < limit && rows.Next() {
		var job localScanJob
		var libraryID string
		if err := rows.Scan(&job.ID, &job.Filename, &libraryID); err != nil {
			return nil, err
		}
		if !isDrive115Source(job.ID, libraryID, job.Filename) {
			jobs = append(jobs, job)
		}
	}
	return jobs, rows.Err()
}

func refreshScanFiles(files []diskFile, resized map[string]int64) ([]string, int, error) {
	ids := make([]string, 0, len(files))
	for _, f := range files {
		if f.Modified != 0 {
			ids = append(ids, f.ID)
		}
	}
	stamps, err := store.ComicScanStamps(ids)
	if err != nil {
		return nil, 0, err
	}
	var replaced []string
	baseline := map[string]store.FileStamp{}
	for _, f := range files {
		if f.Modified == 0 || stamps == nil {
			continue
		}
		if _, changed := resized[f.ID]; changed {
			continue
		}
		stamp := store.FileStamp{Modified: f.Modified, Root: f.Root}
		if prev, known := stamps[f.ID]; !known {
			baseline[f.ID] = stamp
		} else if prev != stamp {
			resized[f.ID] = f.FileSize
			replaced = append(replaced, f.ID)
		}
	}
	if err := store.SaveComicScanStamps(baseline); err != nil {
		return nil, 0, err
	}
	updated, err := refreshResizedFiles(resized)
	return replaced, updated, err
}

// A directory timestamp does not change when an existing archive is overwritten.
func pollScanFiles() bool {
	changed, _ := scanChangedDirectories()
	return changed
}

func scanChangedDirectories() (bool, map[string]bool) {
	batch, err := store.NextScanStampBatch(512)
	if err != nil {
		return true, nil
	}
	dirty := make(map[string]bool)
	if len(batch) == 0 {
		return false, dirty
	}
	libs, err := store.GetScannableLibraries()
	if err != nil {
		return true, nil
	}
	roots := make(map[string][]string, len(libs))
	for _, lib := range libs {
		roots[lib.ID] = lib.RootPaths
	}
	for _, f := range batch {
		if store.IsDrive115Library(f.LibraryID) || store.IsDrive115Root(f.Root) || store.IsDrive115Root(f.Filename) || !filepath.IsLocal(f.Filename) {
			continue
		}
		paths := roots[f.LibraryID]
		changed := true
		for _, root := range paths {
			info, err := os.Stat(filepath.Join(root, f.Filename))
			if err != nil {
				continue
			}
			changed = info.IsDir() || info.Size() != f.Size || !info.ModTime().Equal(time.Unix(0, f.Modified)) || f.Root != filepath.Clean(root)
			break
		}
		if changed {
			for _, root := range paths {
				dirty[filepath.Dir(filepath.Join(root, f.Filename))] = true
			}
		}
	}
	return len(dirty) != 0, dirty
}
