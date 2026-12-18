package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/drive115"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func waitDriveJob(t *testing.T, s *Drive115Service, library string) Drive115Progress {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(8 * time.Second)
	for {
		select {
		case <-deadline:
			s.Stop(library)
			t.Fatal("job did not finish")
		case <-tick.C:
			if p := s.Progress(library); !p.Running {
				return p
			}
		}
	}
}

func TestDrive115AutoPrepareSamePaths(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	fake.data, _ = driveSample(t)
	var entries []drive115.Entry
	for i, hash := range []string{driveSHAOne, strings.ToUpper(driveSHAOne), driveSHATwo, ""} {
		entries = append(entries, drive115.Entry{ID: fmt.Sprint(100 + i), Parent: src.Folder, Name: "合订.cbz", SHA1: hash, Size: int64(len(fake.data)), PickCode: "offline"})
	}
	lists := 0
	fake.list = func(context.Context, string, int) ([]drive115.Entry, int, error) {
		lists++
		return entries, len(entries), nil
	}
	if _, err := s.Prepare(src); err == nil {
		t.Fatal("unpublished library should require a scan")
	}
	if _, err := s.Start(src); err != nil {
		t.Fatal(err)
	}
	p := waitDriveJob(t, s, src.LibraryID)
	if !p.Complete || p.Paused || p.Error != "" || p.Failed != 0 || p.Added != 4 || p.Prepared != 4 || p.ConflictCount != 1 || len(p.Conflicts) != 1 || p.Conflicts[0] != "合订.cbz" || lists != 1 {
		t.Fatalf("first sync: %+v, lists=%d", p, lists)
	}
	t.Logf("4 books including a duplicate: opens=%d", fake.opens)
	if fake.opens != 3 || p.ChapterCovers != 8 {
		t.Fatalf("identical copy must reuse the first index and thumbnail: opens=%d", fake.opens)
	}
	files, err := store.Drive115Candidates(context.Background(), src)
	if err != nil || len(files) != 4 {
		t.Fatal(len(files), err)
	}
	for _, f := range files {
		if !f.Indexed || !hasDriveCover(f.ID) || f.Name != "合订.cbz" {
			t.Fatal("missing unopened index or cover")
		}
	}
	items, err := store.GetAllComics(store.ComicListOptions{LibraryIDs: []string{src.LibraryID}, FilterLibraryIDs: true})
	if err != nil {
		t.Fatal(err)
	}
	works := driveBooks(t, src.LibraryID)
	if len(works) != 1 || len(works[0].Units) != 8 {
		t.Fatalf("expected two physical chapters for each file: %+v", works)
	}
	if err := PrepareWorkEditions(works, items.Comics, nil); err != nil {
		t.Fatal(err)
	}
	view := ProjectEditions(works[0], "", "")
	if view.FileCount != 4 || view.ItemCount != 4 || view.PageCount != 8 {
		t.Fatalf("unexpected presentation: %+v", view)
	}
	versions, copies := 0, 0
	for _, u := range view.Units {
		if len(u.Editions) == 2 {
			versions++
		}
		for _, e := range u.Editions {
			if e.Copies == 2 {
				copies++
			}
		}
	}
	if versions != 2 || copies != 2 {
		t.Fatalf("lost edition or copy in chapter view: %d/%d", versions, copies)
	}
	src.NeedsSync = false
	before := fake.opens
	if _, err = s.Prepare(src); err != nil {
		t.Fatal(err)
	}
	if p = waitDriveJob(t, s, src.LibraryID); !p.Complete || p.PrepareTotal != 0 || p.Error != "" || fake.opens != before || lists != 1 {
		t.Fatalf("hot preparation made a network call: %+v", p)
	}
	archive.ClearThumbnailCache(files[0].ID)
	if _, err = s.Prepare(src); err != nil {
		t.Fatal(err)
	}
	if p = waitDriveJob(t, s, src.LibraryID); p.Prepared != 1 || p.PrepareTotal != 1 || lists != 1 || !hasDriveCover(files[0].ID) {
		t.Fatalf("restore exactly one missing cover: %+v", p)
	}
	entries[0], entries[3] = entries[3], entries[0]
	before = fake.opens
	if _, err = s.Start(src); err != nil {
		t.Fatal(err)
	}
	if p = waitDriveJob(t, s, src.LibraryID); p.Added != 0 || p.Updated != 0 || p.PrepareTotal != 0 || p.Error != "" || fake.opens != before || lists != 2 {
		t.Fatalf("reordered snapshot reprocessed files: %+v", p)
	}
}

