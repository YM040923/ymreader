package service

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/drive115"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type driveFixture struct {
	*drive115.Client
	account string
	list    func(context.Context, string, int) ([]drive115.Entry, int, error)
	opens   int
	data    []byte
}

func (m *driveFixture) Account() (drive115.Account, bool) {
	return drive115.Account{ID: m.account}, m.account != ""
}
func (m *driveFixture) List(ctx context.Context, account, id string, offset, limit int) ([]drive115.Entry, int, error) {
	if m.account != account || limit != drivePageSize {
		return nil, 0, errors.New("unexpected list scope")
	}
	return m.list(ctx, id, offset)
}
func (m *driveFixture) Download(context.Context, string, string, string) (drive115.DownloadInfo, error) {
	return drive115.DownloadInfo{}, errors.New("unexpected download")
}

type memoryDriveBook struct{ *bytes.Reader }

func (memoryDriveBook) Close() error { return nil }
func (memoryDriveBook) LocalPath() (string, error) {
	return "", errors.New("a CBZ should not require a full download")
}

func newDriveFixture(t *testing.T) (*Drive115Service, *driveFixture, store.Drive115Source) {
	t.Helper()
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("COMICS_DIR", t.TempDir())
	t.Setenv("NOVELS_DIR", t.TempDir())
	setupScannerTestDB(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateDrive115Library("100", "8", "漫画", "云端")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := store.GetLibraryByID(id)
	if err != nil || lib == nil || !store.IsDrive115Root(lib.RootPath) || lib.ScanEnabled || lib.DefaultAccess != "private" || lib.Type != "comic" {
		t.Fatalf("library: %+v %v", lib, err)
	}
	sources, err := store.Drive115Libraries()
	if err != nil || len(sources) != 1 || sources[0].LibraryID != id {
		t.Fatalf("sources: %+v %v", sources, err)
	}
	fake := &driveFixture{account: "100"}
	s := Drive115()
	s.Client = fake
	s.openBlob = func(_ context.Context, spec drive115.FileSpec) (driveBlob, error) {
		fake.opens++
		if spec.Size != int64(len(fake.data)) {
			return nil, errors.New("unexpected file size")
		}
		return memoryDriveBook{bytes.NewReader(fake.data)}, nil
	}
	t.Cleanup(InvalidateAllCaches)
	return s, fake, sources[0]
}

func driveSample(t *testing.T) ([]byte, [][]byte) {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	var pages [][]byte
	for i := 0; i < 4; i++ {
		part, err := writer.Create(fmt.Sprintf("Ch%03d/%d.png", i/2+1, i+1))
		if err != nil {
			t.Fatal(err)
		}
		var data bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, 12, 20))
		img.Set(0, 0, color.RGBA{R: uint8(i * 40), A: 255})
		if err := png.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		pages = append(pages, data.Bytes())
		if _, err := part.Write(data.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), pages
}

func driveBooks(t *testing.T, id string) []Work {
	t.Helper()
	list, err := store.GetAllComics(store.ComicListOptions{LibraryIDs: []string{id}, FilterLibraryIDs: true})
	if err != nil {
		t.Fatal(err)
	}
	works, err := BuildLibraryWorks(list.Comics, WorkBuildOptions{ProbeInternalArchive: true, ResolveComicPath: func(store.ComicListItem) (string, bool) {
		t.Fatal("cloud catalog attempted to open a local file")
		return "", false
	}})
	if err != nil {
		t.Fatal(err)
	}
	return works
}

