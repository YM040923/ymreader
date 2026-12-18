package service

import (
	"io"
	"sync"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type driveZipKey struct {
	account, library, object, revision, sha1 string
	size                                     int64
}

// A parsed ZIP points at this adapter, never at a previous request's Blob or context.
type driveZipDirectory struct {
	io.ReaderAt
	key    driveZipKey
	reader archive.Reader
	weight int64
}

type driveZipPool struct {
	mu   sync.Mutex
	idle []*driveZipDirectory
}

func (p *driveZipPool) borrow(f store.Drive115File, b driveBlob) (*driveZipDirectory, error) {
	key := driveZipKey{f.Account, f.LibraryID, f.ID, f.Revision, f.SHA1, f.Size}
	p.mu.Lock()
	for i, dir := range p.idle {
		if dir.key == key {
			p.idle = append(p.idle[:i], p.idle[i+1:]...)
			dir.ReaderAt = b
			p.mu.Unlock()
			return dir, nil
		}
	}
	p.mu.Unlock()
	dir := &driveZipDirectory{key: key, ReaderAt: b}
	r, err := archive.OpenZipAt(dir, f.Size)
	if err != nil {
		return nil, errDriveRead
	}
	dir.reader, dir.weight = r, archive.ZipDirectoryBytes(r)
	return dir, nil
}

func (p *driveZipPool) release(dir *driveZipDirectory) {
	const budget = 48 << 20
	dir.ReaderAt = nil
	if dir.weight <= 0 || dir.weight > budget {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	remaining := budget - dir.weight
	keep := []*driveZipDirectory{dir}
	for _, cached := range p.idle {
		if cached.key != dir.key && cached.weight <= remaining && len(keep) < 6 {
			keep = append(keep, cached)
			remaining -= cached.weight
		}
	}
	p.idle = keep
}
