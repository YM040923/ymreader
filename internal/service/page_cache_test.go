package service

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestReaderPoolRetiresAfterLastLease(t *testing.T) {
	for _, reason := range []string{"file", "all", "ttl", "lru", "signature"} {
		t.Run(reason, func(t *testing.T) {
			dir := t.TempDir()
			fp := filepath.Join(dir, "book.cbz")
			createTestZip(t, fp, []string{"1.jpg"})
			InvalidateReaderPool()
			t.Cleanup(InvalidateReaderPool)
			acquire := func(path string) *readerLease {
				t.Helper()
				lease, err := getPooledReader(path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(lease.release)
				return lease
			}
			first, second := acquire(fp), acquire(fp)
			if first.reader != second.reader {
				t.Fatal("leases did not share a reader")
			}
			switch reason {
			case "file":
				InvalidateContentFileCaches("book", fp)
			case "all":
				InvalidateReaderPool()
			case "ttl":
				readerPoolMu.Lock()
				first.lastUsed = time.Time{}
				readerPoolMu.Unlock()
				cleanExpiredReaders()
			case "lru":
				prev := readerPoolMax
				readerPoolMax = 1
				defer func() { readerPoolMax = prev }()
				other := filepath.Join(dir, "other.cbz")
				createTestZip(t, other, []string{"2.jpg"})
				acquire(other).release()
			case "signature":
				modified := time.Now().Add(time.Hour)
				if err := os.Chtimes(fp, modified, modified); err != nil {
					t.Fatal(err)
				}
			}
			next := acquire(fp)
			if next.reader == first.reader {
				t.Fatal("retired reader returned to a new caller")
			}
			first.release()
			first.release()
			if _, err := second.reader.ExtractEntry("1.jpg"); err != nil {
				t.Fatalf("closed during active lease: %v", err)
			}
			second.release()
			if _, err := second.reader.ExtractEntry("1.jpg"); err == nil {
				t.Fatal("retired ZIP still open after last release")
			}
			if _, err := next.reader.ExtractEntry("1.jpg"); err != nil {
				t.Fatalf("old lease closed replacement: %v", err)
			}
			next.release()
			if err := RemoveContentFile("book", fp); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReaderPoolConcurrentOpenAndFailure(t *testing.T) {
	fp := filepath.Join(t.TempDir(), "book.cbz")
	t.Cleanup(InvalidateReaderPool)
	if err := os.WriteFile(fp, []byte("broken"), 0644); err != nil {
		t.Fatal(err)
	}
	if lease, err := getPooledReader(fp); err == nil {
		lease.release()
		t.Fatal("invalid archive opened")
	}
	readerPoolMu.Lock()
	failed := readerPool[fp]
	readerPoolMu.Unlock()
	if failed != nil {
		t.Fatal("failed open left a pool entry")
	}
	createTestZip(t, fp, []string{"1.jpg"})
	var wg sync.WaitGroup
	leases := make([]*readerLease, 12)
	for i := range leases {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lease, err := getPooledReader(fp)
			if err != nil {
				t.Error(err)
				return
			}
			leases[i] = lease
		}()
	}
	wg.Wait()
	InvalidateContentFileCaches("book", fp)
	for _, lease := range leases {
		if lease != nil {
			if leases[0] == nil || lease.reader != leases[0].reader {
				t.Error("concurrent callers received different readers")
			}
			if _, err := lease.reader.ExtractEntry("1.jpg"); err != nil {
				t.Error(err)
			}
			lease.release()
		}
	}
}

func TestChapterContentUsesPageListSignature(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	setupScannerTestDB(t)
	root := t.TempDir()
	fp := filepath.Join(root, "book.txt")
	const id = "chapter-cache"
	t.Cleanup(func() { InvalidateContentFileCaches(id, fp) })
	if err := os.WriteFile(fp, []byte("第一章 开篇\n正文\n第二章 结尾\n结束"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateLibrary(&model.Library{ID: "chapters", Name: "Chapters", RootPath: root, Type: "novel", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO "Comic" ("id", "filename", "title", "libraryId", "type") VALUES (?, 'book.txt', 'Book', 'chapters', 'novel')`, id); err != nil {
		t.Fatal(err)
	}
	pages, err := GetComicPagesEx(id)
	if err != nil || len(pages.ChapterTitles) == 0 {
		t.Fatalf("missing chapter titles: %v", err)
	}
	original := pages.ChapterTitles[0]
	info, err := os.Stat(fp)
	if err != nil {
		t.Fatal(err)
	}
	key := pageListCacheKey(id, readerSignature(info))
	cached := cachedPageList(key, true)
	if cached == nil {
		t.Fatal("missing versioned page list")
	}
	checkTitle := func(want string) {
		t.Helper()
		chapter, err := GetChapterContent(id, 0)
		if err != nil || chapter.Title != want {
			t.Fatalf("want title %q, got %+v, err=%v", want, chapter, err)
		}
	}
	cached.chapterTitles = []string{"cached title"}
	checkTitle("cached title")
	cached.ts = time.Time{}
	checkTitle(original)
	cached.ts = time.Now()
	cached.isNovel = false
	checkTitle(original)
	cached.isNovel = true
	modified := info.ModTime().Add(time.Hour)
	if err := os.Chtimes(fp, modified, modified); err != nil {
		t.Fatal(err)
	}
	checkTitle(original)
	if _, err := GetChapterContent(id, -1); err == nil {
		t.Fatal("invalid chapter accepted")
	}
	readerPoolMu.Lock()
	refs := readerPool[fp].refs
	readerPoolMu.Unlock()
	if refs != 1 {
		t.Fatalf("expected only the pool reference, got %d", refs)
	}
	InvalidateContentFileCaches(id, fp)
	if cachedPageList(key, true) != nil {
		t.Fatal("versioned title survived invalidation")
	}
}

func TestPageCacheAtomicPublishRestartAndSourceVersion(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".page-aborted.tmp"), []byte("partial"), 0644); err != nil {
		t.Fatal(err)
	}
	if cachedPageFile(dir, 0) != nil {
		t.Fatal("partial write was visible")
	}
	data := bytes.Repeat([]byte("page"), 1024)
	file, err := writePageFile(dir, 0, ".png", data)
	if err != nil {
		t.Fatal(err)
	}
	firstTag := file.ETag
	invalidatePageIndexes()
	file = cachedPageFile(dir, 0)
	if file == nil || file.ETag != firstTag {
		t.Fatal("disk cache did not survive index restart")
	}
	got, err := os.ReadFile(file.Path)
	if err != nil || !bytes.Equal(data, got) {
		t.Fatal("cached bytes changed")
	}
	source := filepath.Join(t.TempDir(), "book.cbz")
	if err := os.WriteFile(source, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	oldInfo, _ := os.Stat(source)
	oldDir := readerCacheDir("book", source, oldInfo)
	// Use a one-second bump: Windows file systems round sub-second changes,
	// which made a 1ns bump produce an identical version key.
	if err := os.Chtimes(source, oldInfo.ModTime().Add(time.Second), oldInfo.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	newInfo, _ := os.Stat(source)
	if oldDir == readerCacheDir("book", source, newInfo) {
		t.Fatal("same-size source replacement reused stale version")
	}
	if err := os.Remove(file.Path); err != nil {
		t.Fatal(err)
	}
	if cachedPageFile(dir, 0) != nil {
		t.Fatal("deleted cache entry was still served")
	}
}

func TestPageRequestsShareInFlightExtraction(t *testing.T) {
	key := filepath.Join(t.TempDir(), "page")
	owner, first := reservePageFile(key)
	if !first {
		t.Fatal("no owner")
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		call, owns := reservePageFile(key)
		if owns || call != owner {
			t.Fatal("duplicate extraction")
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-call.done
			if call.file == nil || call.err != nil {
				t.Error("waiter lost result")
			}
		}()
	}
	finishPageFile(key, owner, &PageFile{Path: key}, nil)
	wg.Wait()
}

func TestWarmupQueueMergesRangesAndBoundsPendingWork(t *testing.T) {
	runs := make(chan []int, 2)
	proceed := make(chan struct{})
	q := newPageWarmupQueue(func(_ string, pages []int) { runs <- pages; <-proceed })
	q.enqueue("book", 0, 8)
	q.enqueue("book", 4, 8)
	go q.work()
	if got := <-runs; !reflect.DeepEqual(got, []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}) {
		t.Fatalf("overlap was not merged: %v", got)
	}
	q.enqueue("book", 12, 8)
	q.enqueue("book", 16, 8)
	proceed <- struct{}{}
	if got := <-runs; !reflect.DeepEqual(got, []int{12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23}) {
		t.Fatalf("running job lost followup: %v", got)
	}
	close(q.ready)
	proceed <- struct{}{}
	bounded := newPageWarmupQueue(func(string, []int) {})
	for i := 0; i < 10; i++ {
		bounded.enqueue("book", i*30, 100000)
	}
	if len(bounded.jobs["book"].pending) > 64 {
		t.Fatal("unbounded page work")
	}
	for i := 0; i < 100; i++ {
		bounded.enqueue(string(rune(i+65)), 0, 8)
	}
	if len(bounded.jobs) > cap(bounded.ready) {
		t.Fatal("unbounded book work")
	}
}