func TestDrive115SnapshotLegacyUpdatedAt(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	// Legacy Comic tables require updatedAt but have no database default.
	if _, err := store.DB().Exec(`ALTER TABLE Comic DROP COLUMN updatedAt;
		ALTER TABLE Comic ADD COLUMN updatedAt DATETIME NOT NULL;`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	book := store.Drive115Object{ID: "52", Name: "丛书/第一话.cbz", Size: 1024, PickCode: "sample"}
	walk := &driveWalk{src: src, books: []store.Drive115Book{{Drive115Object: book}}}
	if c, err := store.ApplyDrive115Snapshot(ctx, src, walk.books); err != nil || c.Added != 1 {
		t.Fatalf("first snapshot: %+v %v", c, err)
	}
	var id, added, updated, sortKey string
	if err := store.DB().QueryRow(`SELECT id, addedAt, updatedAt, titleSortKey FROM Comic WHERE libraryId=?`, src.LibraryID).
		Scan(&id, &added, &updated, &sortKey); err != nil || added == "" || updated == "" || sortKey == "" {
		t.Fatalf("missing comic metadata: %v", err)
	}
	if c, err := s.publishBooks(ctx, walk); err != nil || c.Added != 0 || c.Updated != 0 || c.Missing != 0 {
		t.Fatalf("unchanged snapshot: %+v %v", c, err)
	}
	walk.books[0].Name = "丛书/第一话修订.cbz"
	if c, err := s.publishBooks(ctx, walk); err != nil || c.Updated != 1 || c.Added != 0 {
		t.Fatalf("rename: %+v %v", c, err)
	}
	var after string
	if err := store.DB().QueryRow(`SELECT addedAt FROM Comic WHERE id=? AND relativePath=?`, id, walk.books[0].Name).
		Scan(&after); err != nil || after != added || fake.opens != 0 {
		t.Fatalf("identity or original date changed: %v, opens=%d", err, fake.opens)
	}
}

func TestDrive115SnapshotFailureKeepsPreviousShelf(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	ctx := context.Background()
	book := func(id, name string) store.Drive115Book {
		return store.Drive115Book{Drive115Object: store.Drive115Object{ID: id, Name: name, Size: 1024, PickCode: "private-pick"}}
	}
	walk := &driveWalk{src: src, books: []store.Drive115Book{book("50", "原书.cbz")}}
	if _, err := s.publishBooks(ctx, walk); err != nil {
		t.Fatal(err)
	}
	original := driveBooks(t, src.LibraryID)[0].Units[0].ComicID
	walk.books = []store.Drive115Book{book("51", "私有目录/第一话.cbz"), book("51", "私有目录/第二话.cbz")}
	if _, err := s.publishBooks(ctx, walk); err == nil || !strings.Contains(err.Error(), "重复编号") || strings.Contains(err.Error(), "私有目录") {
		t.Fatalf("duplicate ID diagnostic: %v", err)
	}
	if _, err := store.DB().Exec(`CREATE TRIGGER reject_second_book BEFORE INSERT ON Drive115File
		WHEN NEW.remoteId='52' BEGIN SELECT RAISE(ABORT, 'private-pick'); END;`); err != nil {
		t.Fatal(err)
	}
	walk.books[1].ID = "52"
	_, err := s.publishBooks(ctx, walk)
	if err == nil || !strings.Contains(err.Error(), "SQLite") || strings.Contains(err.Error(), "private-pick") || strings.Contains(err.Error(), "私有目录") {
		t.Fatalf("database diagnostic: %v", err)
	}
	var comics, files, total int
	if err := store.DB().QueryRow(`SELECT (SELECT count(*) FROM Comic WHERE libraryId=l.id),
		(SELECT count(*) FROM Drive115File WHERE libraryId=l.id), l.lastScanTotal FROM Library l WHERE l.id=?`, src.LibraryID).
		Scan(&comics, &files, &total); err != nil || comics != 1 || files != 1 || total != 1 {
		t.Fatalf("partial snapshot: comics=%d files=%d total=%d err=%v", comics, files, total, err)
	}
	if f, err := store.GetDrive115File(original); err != nil || !f.Available || f.Name != "原书.cbz" || fake.opens != 0 {
		t.Fatalf("previous book changed: %v, opens=%d", err, fake.opens)
	}
}

func TestDrive115ManualWalkAndColdRead(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	data, pages := driveSample(t)
	fake.data = data
	ctx := context.Background()
	book := drive115.Entry{ID: "52", Parent: "9", Name: "海风.cbz", Size: int64(len(data)), PickCode: "fixture", Updated: 23}
	calls := 0
	fake.list = func(_ context.Context, id string, offset int) ([]drive115.Entry, int, error) {
		calls++
		switch {
		case id == "8" && offset == 0:
			return []drive115.Entry{{ID: "9", Parent: "8", Folder: true, Name: "丛书"}}, 2, nil
		case id == "8" && offset == 1:
			return []drive115.Entry{{ID: "11", Parent: "8", Name: "笔记.txt"}}, 2, nil
		case id == "9" && offset == 0:
			return []drive115.Entry{book}, 1, nil
		}
		return nil, 0, errors.New("unexpected offset")
	}
	walk := &driveWalk{src: src, queue: []driveFolder{{id: src.Folder}}, seen: map[string]bool{src.Folder: true}}
	if more, err := walk.scan(ctx, fake, 1, func() {}); err != nil || !more || calls != 1 || len(driveBooks(t, src.LibraryID)) != 0 {
		t.Fatalf("partial snapshot visible: %v %v", more, err)
	}
	if more, err := walk.scan(ctx, fake, 2, func() {}); err != nil || more || calls != 3 || walk.folders != 2 || len(walk.books) != 1 {
		t.Fatalf("bad resume: %v %v %+v", more, err, walk)
	}
	if changes, err := s.publishBooks(ctx, walk); err != nil || changes.Added != 1 {
		t.Fatalf("publish: %+v %v", changes, err)
	}
	works := driveBooks(t, src.LibraryID)
	if len(works) != 1 || len(works[0].Units) != 1 || works[0].PageCount != 0 {
		t.Fatalf("unexpected initial shelf: %+v", works)
	}
	id := works[0].Units[0].ComicID
	if _, _, _, err := GetComicThumbnail(id); !errors.Is(err, errDriveCoverPending) || fake.opens != 0 {
		t.Fatalf("cover listing read the file: %v, opens=%d", err, fake.opens)
	}
	result, err := GetComicPagesContext(ctx, id)
	if err != nil || len(result.Entries) != 4 || fake.opens != 1 {
		t.Fatalf("reader open: %+v %v", result, err)
	}
	works = driveBooks(t, src.LibraryID)
	if len(works) != 1 || len(works[0].Units) != 2 || works[0].Units[1].StartPage != 2 || works[0].PageCount != 4 {
		t.Fatalf("archive not indexed: %+v", works)
	}
	if strings.Contains(works[0].Units[1].CoverURL, "/page/") {
		t.Fatal("browsing a chapter would force a cloud download")
	}
	for _, page := range []int{0, 2, 3} {
		image, err := GetPageImage(id, page)
		if err != nil || !bytes.Equal(image.Data, pages[page]) {
			t.Fatalf("wrong pixels on page %d: %v", page, err)
		}
	}
	before := fake.opens
	InvalidateAllCaches()
	fake.data = nil
	if result, err := GetComicPagesEx(id); err != nil || len(result.Entries) != 4 {
		t.Fatalf("index did not survive: %+v %v", result, err)
	}
	if image, err := GetPageImage(id, 2); err != nil || !bytes.Equal(image.Data, pages[2]) {
		t.Fatalf("disk-cache miss: %v", err)
	}
	if err := s.CacheCover(ctx, id); err != nil {
		t.Fatal(err)
	}
	if data, _, _, err := GetComicThumbnail(id); err != nil || len(data) == 0 || fake.opens != before {
		t.Fatalf("cached page/cover caused extra read: %v, %d -> %d", err, before, fake.opens)
	}
	if _, err := GetPageFile(id, 4); err == nil || fake.opens != before {
		t.Fatal("invalid page reached cloud")
	}
	fake.account = "101"
	if _, err := GetPageImage(id, 2); !errors.Is(err, errDriveUnbound) {
		t.Fatal("other account read cached content")
	}
	fake.account = "100"
	if changes, err := s.publishBooks(ctx, walk); err != nil || changes.Added != 0 || changes.Updated != 0 {
		t.Fatalf("no-op scan: %+v %v", changes, err)
	}
	walk.books[0].Name = "丛书/改名.cbz"
	if changes, err := s.publishBooks(ctx, walk); err != nil || changes.Updated != 1 || driveBooks(t, src.LibraryID)[0].Units[0].ComicID != id {
		t.Fatalf("rename lost identity: %+v %v", changes, err)
	}
	walk.books[0].Updated++
	if changes, err := s.publishBooks(ctx, walk); err != nil || len(changes.Invalidated) != 1 {
		t.Fatalf("replacement: %+v %v", changes, err)
	}
	if _, err := archive.StatThumbnail(archive.ThumbnailCacheName(id)); !os.IsNotExist(err) {
		t.Fatalf("stale cover: %v", err)
	}
	if _, err := GetPageFile(id, 2); err == nil {
		t.Fatal("replacement served old pixels")
	}
}

func TestDrive115PauseAtBudgetThenResume(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	calls := 0
	fake.list = func(_ context.Context, folder string, offset int) ([]drive115.Entry, int, error) {
		calls++
		if folder != src.Folder || offset != calls-1 {
			return nil, 0, errors.New("restarted an already visited page")
		}
		return []drive115.Entry{{ID: fmt.Sprint(100 + offset), Parent: folder, Name: fmt.Sprintf("第%d话.cbz", offset+1), PickCode: "sample", Size: int64(len(fake.data))}}, drivePageBudget + 1, nil
	}
	j := &driveJob{walk: &driveWalk{src: src, queue: []driveFolder{{id: src.Folder}}, seen: map[string]bool{src.Folder: true}}}
	run := func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		j.progress.Running, j.progress.Limited, j.cancel = true, false, cancel
		s.sync(ctx, j)
	}
	fake.data, _ = driveSample(t)
	run()
	if !j.progress.Limited || j.progress.Complete || j.progress.Error != "" || calls != drivePageBudget || len(driveBooks(t, src.LibraryID)) != 0 {
		t.Fatalf("published a partial listing: %+v, calls=%d", j.progress, calls)
	}
	run()
	if !j.progress.Complete || j.progress.Limited || j.progress.Added != drivePageBudget+1 || calls != drivePageBudget+1 || j.progress.Prepared != drivePageBudget+1 || j.progress.Failed != 0 {
		t.Fatalf("resume did not finish at the previous offset: %+v, calls=%d", j.progress, calls)
	}
}

