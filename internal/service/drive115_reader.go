package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/drive115"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

const driveCacheBytes = 4 << 30
const driveImageLimit = 64 << 20

var errDriveCoverPending = errors.New("115 封面尚未缓存")
var errDriveRead = errors.New("未能读取 115 文件，请检查网盘授权、文件和 NAS 缓存空间")
var errDriveMissing = errors.New("115 文件已移动或暂时不可用，请管理员手动同步书库")

type driveBlob interface {
	io.ReaderAt
	io.Closer
	LocalPath() (string, error)
}

func driveArchiveLayout(raw string) archiveLayout {
	var layout archiveLayout
	if raw != "" && json.Unmarshal([]byte(raw), &layout) != nil {
		return archiveLayout{}
	}
	return layout
}

func (s *Drive115Service) file(id string) (store.Drive115File, error) {
	f, err := store.GetDrive115File(id)
	if err != nil || !f.Available || !store.IsDrive115Library(f.LibraryID) || !store.IsDrive115Comic(f.ComicID) {
		return f, errDriveMissing
	}
	if a, ok := s.Client.Account(); !ok || a.ID != f.Account {
		return f, errDriveUnbound
	}
	return f, nil
}

func (s *Drive115Service) open(ctx context.Context, f store.Drive115File, obj store.Drive115Object) (driveBlob, error) {
	id := sha256.Sum256([]byte(f.Account + ":" + f.LibraryID + ":" + obj.ID + ":" + f.Revision))
	spec := drive115.FileSpec{
		Key:        fmt.Sprintf("%x%s", id, strings.ToLower(path.Ext(obj.Name))),
		PageRanges: isZipLike(obj.Name),
		Size:       obj.Size, SHA1: obj.SHA1,
		URL: func(ctx context.Context) (string, error) {
			info, err := s.Client.Download(ctx, f.Account, obj.ID, obj.PickCode)
			if err != nil {
				return "", err
			}
			if info.Size != obj.Size || obj.SHA1 != "" && !strings.EqualFold(obj.SHA1, info.SHA1) {
				return "", errDriveMissing
			}
			return info.URL, nil
		},
	}
	if s.openBlob != nil {
		return s.openBlob(ctx, spec)
	}
	s.mu.Lock()
	if s.Cache == nil {
		s.Cache = drive115.NewCache(config.DataDir(), driveCacheBytes)
	}
	cache := s.Cache
	s.mu.Unlock()
	b, err := cache.Open(ctx, spec)
	if err != nil {
		return nil, errDriveRead
	}
	return b, nil
}

func (s *Drive115Service) ReadOriginal(ctx context.Context, id string, pdfOnly bool, serve func(*os.File, string)) error {
	f, err := s.file(id)
	if err != nil {
		return err
	}
	if len(f.Images) != 0 || pdfOnly && !isPDF(f.Name) {
		return errDriveRead
	}
	blob, err := s.open(ctx, f, f.Drive115Object)
	if err != nil {
		return err
	}
	defer blob.Close()
	fp, err := blob.LocalPath()
	if err != nil {
		return errDriveRead
	}
	file, err := os.Open(fp)
	if err != nil {
		return errDriveRead
	}
	defer file.Close()
	serve(file, path.Base(f.Name))
	return nil
}

func driveReader(b driveBlob) (archive.Reader, error) {
	fp, err := b.LocalPath()
	if err != nil {
		return nil, errDriveRead
	}
	return archive.NewReader(fp)
}

func (s *Drive115Service) index(ctx context.Context, f store.Drive115File) ([]string, error) {
	b, err := s.open(ctx, f, f.Drive115Object)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	if isPDF(f.Name) {
		fp, err := b.LocalPath()
		if err != nil {
			return nil, errDriveRead
		}
		return comicPDFPages(fp)
	}
	var r archive.Reader
	if isZipLike(f.Name) {
		dir, err := s.zips.borrow(f, b)
		if err != nil {
			return nil, err
		}
		defer s.zips.release(dir)
		r = dir.reader
	} else {
		r, err = driveReader(b)
		if err != nil {
			return nil, errDriveRead
		}
		defer r.Close()
	}
	entries := archive.GetImageEntries(r)
	if len(entries) == 0 || len(entries) > 100000 {
		return nil, errors.New("该压缩包没有可读取的漫画图片，或页数过多")
	}
	return entries, nil
}

const driveIndexVersion = 2