func TestDrive115PrepareCachedOriginals(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	data, pages := driveSample(t)
	fake.data = data
	f := publishParityBook(t, s, fake, src, "本地页.cbz")
	entries := []string{"Ch001/1.png", "Ch001/2.png", "Ch002/3.png", "Ch002/4.png"}
	if _, err := s.saveDriveIndex(&f, entries, true); err != nil {
		t.Fatal(err)
	}
	for _, page := range []int{0, 2} {
		if _, err := writePageFile(drivePageDirectory(f), page, ".png", pages[page]); err != nil {
			t.Fatal(err)
		}
	}
	// A fully occupied foreground reader must not block local-only preparation.
	for i := 0; i < cap(driveReadSlots); i++ {
		driveReadSlots <- struct{}{}
		defer func() { <-driveReadSlots }()
	}
	src.NeedsSync = false
	if _, err := s.Prepare(src); err != nil {
		t.Fatal(err)
	}
	p := waitDriveJob(t, s, src.LibraryID)
	if p.Prepared != 1 || p.ChapterCovers != 2 || !hasDriveCover(f.ComicID) || fake.opens != 0 {
		t.Fatalf("cached originals: %+v opens=%d", p, fake.opens)
	}
	for _, page := range []int{0, 2} {
		want, err := archive.CropChapterCover(pages[page])
		got, readErr := archive.ReadThumbnail(archive.ChapterThumbnailName(f.ComicID, f.Revision, page))
		if err != nil || readErr != nil || !bytes.Equal(got, want) {
			t.Fatalf("wrong cached chapter %d: %v %v", page, err, readErr)
		}
	}
}

