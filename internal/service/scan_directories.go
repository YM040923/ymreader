package service

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

const directoryAuditInterval = 6 * time.Hour

var directoryEvents struct {
	sync.Mutex
	paths map[string]bool
}

func noteDirectoryEvent(path string) {
	directoryEvents.Lock()
	defer directoryEvents.Unlock()
	if directoryEvents.paths == nil {
		directoryEvents.paths = make(map[string]bool)
	}
	directoryEvents.paths[filepath.Dir(path)] = true
}

func takeDirectoryEvents() map[string]bool {
	directoryEvents.Lock()
	defer directoryEvents.Unlock()
	paths := directoryEvents.paths
	directoryEvents.paths = nil
	return paths
}

type libraryScan struct {
	key, pattern string
	mounts       []*directoryScan
	skipped      map[string]bool
}

type directoryScan struct {
	root     string
	previous map[string]store.ScanLeaf
	leaves   map[string]store.ScanLeaf
	skipped  map[string]bool
	dirty    map[string]bool
	mtimes   map[string]time.Time
	now      time.Time
	files    []diskFile
}

func newLibraryScan(id string, roots []string, pattern string, dirty map[string]bool, mtimes map[string]time.Time) *libraryScan {
	// Reordering roots can switch the selected physical file without changing any directory time.
	paths := make([]string, 0, len(roots)*2)
	for _, root := range roots {
		paths = append(paths, filepath.Clean(root), canonicalPath(root))
	}
	s := &libraryScan{key: fmt.Sprintf("v2:%q", paths), pattern: pattern, skipped: make(map[string]bool)}
	var previous store.ScanRoots
	if dirty != nil {
		if snapshot, err := store.LoadScanDirectories(id, s.key, pattern); err != nil {
			log.Printf("[scan] ignoring unreadable directory snapshot: %v", err)
		} else {
			previous = snapshot
		}
	}
	now := time.Now()
	for _, path := range roots {
		root := filepath.Clean(path)
		s.mounts = append(s.mounts, &directoryScan{
			root: root, previous: previous[root], now: now, mtimes: mtimes, dirty: dirty,
			leaves: make(map[string]store.ScanLeaf), skipped: make(map[string]bool),
		})
	}
	return s
}

func (s *directoryScan) reuseLeaf(dir, rel string, info os.FileInfo) bool {
	leaf, ok := s.previous[rel]
	if !ok || rel == "" || s.dirty[dir] || leaf.Modified != info.ModTime().UnixNano() ||
		leaf.Checked > s.now.Unix() || s.now.Sub(time.Unix(leaf.Checked, 0)) >= directoryAuditInterval ||
		!filepath.IsLocal(leaf.Sample) || filepath.Base(leaf.Sample) != leaf.Sample || leaf.Sample == "." {
		return false
	}
	sample, err := os.Lstat(filepath.Join(dir, leaf.Sample))
	if err != nil || !sample.Mode().IsRegular() {
		return false
	}
	s.skipped[rel] = true
	s.leaves[rel] = leaf
	return true
}

// A changed or vanished leaf can shadow a file in an otherwise unchanged sibling mount.
func (s *libraryScan) collect(id string, folders bool, owners *LibraryOwnership, matcher *ScanExclusionMatcher) ([]diskFile, bool) {
	complete := true
	var files []diskFile
	for _, mount := range s.mounts {
		for rel := range mount.skipped {
			recheck := false
			for _, other := range s.mounts {
				if other == mount || other.skipped[rel] {
					continue
				}
				_, wasLeaf := other.previous[rel]
				_, visited := other.mtimes[filepath.Join(other.root, rel)]
				if wasLeaf || visited {
					recheck = true
					break
				}
			}
			if !recheck {
				s.skipped[rel] = true
				continue
			}
			delete(mount.skipped, rel)
			delete(mount.previous, rel)
			delete(mount.leaves, rel)
			more, ok := scanTreeFrom(id, mount.root, rel, folders, owners, matcher, mount)
			if !ok || len(more) == 0 {
				complete = false
			}
			mount.files = append(mount.files, more...)
		}
		files = append(files, mount.files...)
		mount.files = nil
	}
	if len(s.mounts) > 1 {
		files = firstMountedFiles(files)
	}
	return files, complete
}

func firstMountedFiles(files []diskFile) []diskFile {
	seen := make(map[string]bool, len(files))
	out := files[:0]
	for _, f := range files {
		if !seen[f.ID] {
			seen[f.ID] = true
			out = append(out, f)
		}
	}
	return out
}

func (s *libraryScan) keepExisting(rel string) bool {
	if s == nil || len(s.skipped) == 0 {
		return false
	}
	for dir := strings.TrimSuffix(filepath.FromSlash(rel), string(filepath.Separator)); ; {
		if s.skipped[dir] {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func (s *libraryScan) finish(libraryID string, complete bool) {
	leaves := make(store.ScanRoots, len(s.mounts))
	// An incomplete scan may have switched to a fallback copy. Never reuse that snapshot.
	if complete {
		for _, mount := range s.mounts {
			if len(mount.leaves) > 0 {
				leaves[mount.root] = mount.leaves
			}
		}
	}
	if err := store.SaveScanDirectories(libraryID, s.key, s.pattern, leaves); err != nil {
		log.Printf("[scan] cannot store directory snapshot: %v", err)
	}
}