func TestDrive115InterruptedWalkAndImageFolder(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	_, pages := driveSample(t)
	fake.data = pages[0]
	ctx := context.Background()
	fake.list = func(_ context.Context, id string, offset int) ([]drive115.Entry, int, error) {
		return []drive115.Entry{
			{ID: "51", Parent: id, Name: "10.png", Size: int64(len(fake.data)), PickCode: "ten"},
			{ID: "52", Parent: id, Name: "2.png", Size: int64(len(fake.data)), PickCode: "two"},
		}, 2, nil
	}
	walk := &driveWalk{src: src, queue: []driveFolder{{id: src.Folder}}, seen: map[string]bool{src.Folder: true}}
	if _, err := walk.scan(ctx, fake, 1, func() {}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.publishBooks(ctx, walk); err != nil || c.Added != 1 {
		t.Fatalf("image folder: %+v %v", c, err)
	}
	id := driveBooks(t, src.LibraryID)[0].Units[0].ComicID
	if p, err := GetComicPagesEx(id); err != nil || strings.Join(p.Entries, ",") != "2.png,10.png" || fake.opens != 0 {
		t.Fatalf("folder index: %v %v", p, err)
	}
	if image, err := GetPageImage(id, 1); err != nil || !bytes.Equal(image.Data, fake.data) || fake.opens != 1 {
		t.Fatalf("folder read: %v", err)
	}
	for _, failure := range []string{"offline", "incomplete", "cancelled", "wrong parent", "duplicate", "invalid name"} {
		t.Run(failure, func(t *testing.T) {
			fake.list = func(_ context.Context, id string, offset int) ([]drive115.Entry, int, error) {
				e := drive115.Entry{ID: "71", Parent: id, Name: "第1话.cbz", PickCode: "one", Size: 24}
				switch failure {
				case "offline":
					return nil, 0, errors.New("offline")
				case "incomplete":
					return nil, 7, nil
				case "wrong parent":
					e.Parent = "111"
				case "duplicate":
					return []drive115.Entry{e, e}, 2, nil
				case "invalid name":
					e.Name = "../outside.cbz"
				}
				return []drive115.Entry{e}, 1, nil
			}
			jctx, cancel := context.WithCancel(ctx)
			j := &driveJob{progress: Drive115Progress{Running: true}, cancel: cancel, walk: &driveWalk{src: src, queue: []driveFolder{{id: src.Folder}}, seen: map[string]bool{src.Folder: true}}}
			if failure == "cancelled" {
				cancel()
			}
			s.sync(jctx, j)
			if j.progress.Error == "" || j.progress.Complete || j.progress.Running {
				t.Fatalf("expected a stopped job: %+v", j.progress)
			}
			f, err := store.GetDrive115File(id)
			if err != nil || !f.Available || len(driveBooks(t, src.LibraryID)) != 1 {
				t.Fatalf("existing shelf was modified: %v", err)
			}
		})
	}
}
