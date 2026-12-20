package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type pageWarmupJob struct{ pending map[int]bool }
type pageWarmupQueue struct {
	mu    sync.Mutex
	jobs  map[string]*pageWarmupJob
	ready chan string
	run   func(string, []int)
}

func newPageWarmupQueue(run func(string, []int)) *pageWarmupQueue {
	return &pageWarmupQueue{jobs: make(map[string]*pageWarmupJob), ready: make(chan string, 32), run: run}
}

var readerWarmups = newPageWarmupQueue(warmReaderPages)

func init() { go readerWarmups.work() }

// WarmupPages merges pending ranges for a book. A single bounded background
// worker prevents overlapping requests from multiplying disk/CPU work.
func WarmupPages(comicID string, startPage, count int) {
	if store.IsDrive115Comic(comicID) {
		return // Legacy/default warmups have no explicit, scoped cloud intent.
	}
	readerWarmups.enqueue(comicID, startPage, count)
}

var errDriveWarmAborted = errors.New("115 reader warmup abandoned")

func (s *readingSessions) live(key readingSessionKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	lease, ok := s.leases[key]
	return ok && !lease.ended && s.now().Before(lease.expires)
}

// WarmupDrive115Pages runs in the requesting tab's cancellable HTTP request,
// never the local extraction queue. A hint cannot create or extend a lease.
// Return only the contiguous prefix actually ready for browser decoding.
func WarmupDrive115Pages(ctx context.Context, owner, id, session string, start, count int) (active bool, ready int) {
	key := readingSessionKey{owner, id, session}
	if owner == "" || !store.IsDrive115Comic(id) || strings.TrimSpace(session) == "" || len(session) > 128 || !readerSessions.live(key) {
		return false, 0
	}
	if ctx.Err() != nil || start < 0 || count <= 0 {
		return true, 0
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s := Drive115()
	f, err := s.file(id)
	if err != nil || s.downloadsPaused() || len(f.Images) == 0 && !isZipLike(f.Name) {
		return true, 0 // Never call LocalPath for PDF, RAR or 7z.
	}
	entries, err := s.readerPageNames(ctx, f, false)
	if err != nil || start >= len(entries) {
		return true, 0
	}
	for ready < min(count, 2, len(entries)-start) {
		page := start + ready
		if !s.warmDrivePage(ctx, key, f, page, entries[page]) {
			break
		}
		ready++
	}
	return readerSessions.live(key), ready
}

func (s *Drive115Service) warmDrivePage(ctx context.Context, session readingSessionKey, f store.Drive115File, page int, name string) bool {
	allowed := func() bool {
		if ctx.Err() != nil || s.downloadsPaused() || !readerSessions.live(session) {
			return false
		}
		ok, err := store.UserCanViewComic(session.owner, session.comic)
		if err != nil || !ok {
			return false
		}
		current, err := s.file(session.comic)
		return err == nil && current.Revision == f.Revision && current.Account == f.Account && current.LibraryID == f.LibraryID
	}
	if !allowed() || len(f.Images) != 0 && (f.Images[page].Size <= 0 || f.Images[page].Size > driveImageLimit) {
		return false
	}
	dir := drivePageDirectory(f)
	if cachedPageFile(dir, page) != nil {
		return true
	}
	// Take one slot only on an idle drive. Never queue or reserve another
	// page while waiting for a slot; foreground readers can still use both.
	select {
	case driveReadSlots <- struct{}{}:
		defer func() { <-driveReadSlots }()
		if len(driveReadSlots) > 1 {
			return false
		}
	default:
		return false
	}
	key := pageFileKey(dir, page)
	call, owner := reservePageFile(key)
	if !owner {
		return false
	}
	file := cachedPageFile(dir, page)
	var err error
	defer func() { finishPageFile(key, call, file, err) }()
	if file != nil {
		return true
	}
	data, ext, err := s.readPage(ctx, f, page, name)
	if ctx.Err() != nil || err == nil && !allowed() {
		err = errDriveWarmAborted
		return false
	}
	if err != nil {
		return false
	}
	file, err = writePageFile(dir, page, ext, data)
	if err != nil {
		err = errDriveRead
	}
	return err == nil
}

func (q *pageWarmupQueue) enqueue(comicID string, start, count int) {
	if start < 0 || count <= 0 {
		return
	}
	if count > 30 {
		count = 30
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	job := q.jobs[comicID]
	if job == nil {
		if len(q.jobs) >= cap(q.ready) {
			return // Speculative work can be skipped; foreground requests still work.
		}
		job = &pageWarmupJob{pending: make(map[int]bool)}
		q.jobs[comicID] = job
		q.ready <- comicID
	}
	for i := 0; i < count && len(job.pending) < 64; i++ {
		job.pending[start+i] = true
	}
}

func (q *pageWarmupQueue) work() {
	for comicID := range q.ready {
		q.mu.Lock()
		job := q.jobs[comicID]
		pages := make([]int, 0, len(job.pending))
		for page := range job.pending {
			pages = append(pages, page)
		}
		job.pending = make(map[int]bool)
		q.mu.Unlock()
		sort.Ints(pages)
		q.run(comicID, pages)
		q.mu.Lock()
		if len(job.pending) == 0 {
			delete(q.jobs, comicID)
		} else {
			q.ready <- comicID
		}
		q.mu.Unlock()
	}
}

func warmReaderPages(comicID string, requested []int) {
	fp, _, err := FindComicFilePath(comicID)
	if err != nil {
		return
	}
	info, err := os.Stat(fp)
	if err != nil || info.IsDir() {
		return
	}
	pages, err := GetComicPagesEx(comicID)
	if err != nil || pages.IsNovel {
		return
	}
	dir := readerCacheDir(comicID, fp, info)
	missing := make([]int, 0, len(requested))
	for _, page := range requested {
		if page >= 0 && page < len(pages.Entries) && cachedPageFile(dir, page) == nil {
			missing = append(missing, page)
		}
	}
	if len(missing) == 0 {
		return
	}
	kind := archive.DetectType(fp)
	if kind != archive.TypeRar && kind != archive.Type7z {
		for _, page := range missing {
			if _, err := GetPageFile(comicID, page); err != nil {
				log.Printf("[warmup] %s page %d: %v", comicID, page, err)
			}
		}
		return
	}
	pageExtractSlots <- struct{}{}
	defer func() { <-pageExtractSlots }()
	lease, err := getPooledReader(fp)
	if err != nil {
		return
	}
	defer lease.release()
	reader := lease.reader
	calls := make(map[int]*pageFileCall)
	names := make(map[string]int)
	for _, page := range missing {
		if cachedPageFile(dir, page) != nil {
			continue
		}
		call, owner := reservePageFile(pageFileKey(dir, page))
		if owner {
			calls[page] = call
			names[pages.Entries[page]] = page
		}
	}
	if len(calls) == 0 {
		return
	}
	err = archive.ExtractImageBatch(reader, names, func(page int, name string, data []byte) error {
		file, writeErr := writePageFile(dir, page, strings.ToLower(filepath.Ext(name)), data)
		finishPageFile(pageFileKey(dir, page), calls[page], file, writeErr)
		delete(calls, page)
		return writeErr
	})
	if err == nil && len(calls) > 0 {
		err = fmt.Errorf("batch did not produce all requested pages")
	}
	for page, call := range calls {
		finishPageFile(pageFileKey(dir, page), call, nil, err)
	}
	if err != nil {
		log.Printf("[warmup] batch %s: %v", comicID, err)
	}
}
