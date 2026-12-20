package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

const driveBatch = 12

var errDrivePaused = errors.New("115 暂时拒绝请求或已限流，请稍后继续补齐")
var errDriveShelf = errors.New("已缓存部分目录，书架更新失败，请继续补齐")

type drivePrepareQueue struct {
	order   []string
	urgent  []string
	pending map[string]store.Drive115Candidate
}

func (q *drivePrepareQueue) next() store.Drive115Candidate {
	for len(q.urgent)+len(q.order) > 0 {
		list := &q.order
		if len(q.urgent) > 0 {
			list = &q.urgent
		}
		id := (*list)[0]
		*list = (*list)[1:]
		if f, ok := q.pending[id]; ok {
			delete(q.pending, id)
			return f
		}
	}
	return store.Drive115Candidate{}
}

// A visible item may move ahead in an existing queue, never create new work.
func (s *Drive115Service) Prioritize(library string, ids []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[library]
	if j == nil || !j.progress.Running {
		return false
	}
	if q := j.queue; q != nil {
		// Refresh the visible set without leaving old scroll positions in front.
		urgent := make([]string, 0, 64)
		seen := make(map[string]bool)
		for _, batch := range [][]string{ids, q.urgent} {
			for _, id := range batch {
				if _, ok := q.pending[id]; ok && !seen[id] && len(urgent) < 64 {
					urgent = append(urgent, id)
					seen[id] = true
				}
			}
		}
		q.urgent = urgent
	}
	return true
}

func (s *Drive115Service) downloadsPaused() bool {
	s.mu.Lock()
	cache := s.Cache
	s.mu.Unlock()
	return cache != nil && cache.Paused()
}

type driveCopyKey struct {
	name, sha string
	size      int64
}

func copyKey(f store.Drive115Candidate) driveCopyKey {
	return driveCopyKey{f.Name, strings.ToLower(f.SHA1), f.Size}
}

func (k driveCopyKey) valid() bool {
	return len(k.sha) == 40 && strings.Trim(k.sha, "0123456789abcdef") == "" && !strings.HasSuffix(k.name, "/")
}

func hasDriveCover(id string) bool {
	_, err := archive.StatThumbnail(archive.ThumbnailCacheName(id))
	return err == nil
}

func needsDriveChapters(f store.Drive115Candidate) bool {
	if f.Layout == "" {
		return false
	}
	layout := driveArchiveLayout(f.Layout)
	if layout.IndexVersion < driveIndexVersion && (len(layout.Units) > 0 || isZipLike(f.Name) && f.DamagedNames) {
		return true
	}
	for _, ch := range layout.Units {
		if _, err := archive.StatThumbnail(archive.ChapterThumbnailName(f.ID, f.Revision, ch.StartPage)); err != nil {
			return true
		}
	}
	return false
}

// API calls and range GETs are already paced separately; cache hits need no timer.
func (s *Drive115Service) checkPrepare(ctx context.Context) error {
	if s.downloadsPaused() {
		return errDrivePaused
	}
	return ctx.Err()
}

type drivePrepareRun struct {
	*Drive115Service
	ctx     context.Context
	job     *driveJob
	copies  map[driveCopyKey]string
	resume  map[string]int // next chapter of books that yielded their turn
	pending chan error
	flat    *store.Drive115Candidate // only flat covers may finish in the next turn

	library   string
	dirty     bool
	published bool

	// Written by the single encoder, read after joining it.
	lastNotice time.Time
	unreported bool
}

func (r *drivePrepareRun) notice() {
	if time.Since(r.lastNotice) < time.Second {
		r.unreported = true
		return
	}
	store.NotifyDrive115Cover()
	r.lastNotice, r.unreported = time.Now(), false
}

func (r *drivePrepareRun) record(f store.Drive115Candidate, err error) {
	if key := copyKey(f); err == nil && key.valid() && !f.Cover {
		r.copies[key] = f.ID
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.job.progress.Failed++
	} else {
		r.job.progress.Prepared++
	}
}

func prepareInterrupted(err error) bool {
	return errors.Is(err, errDriveUnbound) || errors.Is(err, errDriveMissing) || errors.Is(err, errDrivePaused)
}

// Join before handing off another page. A flat book's last encode can overlap
// the next book's first read, but must finish before it can become a donor.
func (r *drivePrepareRun) join() error {
	if r.pending == nil {
		return nil
	}
	err := <-r.pending
	r.pending = nil
	if r.flat != nil {
		f := r.flat
		r.flat = nil
		if !prepareInterrupted(err) && (err == nil || r.ctx.Err() == nil) {
			r.record(*f, err)
			return nil
		}
	}
	return err
}

// Publish the first usable batch, then coalesce until exit (including stop).
// Individual indexes are durable; a foreground read may already have rebuilt.
func (r *drivePrepareRun) flush(final bool) error {
	if !r.dirty || r.published && !final {
		return nil
	}
	r.dirty, r.published = false, true
	r.publish.Lock()
	defer r.publish.Unlock()
	if err := persistWorkShelves([]string{r.library}, true); err != nil {
		return errDriveShelf
	}
	return nil
}

