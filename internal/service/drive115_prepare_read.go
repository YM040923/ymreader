package service

import (
	"context"
	"errors"
	"os"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// A lease belongs to one continuous turn of one revision. Only the producer
// touches it; local encoders receive bytes, never a reader or a read slot.
type drivePrepareRead struct {
	*Drive115Service
	ctx  context.Context
	file store.Drive115File
	blob driveBlob
	dir  *driveZipDirectory
}

func (p *drivePrepareRead) close() {
	if p.dir != nil {
		p.zips.release(p.dir)
	}
	if p.blob != nil {
		p.blob.Close()
	}
}

func (p *drivePrepareRead) remote(read func() error) error {
	select {
	case driveReadSlots <- struct{}{}:
		defer func() { <-driveReadSlots }()
	case <-p.ctx.Done():
		return p.ctx.Err()
	}
	if err := p.checkPrepare(p.ctx); err != nil {
		return err
	}
	if a, ok := p.Client.Account(); !ok || a.ID != p.file.Account {
		return errDriveUnbound
	}
	return read()
}

func (p *drivePrepareRead) openZip() error {
	if p.dir != nil {
		return nil
	}
	b, err := p.open(p.ctx, p.file, p.file.Drive115Object)
	if err != nil {
		return err
	}
	p.blob = b
	p.dir, err = p.zips.borrow(p.file, b)
	if err != nil {
		return errDriveRead
	}
	return nil
}

func (p *drivePrepareRead) index() ([]string, error) {
	var entries []string
	err := p.remote(func() error {
		if isZipLike(p.file.Name) {
			return p.openZip()
		}
		var err error
		entries, err = p.Drive115Service.index(p.ctx, p.file)
		return err
	})
	if err != nil {
		return nil, err
	}
	if p.dir != nil {
		entries = archive.GetImageEntries(p.dir.reader)
		if len(entries) == 0 || len(entries) > 100000 {
			return nil, errors.New("该压缩包没有可读取的漫画图片，或页数过多")
		}
	}
	return entries, nil
}

func (p *drivePrepareRead) page(entries []string, page int) ([]byte, error) {
	if page < 0 || page >= len(entries) {
		return nil, errDriveRead
	}
	if err := p.checkPrepare(p.ctx); err != nil {
		return nil, err
	}
	f := p.file
	if hit := cachedPageFile(drivePageDirectory(f), page); hit != nil && hit.Size <= driveImageLimit {
		if data, err := os.ReadFile(hit.Path); err == nil && len(data) > 0 && len(data) <= driveImageLimit {
			return data, nil
		}
	}
	var data []byte
	err := p.remote(func() error {
		var err error
		if len(f.Images) != 0 || !isZipLike(f.Name) {
			data, _, err = p.readPage(p.ctx, f, page, entries[page])
		} else {
			if err = p.openZip(); err != nil {
				return err
			}
			data, err = p.dir.reader.ExtractEntry(entries[page])
		}
		return err
	})
	return data, err
}

func (p *drivePrepareRead) pdfCover() error {
	var path string
	err := p.remote(func() error {
		var err error
		p.blob, err = p.open(p.ctx, p.file, p.file.Drive115Object)
		if err != nil {
			return err
		}
		path, err = p.blob.LocalPath()
		return err
	})
	if err != nil {
		return err
	}
	if err := p.checkPrepare(p.ctx); err != nil {
		return err
	}
	if _, _, _, err := archive.GenerateThumbnail(path, p.file.ComicID); err != nil || !hasDriveCover(p.file.ComicID) {
		return errDriveRead
	}
	return nil
}