func TestDrive115PrepareFlatPipeline(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	names := []string{"cover.png", "01.png"}
	fake.data = parityZip(t, names)
	var books []store.Drive115Book
	for i, name := range []string{"1.cbz", "2.cbz", "2.cbz"} {
		books = append(books, store.Drive115Book{Drive115Object: store.Drive115Object{
			ID: fmt.Sprint(70 + i), Name: name, Size: int64(len(fake.data)), SHA1: driveSHAOne, PickCode: "offline",
		}})
	}
	if _, err := s.publishBooks(context.Background(), &driveWalk{src: src, books: books}); err != nil {
		t.Fatal(err)
	}
	src.NeedsSync = false
	files, err := store.Drive115Candidates(context.Background(), src)
	if err != nil || len(files) != 3 {
		t.Fatal(len(files), err)
	}
	for _, candidate := range files {
		f, err := s.file(candidate.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.saveDriveIndex(&f, names, false); err != nil {
			t.Fatal(err)
		}
	}
	second := make(chan struct{})
	original := s.openBlob
	s.openBlob = func(ctx context.Context, spec drive115.FileSpec) (driveBlob, error) {
		if len(driveReadSlots) != 1 {
			t.Error("background read did not leave a foreground slot")
		}
		b, err := original(ctx, spec)
		if fake.opens == 2 {
			close(second)
		}
		return b, err
	}
	// Hold the first book's local publication. The next read must still start.
	s.publish.Lock()
	if _, err := s.Prepare(src); err != nil {
		s.publish.Unlock()
		t.Fatal(err)
	}
	select {
	case <-second:
	case <-time.After(3 * time.Second):
		t.Error("read blocked behind local publication")
	}
	s.publish.Unlock()
	p := waitDriveJob(t, s, src.LibraryID)
	if p.Prepared != 3 || p.Failed != 0 || fake.opens != 2 {
		t.Fatalf("flat donor not joined: %+v opens=%d", p, fake.opens)
	}
	for _, candidate := range files {
		if !hasDriveCover(candidate.ID) {
			t.Fatal("missing cover after completion")
		}
	}
}

func TestDrive115PrepareYieldAndResume(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	names := []string{"cover.png"}
	for i := 1; i <= driveBatch+1; i++ {
		names = append(names, fmt.Sprintf("第%03d话/01.png", i))
	}
	fake.data = parityZip(t, names)
	var books []store.Drive115Book
	for i := 1; i <= 2; i++ {
		books = append(books, store.Drive115Book{Drive115Object: store.Drive115Object{
			ID: fmt.Sprint(80 + i), Name: fmt.Sprintf("%d.zip", i), Size: int64(len(fake.data)), PickCode: "offline",
		}})
	}
	if _, err := s.publishBooks(context.Background(), &driveWalk{src: src, books: books}); err != nil {
		t.Fatal(err)
	}
	src.NeedsSync = false
	files, err := store.Drive115Candidates(context.Background(), src)
	if err != nil || len(files) != 2 {
		t.Fatal(len(files), err)
	}
	original := s.openBlob
	var keys []string
	s.openBlob = func(ctx context.Context, spec drive115.FileSpec) (driveBlob, error) {
		keys = append(keys, spec.Key)
		switch len(keys) {
		case 1:
			s.Prioritize(src.LibraryID, []string{files[1].ID})
		case 2:
			p := s.Progress(src.LibraryID)
			dirty, err := store.DirtyWorkShelves([]string{src.LibraryID})
			if err != nil || len(dirty) != 0 || p.Prepared != 0 || p.ChapterCovers != driveBatch || !hasDriveCover(files[0].ID) {
				t.Errorf("first batch not visible before yield: %+v dirty=%v err=%v", p, dirty, err)
			}
		}
		return original(ctx, spec)
	}
	if _, err := s.Prepare(src); err != nil {
		t.Fatal(err)
	}
	p := waitDriveJob(t, s, src.LibraryID)
	if p.Prepared != 2 || p.ChapterCovers != 2*(driveBatch+1) || len(keys) != 3 || keys[0] != keys[2] || keys[0] == keys[1] {
		t.Fatalf("expected A/B/A without duplicate work: %+v opens=%d", p, len(keys))
	}
	if dirty, err := store.DirtyWorkShelves([]string{src.LibraryID}); err != nil || len(dirty) != 0 {
		t.Fatal("last shelf changes not published", dirty, err)
	}
}

func TestDrive115SamePathIdentityAndMigration(t *testing.T) {
	s, _, src := newDriveFixture(t)
	_, err := store.DB().Exec(`DELETE FROM _migrations WHERE version=62;
		DROP INDEX Comic_library_path_key;
		CREATE UNIQUE INDEX Comic_library_path_key ON Comic(libraryId,relativePath) WHERE libraryId<>'' AND relativePath<>'';`)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO Comic(id,libraryId,relativePath,filename,title) VALUES('l1','local','A.zip','A.zip','A')`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO Comic(id,libraryId,relativePath,filename,title) VALUES('l2','local','A.zip','A.zip','A')`); err == nil {
		t.Fatal("local path uniqueness lost")
	}
	book := func(id, name string) store.Drive115Book {
		return store.Drive115Book{Drive115Object: store.Drive115Object{ID: id, Name: name, Size: 10, PickCode: "offline"}}
	}
	walk := &driveWalk{src: src, books: []store.Drive115Book{book("11", "A.zip"), book("12", "B.zip")}}
	if _, err := s.publishBooks(context.Background(), walk); err != nil {
		t.Fatal(err)
	}
	idOf := func(remote string) string {
		var id string
		if err := store.DB().QueryRow(`SELECT comicId FROM Drive115File WHERE libraryId=? AND remoteId=?`, src.LibraryID, remote).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	old, moved := idOf("11"), idOf("12")
	walk.books = []store.Drive115Book{book("12", "A.zip"), book("13", "A.zip"), book("14", "A.zip")}
	changes, err := s.publishBooks(context.Background(), walk)
	if err != nil || changes.Added != 2 || changes.Updated != 1 || changes.Missing != 1 || changes.ConflictCount != 1 || idOf("11") != old || idOf("12") != moved || idOf("13") == old {
		t.Fatalf("unexpected ID reassignment: %+v %v", changes, err)
	}
	if oldFile, err := store.GetDrive115File(old); err != nil || oldFile.Available {
		t.Fatal("missing file should not be rebound or removed")
	}
	walk.books = append(walk.books, book("11", "B.zip"))
	changes, err = s.publishBooks(context.Background(), walk)
	if err != nil || changes.Added != 0 || changes.Updated != 1 || idOf("11") != old {
		t.Fatalf("restored file did not retain identity: %+v %v", changes, err)
	}
}

type driveRefusal struct{ calls int }

func (r *driveRefusal) RoundTrip(*http.Request) (*http.Response, error) {
	r.calls++
	return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(bytes.NewReader(nil)), Header: make(http.Header)}, nil
}

