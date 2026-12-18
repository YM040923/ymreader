package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

var ErrWorkDeleteScopeExpanded = fmt.Errorf("Selected manual Work spans multiple source directories; confirm expanded file deletion")

type WorkDeleteResult struct {
	DeletedFiles  int
	DeletedCount  int64
	AffectedWorks int
	FileErrors    []string
}

type WorkFileSelection struct {
	ComicID      string `json:"comicId"`
	UnitID       string `json:"unitId"`
	RelativePath string `json:"relativePath"`
}

var ErrFileSelectionChanged = fmt.Errorf("文件清单已变化，或同一压缩包包含多个单元，未执行移除。请刷新作品后重新选择")

func RemoveSelectedWorkFiles(work Work, files []WorkFileSelection, physical, confirmed bool) (WorkDeleteResult, error) {
	var result WorkDeleteResult
	if store.IsDrive115Library(work.LibraryID) {
		return result, fmt.Errorf("%w: %w", ErrFileSelectionChanged, ErrDrive115ReadOnly)
	}
	for _, file := range files {
		if store.IsDrive115Comic(file.ComicID) || store.IsDrive115Root(file.RelativePath) {
			return result, fmt.Errorf("%w: %w", ErrFileSelectionChanged, ErrDrive115ReadOnly)
		}
	}
	if !tryBeginLibraryOperation(work.LibraryID) {
		return result, ErrScanExclusionBusy
	}
	defer endLibraryOperation(work.LibraryID)
	syncMu.Lock()
	if syncInProgress {
		syncMu.Unlock()
		return result, ErrScanExclusionBusy
	}
	syncInProgress = true
	syncMu.Unlock()
	defer func() {
		syncMu.Lock()
		syncInProgress = false
		syncMu.Unlock()
	}()

	units := make(map[string]WorkUnit, len(work.Units))
	for _, unit := range work.Units {
		if _, duplicate := units[unit.ComicID]; duplicate {
			units[unit.ComicID] = WorkUnit{}
		} else {
			units[unit.ComicID] = unit
		}
	}
	selected := make(map[string]bool, len(files))
	var sources []store.ComicSourceIdentity
	var directory string
	for _, file := range files {
		unit := units[file.ComicID]
		if selected[file.ComicID] || file.ComicID == "" || unit.WorkID != work.ID || unit.ID == "" || unit.ID != file.UnitID ||
			unit.InternalPath != "" || unit.StartPage != 0 || file.RelativePath == "" || file.RelativePath != unit.RelativePath ||
			strings.HasSuffix(file.RelativePath, "/") || !filepath.IsLocal(filepath.FromSlash(file.RelativePath)) {
			return result, ErrFileSelectionChanged
		}
		parent := filepath.Dir(filepath.FromSlash(file.RelativePath))
		if physical && !confirmed && directory != "" && parent != directory {
			return result, ErrWorkDeleteScopeExpanded
		}
		directory = parent
		selected[file.ComicID] = true
		sources = append(sources, store.ComicSourceIdentity{ID: file.ComicID, LibraryID: work.LibraryID, RelativePath: file.RelativePath})
	}
	if physical {
		return deleteWorkFiles([]Work{work}, confirmed, selected)
	}
	ids := make([]string, 0, len(sources))
	for _, source := range sources {
		ids = append(ids, source.ID)
	}
	if err := CheckLocalDeleteSources(ids); err != nil {
		if err == ErrDrive115ReadOnly {
			return result, fmt.Errorf("%w: %w", ErrFileSelectionChanged, err)
		}
		return result, ErrFileSelectionChanged
	}
	var empty []string
	if len(selected) == len(units) {
		empty = []string{work.ID}
	}
	var err error
	result.DeletedCount, err = store.RemoveSelectedWorkRecords(sources, empty)
	return result, err
}

// CheckLocalDeleteSources also checks the current rows: Work membership may be cached.
func CheckLocalDeleteSources(ids []string) error {
	_, err := localDeleteStates(ids)
	return err
}