func (s *Drive115Service) prepare(ctx context.Context, j *driveJob, src store.Drive115Source) {
	r := drivePrepareRun{Drive115Service: s, ctx: ctx, job: j, library: src.LibraryID,
		copies: make(map[driveCopyKey]string), resume: make(map[string]int)}
	var failure string
	var paused bool
	stop := func(err error) bool {
		if errors.Is(err, errDriveShelf) {
			failure = err.Error()
			return true
		}
		if errors.Is(err, errDrivePaused) || s.downloadsPaused() {
			failure, paused = errDrivePaused.Error(), true
		} else if prepareInterrupted(err) {
			failure, paused = "书库、账号或文件已变更，补齐已暂停", true
		}
		return paused || ctx.Err() != nil
	}
	defer func() {
		stop(r.join())
		if r.unreported {
			store.NotifyDrive115Cover()
		}
		if err := r.flush(true); err != nil {
			failure = err.Error()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		j.queue = nil
		j.progress.Running, j.progress.Preparing = false, false
		j.progress.Error, j.progress.Paused = failure, paused || ctx.Err() != nil
	}()
	files, err := store.Drive115Candidates(ctx, src)
	if err != nil {
		if ctx.Err() == nil {
			failure = "未能读取本地书库清单，请继续补齐"
		}
		return
	}
	q := &drivePrepareQueue{pending: make(map[string]store.Drive115Candidate)}
	for _, f := range files {
		if ctx.Err() != nil {
			return
		}
		if f.Indexed && (f.Cover || hasDriveCover(f.ID)) && !needsDriveChapters(f) {
			if key := copyKey(f); key.valid() && !f.Cover {
				r.copies[key] = f.ID
			}
			continue
		}
		q.order = append(q.order, f.ID)
		q.pending[f.ID] = f
	}
	s.mu.Lock()
	j.queue = q
	j.progress.Files, j.progress.PrepareTotal = len(files), len(q.order)
	s.mu.Unlock()
	// Rebuild a deferred chapter index after interruption even if all files are cached.
	pending, err := store.DirtyWorkShelves([]string{src.LibraryID})
	if err != nil {
		failure = "读取书架状态失败，请继续补齐"
		return
	}
	r.dirty = len(pending) > 0
	for len(q.pending) > 0 {
		if stop(nil) {
			return
		}
		s.mu.Lock()
		f := q.next()
		s.mu.Unlock()
		key := copyKey(f)
		if r.flat != nil && key.valid() && key == copyKey(*r.flat) && stop(r.join()) {
			return
		}
		item, cancel := context.WithTimeout(ctx, 10*time.Minute)
		more, err := r.prepareFile(item, &f, r.copies[key])
		cancel()
		if stop(err) {
			return
		}
		if more && err == nil {
			s.mu.Lock()
			q.pending[f.ID] = f
			q.order = append(q.order, f.ID)
			s.mu.Unlock()
		} else if r.flat != &f {
			delete(r.resume, f.ID)
			r.record(f, err)
		}
		if err := r.flush(false); err != nil {
			failure = err.Error()
			return
		}
	}
}

func (r *drivePrepareRun) prepareFile(ctx context.Context, candidate *store.Drive115Candidate, same string) (bool, error) {
	f, err := r.file(candidate.ID)
	if err != nil {
		return false, err
	}
	if f.Revision != candidate.Revision || f.LibraryID != r.library {
		return false, errDriveMissing
	}
	p := drivePrepareRead{Drive115Service: r.Drive115Service, ctx: ctx, file: f}
	defer p.close()
	var donor store.Drive115File
	if same != "" && same != f.ComicID {
		other, e := r.file(same)
		if e == nil && other.LibraryID == f.LibraryID && other.Name == f.Name && other.Size == f.Size && strings.EqualFold(other.SHA1, f.SHA1) {
			donor = other
		}
	}
	var entries []string
	if len(f.Images) == 0 {
		entries, err = store.Drive115Pages(f)
		if err != nil {
			return false, errDriveRead
		}
		repair := needsDriveNameRepair(f, entries)
		if repair {
			entries = nil
		}
		if len(entries) == 0 && donor.ComicID != "" {
			entries, _ = store.Drive115Pages(donor)
		}
		if len(entries) == 0 {
			entries, err = p.index()
			if err != nil {
				return false, err
			}
		}
		if err := r.checkPrepare(ctx); err != nil {
			return false, err
		}
		if !candidate.Indexed || repair || driveArchiveLayout(f.Layout).IndexVersion < driveIndexVersion {
			changed, err := r.saveDriveIndex(&p.file, entries, false)
			r.dirty = r.dirty || changed
			if err != nil {
				return false, err
			}
			candidate.Indexed = true
		}
	} else {
		entries, err = r.pageNames(ctx, f)
		if err != nil {
			return false, err
		}
	}
	if isPDF(f.Name) && !candidate.Cover && !hasDriveCover(f.ComicID) {
		if err := r.join(); err != nil {
			return false, err
		}
		if err := p.pdfCover(); err != nil {
			return false, err
		}
		r.notice()
		return false, nil
	}
	return r.prepareThumbnails(&p, candidate, donor, entries)
}

func (r *drivePrepareRun) prepareThumbnails(p *drivePrepareRead, candidate *store.Drive115Candidate, donor store.Drive115File, entries []string) (more bool, err error) {
	f := p.file
	units := driveArchiveLayout(f.Layout).Units
	coverPage := archive.ComicCoverPage(entries)
	var first []byte
	defer func() {
		if r.flat == candidate {
			return
		}
		if e := r.join(); e != nil && (err == nil || prepareInterrupted(e)) {
			err = e
		}
	}()
	if !candidate.Cover && !hasDriveCover(f.ComicID) {
		var thumb []byte
		if donor.ComicID != "" {
			thumb, _ = archive.ReadThumbnail(archive.ThumbnailCacheName(donor.ComicID))
		}
		if len(thumb) == 0 {
			first, err = p.page(entries, coverPage)
			if err != nil {
				return false, err
			}
		}
		ctx := p.ctx
		if len(units) == 0 {
			ctx = r.ctx // may outlive this turn, never the job
		}
		if err := r.encode(ctx, f, -1, first, thumb); err != nil {
			return false, err
		}
		if len(units) == 0 {
			r.flat = candidate
			return false, nil
		}
	}
	start := r.resume[f.ComicID]
	delete(r.resume, f.ComicID)
	made := 0
	for i := start; i < len(units); i++ {
		if err := r.checkPrepare(p.ctx); err != nil {
			return false, err
		}
		page := units[i].StartPage
		if page < 0 || page >= len(entries) {
			return false, errDriveRead
		}
		// Chapter starts are in page order. Drop a standalone cover as soon
		// as it cannot be shared, rather than pinning it for the whole ZIP.
		if page > coverPage {
			first = nil
		}
		name := archive.ChapterThumbnailName(f.ComicID, f.Revision, page)
		if _, err := archive.StatThumbnail(name); err == nil {
			continue
		}
		if made == driveBatch {
			if err := r.flush(false); err != nil {
				return false, err
			}
			// Yield to visible and not-yet-started books. Otherwise keep the
			// open directory, rechecking the same boundaries as a fresh turn.
			r.mu.Lock()
			q := r.job.queue
			yield := len(q.urgent) > 0 || len(q.pending) > len(r.resume)
			r.mu.Unlock()
			deadline, _ := p.ctx.Deadline()
			if yield || time.Until(deadline) < time.Minute {
				r.resume[f.ComicID] = i
				return true, nil
			}
			if err := r.current(f); err != nil {
				return false, err
			}
			made = 0
		}
		var data, thumb []byte
		if donor.ComicID != "" {
			thumb, _ = archive.ReadThumbnail(archive.ChapterThumbnailName(donor.ComicID, donor.Revision, page))
		}
		if len(thumb) == 0 {
			if page == coverPage && len(first) != 0 {
				data, first = first, nil
			} else {
				data, err = p.page(entries, page)
				if err != nil {
					return false, err
				}
			}
		}
		if err := r.encode(p.ctx, f, page, data, thumb); err != nil {
			return false, err
		}
		made++
	}
	return false, nil
}

func (r *drivePrepareRun) current(f store.Drive115File) error {
	now, err := r.file(f.ComicID)
	if err != nil {
		return err
	}
	if now.Revision != f.Revision || now.LibraryID != f.LibraryID || now.Account != f.Account {
		return errDriveMissing
	}
	return nil
}

// At most one encoder and one following read. No remote work is dispatched
// from the encoder. Chapter names include the revision; book names do not.
func (r *drivePrepareRun) encode(ctx context.Context, f store.Drive115File, page int, data, thumb []byte) error {
	if err := r.join(); err != nil {
		return err
	}
	if err := r.checkPrepare(ctx); err != nil {
		return err
	}
	done := make(chan error, 1)
	r.pending = done
	go func() { done <- r.saveThumbnail(ctx, f, page, data, thumb) }()
	return nil
}

func (r *drivePrepareRun) saveThumbnail(ctx context.Context, f store.Drive115File, page int, data, thumb []byte) error {
	var err error
	if len(thumb) == 0 {
		if page < 0 {
			thumb, _, err = archive.CropBookCover(data)
		} else {
			thumb, err = archive.CropChapterCover(data)
		}
		if err != nil {
			return errDriveRead
		}
	}
	if err := r.checkPrepare(ctx); err != nil {
		return err
	}
	var name string
	if page < 0 {
		r.publish.Lock()
		defer r.publish.Unlock()
		if err := r.current(f); err != nil {
			return err
		}
		if err := r.checkPrepare(ctx); err != nil {
			return err
		}
		if hasDriveCover(f.ComicID) {
			return nil
		}
		name = archive.ThumbnailCacheName(f.ComicID)
	} else {
		name = archive.ChapterThumbnailName(f.ComicID, f.Revision, page)
	}
	if err := archive.SaveGeneratedThumbnail(name, thumb); err != nil {
		return err
	}
	if page >= 0 {
		r.mu.Lock()
		r.job.progress.ChapterCovers++
		r.mu.Unlock()
	}
	r.notice()
	return nil
}