func correctedDriveLayout(f store.Drive115File, entries []string) archiveLayout {
	layout := archiveLayout{TotalPages: len(entries)}
	if !isPDF(f.Name) {
		layout = layoutFromImages(entries)
	}
	layout.IndexVersion = driveIndexVersion
	previous := driveArchiveLayout(f.Layout)
	if len(previous.Units) == 0 || previous.TotalPages != layout.TotalPages {
		return layout
	}
	// Keep chapter overrides and cursors only for the exact same physical span.
	byStart := make(map[int]archiveUnit, len(previous.Units))
	for _, old := range previous.Units {
		byStart[old.StartPage] = old
	}
	for i := range layout.Units {
		ch := &layout.Units[i]
		if old, ok := byStart[ch.StartPage]; ok && old.PageCount == ch.PageCount &&
			(old.PriorPath != "" || strings.Contains(old.Path, "\ufffd")) {
			ch.PriorPath = firstNonEmpty(old.PriorPath, old.Path)
			ch.PriorLabel = firstNonEmpty(old.PriorLabel, old.DisplayLabel)
		}
	}
	return layout
}

func (s *Drive115Service) saveDriveIndex(f *store.Drive115File, entries []string, rebuild bool) (bool, error) {
	layout := correctedDriveLayout(*f, entries)
	data, err := json.Marshal(layout)
	if err != nil {
		return false, errDriveRead
	}
	s.publish.Lock()
	defer s.publish.Unlock()
	hasChapters := len(layout.Units) > 0 || len(driveArchiveLayout(f.Layout).Units) > 0
	if err := store.SaveDrive115Layout(*f, string(data), entries, hasChapters); err != nil {
		return false, errDriveRead
	}
	f.Layout = string(data)
	InvalidateContentFileCaches(f.ComicID, "")
	if rebuild && hasChapters {
		if err := PersistDetectedWorksForLibraries([]string{f.LibraryID}); err != nil {
			return true, errDriveRead
		}
	}
	return hasChapters, nil
}

func needsDriveNameRepair(f store.Drive115File, entries []string) bool {
	if !isZipLike(f.Name) || driveArchiveLayout(f.Layout).IndexVersion >= driveIndexVersion {
		return false
	}
	for _, name := range entries {
		if strings.ContainsRune(name, '\ufffd') {
			return true
		}
	}
	return false
}

func (s *Drive115Service) pageNames(ctx context.Context, f store.Drive115File) ([]string, error) {
	return s.readerPageNames(ctx, f, true)
}

// Speculative reads may consume an existing index, never create or repair one.
func (s *Drive115Service) readerPageNames(ctx context.Context, f store.Drive115File, allowIndex bool) ([]string, error) {
	if len(f.Images) > 0 {
		entries := make([]string, len(f.Images))
		for i, obj := range f.Images {
			entries[i] = obj.Name
		}
		return entries, nil
	}
	key := pageListCacheKey(f.ComicID, f.Revision)
	if cached := cachedPageList(key, false); cached != nil {
		return cached.entries, nil
	}
	entries, err := store.Drive115Pages(f)
	if err != nil {
		return nil, errDriveRead
	}
	if len(entries) == 0 || needsDriveNameRepair(f, entries) {
		if !allowIndex {
			return nil, errDriveRead
		}
		entries, err = s.index(ctx, f)
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if _, err = s.saveDriveIndex(&f, entries, true); err != nil {
			return nil, err
		}
	}
	entry := &pageListCacheEntry{entries: entries, isPdf: isPDF(f.Name), coverPage: archive.ComicCoverPage(entries), ts: time.Now()}
	pageListCacheMu.Lock()
	pageListCache[key] = entry
	pageListCacheMu.Unlock()
	return entries, nil
}

// A speculative next chapter must not open or reindex a cold archive.
func (s *Drive115Service) IndexedPages(ctx context.Context, id string) *PagesResult {
	f, err := s.file(id)
	if err != nil || s.downloadsPaused() || len(f.Images) == 0 && !isZipLike(f.Name) {
		return nil
	}
	entries, err := s.readerPageNames(ctx, f, false)
	if err != nil || len(entries) == 0 {
		return nil
	}
	return &PagesResult{Entries: entries}
}

func (s *Drive115Service) pages(ctx context.Context, id string) (*PagesResult, error) {
	f, err := s.file(id)
	if err != nil {
		return nil, err
	}
	entries, err := s.pageNames(ctx, f)
	if err != nil {
		return nil, err
	}
	return &PagesResult{Entries: entries, IsPdf: isPDF(f.Name)}, nil
}