func localDeleteStates(ids []string) (map[string]store.ComicScanState, error) {
	for _, id := range ids {
		if store.IsDrive115Comic(strings.TrimSpace(id)) {
			return nil, ErrDrive115ReadOnly
		}
	}
	states, err := store.GetComicScanStatesByIDs(ids)
	if err != nil {
		return nil, err
	}
	checked := make(map[string]bool)
	for id, state := range states {
		if isDrive115Source(id, state.LibraryID, state.RelativePath) {
			return nil, ErrDrive115ReadOnly
		}
		if state.LibraryID == "" || checked[state.LibraryID] {
			continue
		}
		lib, err := store.GetLibraryByID(state.LibraryID)
		if err != nil {
			return nil, err
		}
		if lib != nil && !store.IsLocalLibrary(*lib) {
			return nil, ErrDrive115ReadOnly
		}
		checked[state.LibraryID] = true
	}
	return states, nil
}

type workFileDeleteTarget struct {
	source store.ComicSourceIdentity
	workID string
	root   string
	path   string
	real   string
	info   os.FileInfo
}

// DeleteWorkFiles plans the entire selection before unlinking anything. A Work
// may have several units in one file, or members in different library roots.
func DeleteWorkFiles(works []Work, confirmed bool) (WorkDeleteResult, error) {
	return deleteWorkFiles(works, confirmed, nil)
}

func deleteWorkFiles(works []Work, confirmed bool, selection map[string]bool) (WorkDeleteResult, error) {
	var result WorkDeleteResult
	// Check the original membership before resolving files: even an offline
	// member must participate in the existing expanded-scope confirmation.
	var comicIDs []string
	for _, work := range works {
		if store.IsDrive115Library(work.LibraryID) {
			return result, ErrDrive115ReadOnly
		}
		for _, id := range PhysicalComicIDs(work) {
			if selection == nil || selection[id] {
				if store.IsDrive115Comic(id) {
					return result, ErrDrive115ReadOnly
				}
				comicIDs = append(comicIDs, id)
			}
		}
	}
	if !confirmed {
		spans, err := ManualWorkDeleteSpansDirectories(comicIDs)
		if err != nil {
			return result, fmt.Errorf("failed to check delete scope")
		}
		if spans {
			return result, ErrWorkDeleteScopeExpanded
		}
	}
	owners, err := LoadLibraryOwnership()
	if err != nil {
		return result, fmt.Errorf("failed to verify library ownership")
	}
	// The catalog can be cached; compare it with the current scan identity
	// as well as the filename used by the reader before deleting any file.
	states, err := localDeleteStates(comicIDs)
	if err != nil {
		return result, err
	}
	seen := make(map[string]bool)
	var targets []workFileDeleteTarget
	for _, work := range works {
		var directory string
		for _, unit := range work.Units {
			if unit.ComicID == "" || seen[unit.ComicID] || selection != nil && !selection[unit.ComicID] {
				continue
			}
			seen[unit.ComicID] = true
			state, ok := states[unit.ComicID]
			if !ok || state.LibraryID != work.LibraryID || state.RelativePath != unit.RelativePath {
				result.FileErrors = append(result.FileErrors, unit.ComicID+": source identity changed")
				continue
			}
			source := store.ComicSourceIdentity{ID: unit.ComicID, LibraryID: state.LibraryID, RelativePath: state.RelativePath}
			target, err := resolveWorkDeleteTarget(owners, source)
			if err == ErrDrive115ReadOnly {
				return result, err
			}
			if err != nil {
				result.FileErrors = append(result.FileErrors, fmt.Sprintf("%s: %v", source.ID, err))
				continue
			}
			// Identical relative directories can be on different mounts.
			if (selection != nil || work.ManualMembership) && !confirmed {
				parent := filepath.Dir(target.path)
				if directory != "" && !sameContentFilePath(directory, parent) {
					return WorkDeleteResult{}, ErrWorkDeleteScopeExpanded
				}
				directory = parent
			}
			target.workID = work.ID
			targets = append(targets, target)
		}
	}

	removed := make([]store.ComicSourceIdentity, 0, len(targets))
	removedByWork := make(map[string]int, len(works))
	cleanup := SourceDirCleanup{owners: owners}
	for _, target := range targets {
		cleanup.remember(target.source.LibraryID, target.root, target.path)
		if err := target.remove(); err != nil {
			result.FileErrors = append(result.FileErrors, fmt.Sprintf("%s: %v", target.source.ID, err))
			continue
		}
		removed = append(removed, target.source)
		removedByWork[target.workID]++
	}
	result.DeletedFiles = len(removed)
	var emptyWorkIDs []string
	for _, work := range works {
		if removedByWork[work.ID] > 0 && removedByWork[work.ID] == len(PhysicalComicIDs(work)) {
			emptyWorkIDs = append(emptyWorkIDs, work.ID)
		}
	}
	result.DeletedCount, err = store.DeleteRemovedWorkComics(removed, emptyWorkIDs)
	if err != nil {
		return result, fmt.Errorf("已删除 %d 个源文件，但数据库清理失败，请刷新后核对记录", result.DeletedFiles)
	}
	result.AffectedWorks = len(removedByWork)
	if len(result.FileErrors) != 0 {
		return result, fmt.Errorf("已删除 %d 本，%d 本源文件未能安全删除，已保留其记录和阅读进度", result.DeletedCount, len(result.FileErrors))
	}
	cleanup.prune()
	return result, nil
}

