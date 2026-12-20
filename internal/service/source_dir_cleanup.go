package service

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

// SourceDirCleanup belongs to one physical delete request. Capture only the
// ancestors of its sources, before unlinking; never search a library for empties.
type SourceDirCleanup struct {
	owners   *LibraryOwnership
	chains   map[string]sourceDirChain
	unlinked int
}

type sourceDirChain struct {
	owner LibraryRootClaim
	dirs  []os.FileInfo // immediate parent first, protected root last
}

func NewSourceDirCleanup() *SourceDirCleanup {
	// Failure to establish ownership disables cleanup, not the original delete.
	owners, _ := LoadLibraryOwnership()
	return &SourceDirCleanup{owners: owners}
}

// RemoveResolvedFile retains the legacy folder, missing-file and retry paths.
// RemoveContentFile accepts ENOENT as success, so only a successful direct
// unlink can count towards an all-successful batch for directory cleanup.
func (p *SourceDirCleanup) RemoveResolvedFile(id string, file ResolvedFile) error {
	path := file.AbsolutePath
	rel := filepath.FromSlash(file.RelativePath)
	if p.owners == nil || file.IsFolder || file.ContentID != id || !filepath.IsAbs(file.RootPath) ||
		!filepath.IsLocal(rel) || rel == "." || filepath.Clean(rel) != rel ||
		path != filepath.Join(file.RootPath, rel) || strings.TrimSpace(path) != path {
		return RemoveContentFile(id, path)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return RemoveContentFile(id, path)
	}
	p.remember(file.LibraryID, file.RootPath, path)
	InvalidateContentFileCaches(id, path)
	// A directory substituted for the regular file must not be removed here.
	if err := syscall.Unlink(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		// Never pass a replacement directory to the legacy recursive retry.
		current, statErr := os.Lstat(path)
		if statErr != nil || !current.Mode().IsRegular() || !os.SameFile(info, current) {
			return err
		}
		return RemoveContentFile(id, path)
	}
	p.unlinked++
	return nil
}

// PruneAfterDelete is for the legacy handlers: a successful HTTP response
// alone does not guarantee that every requested database row was removed.
func (p *SourceDirCleanup) PruneAfterDelete(ids []string) {
	if p.unlinked != len(ids) || len(p.chains) == 0 {
		return
	}
	if remaining, err := store.GetComicScanStatesByIDs(ids); err == nil && len(remaining) == 0 {
		p.prune()
	}
}

func (p *SourceDirCleanup) remember(libraryID, root, path string) {
	parent := filepath.Dir(path)
	if _, known := p.chains[parent]; known || libraryID == "" || !filepath.IsAbs(root) {
		return
	}
	// Use the resolver's actual mount, or a deeper root of the same library.
	// Ownership includes disabled libraries and rejects conflicting claims.
	owner, ok := p.owners.ownerForCanonicalPath(parent)
	if !ok || owner.LibraryID != libraryID || !pathWithin(root, owner.Canonical) ||
		!sameContentFilePath(owner.RootPath, owner.Canonical) || sameContentFilePath(parent, owner.Canonical) {
		return
	}
	real, err := filepath.EvalSymlinks(parent)
	if err != nil || !sameContentFilePath(real, parent) {
		return
	}
	chain := sourceDirChain{owner: owner}
	for dir := parent; ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil || info.Mode().Type() != os.ModeDir {
			return
		}
		// Pin the identity now, including on Windows where path-based file
		// information can defer fetching the file ID until SameFile is called.
		actual, err := os.Stat(dir)
		if err != nil || !os.SameFile(info, actual) {
			return
		}
		chain.dirs = append(chain.dirs, info)
		if sameContentFilePath(dir, owner.Canonical) {
			break
		}
		if filepath.Dir(dir) == dir {
			return
		}
	}
	if p.chains == nil {
		p.chains = make(map[string]sourceDirChain)
	}
	p.chains[parent] = chain
}

func (p *SourceDirCleanup) prune() {
	if len(p.chains) == 0 {
		return
	}
	owners, err := LoadLibraryOwnership()
	if err != nil {
		return
	}
	for dir, chain := range p.chains {
		if owner, ok := owners.ownerForCanonicalPath(dir); !ok || owner != chain.owner {
			continue
		}
		for len(chain.dirs) > 1 && unchangedSourceDirs(dir, chain.dirs) {
			// Directory-only rmdir atomically refuses non-empty directories
			// (including hidden entries) and live Unix mount points, even binds.
			if err := syscall.Rmdir(dir); err != nil {
				break
			}
			dir = filepath.Dir(dir)
			chain.dirs = chain.dirs[1:]
		}
	}
}

func unchangedSourceDirs(dir string, before []os.FileInfo) bool {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || !sameContentFilePath(real, dir) {
		return false
	}
	for _, original := range before {
		info, err := os.Lstat(dir)
		if err != nil || info.Mode().Type() != os.ModeDir || !os.SameFile(original, info) {
			return false
		}
		dir = filepath.Dir(dir)
	}
	return true
}