func TestDrive115PreparePauseAndResume(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	fake.data, _ = driveSample(t)
	books := []store.Drive115Book{}
	for n := 1; n <= 3; n++ {
		books = append(books, store.Drive115Book{Drive115Object: store.Drive115Object{ID: fmt.Sprint(300 + n), Name: fmt.Sprintf("%d.cbz", n), Size: int64(len(fake.data)), PickCode: "offline"}})
	}
	if _, err := s.publishBooks(context.Background(), &driveWalk{src: src, books: books}); err != nil {
		t.Fatal(err)
	}
	src.NeedsSync = false
	files, err := store.Drive115Candidates(context.Background(), src)
	if err != nil || len(files) != 3 {
		t.Fatal(err)
	}
	var blocked driveRefusal
	s.Cache = drive115.NewCacheWithTransport(t.TempDir(), 8<<20, &blocked)
	original := s.openBlob
	s.openBlob = func(ctx context.Context, spec drive115.FileSpec) (driveBlob, error) {
		spec.URL = func(context.Context) (string, error) { return "https://files.115cdn.net/fixture", nil }
		return s.Cache.Open(ctx, spec)
	}
	if _, err := s.Prepare(src); err != nil {
		t.Fatal(err)
	}
	p := waitDriveJob(t, s, src.LibraryID)
	if !p.Paused || !p.Complete || p.Error != errDrivePaused.Error() || p.Prepared != 0 || blocked.calls != 1 {
		t.Fatalf("refusal did not stop job: %+v, calls=%d", p, blocked.calls)
	}
	if _, err := s.Prepare(src); !errors.Is(err, errDrivePaused) {
		t.Fatal("resumed during backoff")
	}
	s.Cache = nil
	first, next := make(chan struct{}), make(chan struct{})
	count := 0
	s.openBlob = func(ctx context.Context, spec drive115.FileSpec) (driveBlob, error) {
		count++
		switch count {
		case 1:
			close(first)
			select {
			case <-next:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case 3: // one shared ZIP per file; cancel before the third book
			s.Stop(src.LibraryID)
			return nil, context.Canceled
		}
		return original(ctx, spec)
	}
	if _, err := s.Prepare(src); err != nil {
		t.Fatal(err)
	}
	select {
	case <-first:
	case <-time.After(3 * time.Second):
		s.Stop(src.LibraryID)
		t.Fatal("no pending batch")
	}
	if !s.Prioritize(src.LibraryID, []string{files[2].ID}) {
		t.Error("visible item not accepted")
	}
	close(next)
	p = waitDriveJob(t, s, src.LibraryID)
	if !p.Paused || p.Prepared != 2 || !hasDriveCover(files[2].ID) || hasDriveCover(files[1].ID) {
		t.Fatalf("priority or cancellation failed: %+v", p)
	}
	s.openBlob = original
	if _, err := s.Prepare(src); err != nil {
		t.Fatal(err)
	}
	p = waitDriveJob(t, s, src.LibraryID)
	if p.Prepared != 1 || p.PrepareTotal != 1 || p.Paused || p.Failed != 0 || !hasDriveCover(files[1].ID) {
		t.Fatalf("expected a single pending file: %+v", p)
	}
}