func (s *Drive115Service) readPage(ctx context.Context, f store.Drive115File, page int, name string) ([]byte, string, error) {
	obj := f.Drive115Object
	if len(f.Images) > 0 {
		obj = f.Images[page]
		if obj.Size > driveImageLimit {
			return nil, "", errDriveRead
		}
	}
	b, err := s.open(ctx, f, obj)
	if err != nil {
		return nil, "", err
	}
	defer b.Close()
	ext := strings.ToLower(path.Ext(name))
	var data []byte
	switch {
	case len(f.Images) > 0:
		data = make([]byte, obj.Size)
		_, err = b.ReadAt(data, 0)
	case isPDF(f.Name):
		fp, pathErr := b.LocalPath()
		if pathErr != nil {
			return nil, "", errDriveRead
		}
		data, ext, err = renderComicPDFPage(fp, page)
	case isZipLike(f.Name):
		dir, openErr := s.zips.borrow(f, b)
		if openErr != nil {
			return nil, "", openErr
		}
		defer s.zips.release(dir)
		data, err = dir.reader.ExtractEntry(name)
	default:
		r, openErr := driveReader(b)
		if openErr != nil {
			return nil, "", errDriveRead
		}
		defer r.Close()
		data, err = r.ExtractEntry(name)
	}
	if err != nil || len(data) == 0 || len(data) > driveImageLimit || !config.IsImageFile("page"+ext) {
		return nil, "", errDriveRead
	}
	return data, ext, nil
}

func drivePageDirectory(f store.Drive115File) string {
	return filepath.Join(config.GetPagesCacheDir(), f.ComicID, "reader", f.Revision)
}

// CachedPageFile only reads the bound account's current revision, without opening the archive.
func (s *Drive115Service) CachedPageFile(id string, page int) *PageFile {
	f, err := s.file(id)
	if err != nil || page < 0 {
		return nil
	}
	return cachedPageFile(drivePageDirectory(f), page)
}

func (s *Drive115Service) pageFile(ctx context.Context, id string, page int) (file *PageFile, err error) {
	if page < 0 {
		return nil, errors.New("无效页码")
	}
	var f store.Drive115File
	var dir, key string
	var call *pageFileCall
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		f, err = s.file(id)
		if err != nil {
			return nil, err
		}
		dir = drivePageDirectory(f)
		if hit := cachedPageFile(dir, page); hit != nil {
			return hit, nil
		}
		key = pageFileKey(dir, page)
		var owner bool
		call, owner = reservePageFile(key)
		if owner {
			break
		}
		select {
		case <-call.done:
			// An abandoned speculative request must not fail a live reader.
			// Never retry a remote refusal or an ordinary read failure here.
			if call.err == errDriveWarmAborted {
				continue
			}
			return call.file, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	defer func() { finishPageFile(key, call, file, err) }()
	// A previous owner may have published between the lookup and reservation.
	if hit := cachedPageFile(dir, page); hit != nil {
		return hit, nil
	}
	entries, err := s.pageNames(ctx, f)
	if err != nil {
		return nil, err
	}
	if page >= len(entries) {
		return nil, errors.New("页码超出漫画范围")
	}
	select {
	case driveReadSlots <- struct{}{}:
		defer func() { <-driveReadSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	data, ext, err := s.readPage(ctx, f, page, entries[page])
	if err != nil {
		return nil, err
	}
	file, err = writePageFile(dir, page, ext, data)
	if err != nil {
		return nil, errDriveRead
	}
	index := cachedPageList(pageListCacheKey(f.ComicID, f.Revision), false)
	if index != nil && page == index.coverPage || index == nil && page == archive.ComicCoverPage(entries) {
		s.saveCover(f, data)
	}
	return file, nil
}

// Cloud reads cannot occupy the two local extraction slots while waiting for the network.
var driveReadSlots = make(chan struct{}, 2)

func (s *Drive115Service) saveCover(f store.Drive115File, data []byte) {
	name := archive.ThumbnailCacheName(f.ComicID)
	if _, err := archive.StatThumbnail(name); err == nil {
		return
	}
	thumb, _, err := archive.CropBookCover(data)
	if err != nil {
		return
	}
	s.publish.Lock()
	defer s.publish.Unlock()
	if now, err := store.GetDrive115File(f.ComicID); err == nil && now.Revision == f.Revision && now.Available {
		if archive.SaveGeneratedThumbnail(name, thumb) == nil {
			store.NotifyDrive115Cover()
		}
	}
}

func (s *Drive115Service) CacheCover(ctx context.Context, id string) error {
	name := archive.ThumbnailCacheName(id)
	if _, err := archive.StatThumbnail(name); err == nil {
		return nil
	}
	f, err := s.file(id)
	if err != nil {
		return err
	}
	entries, err := s.pageNames(ctx, f)
	if err != nil {
		return err
	}
	file, err := s.pageFile(ctx, id, archive.ComicCoverPage(entries))
	if err != nil {
		return err
	}
	if _, err := archive.StatThumbnail(name); err == nil {
		return nil
	}
	f, err = s.file(id)
	if err != nil || filepath.Dir(file.Path) != drivePageDirectory(f) {
		return errDriveMissing
	}
	if data, err := os.ReadFile(file.Path); err == nil {
		s.saveCover(f, data)
	}
	if _, err := archive.StatThumbnail(name); err != nil {
		return errors.New("无法生成漫画封面")
	}
	return nil
}