func resolveWorkDeleteTarget(owners *LibraryOwnership, source store.ComicSourceIdentity) (workFileDeleteTarget, error) {
	var target workFileDeleteTarget
	rel := filepath.FromSlash(source.RelativePath)
	if source.LibraryID == "" || !filepath.IsLocal(rel) || rel == "." ||
		filepath.ToSlash(filepath.Clean(rel)) != source.RelativePath || strings.Contains(rel, "\x00") {
		return target, fmt.Errorf("invalid or non-file library path")
	}
	if shared, err := store.ComicRelativePathExists(source.LibraryID, source.RelativePath, source.ID); err != nil || shared {
		return target, fmt.Errorf("cannot establish exclusive ownership of the source")
	}
	file, err := GlobalFileResolver.ResolveContentPath(source.ID)
	if err == ErrDrive115ReadOnly {
		return target, err
	}
	if err != nil || file.ContentID != source.ID || file.LibraryID != source.LibraryID ||
		file.RelativePath != source.RelativePath || file.IsFolder || !filepath.IsAbs(file.AbsolutePath) {
		return target, fmt.Errorf("source unavailable or inconsistent with Work")
	}

	// The read resolver takes the first match. For deletion we must rule out
	// a second copy, an offline mount and a path owned by a nested library.
	for _, root := range owners.claims {
		if root.LibraryID != source.LibraryID {
			continue
		}
		dir, err := os.Stat(root.RootPath)
		if err != nil || !dir.IsDir() || !filepath.IsAbs(root.RootPath) {
			return target, fmt.Errorf("library root unavailable")
		}
		candidate := filepath.Join(root.RootPath, rel)
		info, err := os.Lstat(candidate)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || target.path != "" ||
			!sameContentFilePath(root.RootPath, file.RootPath) || !sameContentFilePath(candidate, file.AbsolutePath) {
			return target, fmt.Errorf("ambiguous or non-regular source file")
		}
		real, err := filepath.EvalSymlinks(candidate)
		if err != nil || !sameContentFilePath(real, filepath.Join(root.Canonical, rel)) ||
			!owners.isCanonicalPathOwnedBy(source.LibraryID, real) {
			return target, fmt.Errorf("source path outside its library or redirected by a link")
		}
		target = workFileDeleteTarget{source: source, root: root.RootPath, path: candidate, real: real, info: info}
	}
	if target.path == "" {
		return target, fmt.Errorf("source not found in assigned library")
	}
	return target, nil
}

func (target workFileDeleteTarget) remove() error {
	InvalidateContentFileCaches(target.source.ID, target.path)
	real, err := filepath.EvalSymlinks(target.path)
	if err != nil || !sameContentFilePath(real, target.real) {
		return fmt.Errorf("source path changed or unavailable")
	}
	info, err := os.Lstat(target.real)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, target.info) {
		return fmt.Errorf("source changed or unavailable")
	}
	// Unlike RemoveContentFile, never recurse, chmod, or count ENOENT as a
	// successful unlink: a NAS mount can disappear after resolution.
	if err := os.Remove(target.real); err != nil {
		return fmt.Errorf("failed to remove source file")
	}
	return nil
}
