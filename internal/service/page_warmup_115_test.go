package service

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/drive115"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func warmupFixture(t *testing.T, folder bool) (*Drive115Service, *driveFixture, readingSessionKey, [][]byte) {
	t.Helper()
	s, fake, src := newDriveFixture(t)
	data, pixels := driveSample(t)
	fake.data = data
	book := store.Drive115Book{Drive115Object: store.Drive115Object{ID: "42", Name: "A.cbz", Size: int64(len(data)), PickCode: "fixture"}}
	if folder {
		fake.data = pixels[0]
		book.Name = "folder/"
		book.Images = []store.Drive115Object{{ID: "43", Name: "1.png", Size: int64(len(fake.data)), PickCode: "fixture"}}
	}
	if _, err := store.ApplyDrive115Snapshot(context.Background(), src, []store.Drive115Book{book}); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := store.DB().QueryRow(`SELECT comicId FROM Drive115File WHERE libraryId=?`, src.LibraryID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO User(id,username,password,role) VALUES('reader','reader','','admin'),('other','other','','user')`); err != nil {
		t.Fatal(err)
	}
	key := readingSessionKey{"reader", id, t.Name()}
	if !readerSessions.touch(key) {
		t.Fatal("could not open lease")
	}
	t.Cleanup(func() { readerSessions.end(key) })
	return s, fake, key, pixels
}

func TestDrive115WarmupScopeBudgetAndRevision(t *testing.T) {
	s, fake, key, pixels := warmupFixture(t, false)
	ctx := context.Background()
	warm := func(start, count int) int {
		_, ready := WarmupDrive115Pages(ctx, key.owner, key.comic, key.client, start, count)
		return ready
	}
	WarmupPages(key.comic, 0, 30) // legacy, no cloud intent
	if warm(0, 1) != 0 || fake.opens != 0 {
		t.Fatal("warmup opened an unindexed book")
	}
	if _, err := s.pages(ctx, key.comic); err != nil {
		t.Fatal(err)
	}
	fake.opens = 0
	for _, args := range [][2]int{{0, 0}, {0, -1}, {-1, 1}, {4, 1}, {int(^uint(0) >> 1), 30}} {
		if warm(args[0], args[1]) != 0 {
			t.Fatalf("unexpected work for %v", args)
		}
	}
	if active, _ := WarmupDrive115Pages(ctx, "other", key.comic, key.client, 0, 1); active {
		t.Fatal("used another reader's lease")
	}
	other := readingSessionKey{"other", key.comic, key.client}
	readerSessions.touch(other)
	defer readerSessions.end(other)
	if _, n := WarmupDrive115Pages(ctx, other.owner, key.comic, key.client, 0, 1); n != 0 {
		t.Fatal("private library access was not rechecked")
	}
	driveReadSlots <- struct{}{}
	n := warm(0, 1)
	<-driveReadSlots
	if n != 0 || fake.opens != 0 {
		t.Fatal("warmed while drive busy or scope invalid")
	}
	if warm(0, 50) != 2 || warm(0, 2) != 2 || fake.opens != 2 || s.CachedPageFile(key.comic, 2) != nil {
		t.Fatalf("cache or two-page bound lost: opens=%d", fake.opens)
	}
	if _, err := archive.StatThumbnail(archive.ThumbnailCacheName(key.comic)); !os.IsNotExist(err) {
		t.Fatal("preheating wrote a cover")
	}
	file, err := s.pageFile(ctx, key.comic, 1)
	if err != nil || fake.opens != 2 {
		t.Fatalf("foreground repeated the cloud read: %v", err)
	}
	if data, err := os.ReadFile(file.Path); err != nil || !bytes.Equal(data, pixels[1]) {
		t.Fatal("wrong warmed image")
	}
	fake.account = "other"
	if warm(0, 2) != 0 {
		t.Fatal("reused a different account's cache")
	}
	fake.account = "100"
	for _, name := range []string{"file.rar", "file.7z", "file.pdf"} {
		if _, err := store.DB().Exec(`UPDATE Comic SET relativePath=? WHERE id=?`, name, key.comic); err != nil {
			t.Fatal(err)
		}
		if warm(2, 1) != 0 || fake.opens != 2 {
			t.Fatalf("attempted whole-file warmup for %s", name)
		}
	}
	if _, err := store.DB().Exec(`UPDATE Comic SET relativePath='A.cbz'; UPDATE Drive115File SET revision='new', pages='', layout=''`); err != nil {
		t.Fatal(err)
	}
	if warm(0, 1) != 0 || fake.opens != 2 {
		t.Fatal("a replacement reused the old index or page")
	}
}

func TestDrive115WarmupFolderSharedRead(t *testing.T) {
	s, fake, key, _ := warmupFixture(t, true)
	ctx := context.Background()
	original := s.openBlob
	s.openBlob = func(ctx context.Context, spec drive115.FileSpec) (driveBlob, error) {
		if len(driveReadSlots) != 1 || len(pageExtractSlots) != 0 {
			t.Fatal("warmup didn't leave foreground capacity")
		}
		f, err := s.file(key.comic)
		if err != nil {
			t.Fatal(err)
		}
		if _, own := reservePageFile(pageFileKey(drivePageDirectory(f), 0)); own {
			t.Fatal("foreground would duplicate warmup")
		}
		if _, n := WarmupDrive115Pages(ctx, key.owner, key.comic, key.client, 0, 1); n != 0 {
			t.Fatal("warmup queued behind itself")
		}
		return original(ctx, spec)
	}
	if _, n := WarmupDrive115Pages(ctx, key.owner, key.comic, key.client, 0, 2); n != 1 || fake.opens != 1 {
		t.Fatalf("expected just the remaining image, ready=%d opens=%d", n, fake.opens)
	}
}

func TestDrive115WarmupStopsOnCancelCloseOrRefusal(t *testing.T) {
	s, fake, key, _ := warmupFixture(t, false)
	ctx := context.Background()
	if _, err := s.pages(ctx, key.comic); err != nil {
		t.Fatal(err)
	}
	original := s.openBlob
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	s.openBlob = func(ctx context.Context, spec drive115.FileSpec) (driveBlob, error) {
		cancel()
		return original(ctx, spec)
	}
	if _, n := WarmupDrive115Pages(child, key.owner, key.comic, key.client, 1, 2); n != 0 || s.CachedPageFile(key.comic, 1) != nil {
		t.Fatal("cancelled request published a speculative page")
	}
	s.openBlob = original
	if _, err := s.pageFile(ctx, key.comic, 1); err != nil {
		t.Fatal(err)
	}
	var refused driveRefusal
	s.Cache = drive115.NewCacheWithTransport(t.TempDir(), 8<<20, &refused)
	s.openBlob = func(ctx context.Context, spec drive115.FileSpec) (driveBlob, error) {
		spec.URL = func(context.Context) (string, error) { return "https://files.115cdn.net/fixture", nil }
		return s.Cache.Open(ctx, spec)
	}
	if _, n := WarmupDrive115Pages(ctx, key.owner, key.comic, key.client, 2, 2); n != 0 || !s.downloadsPaused() || refused.calls != 1 {
		t.Fatal("did not preserve remote refusal pause")
	}
	s.openBlob = original
	before := fake.opens
	if _, n := WarmupDrive115Pages(ctx, key.owner, key.comic, key.client, 2, 1); n != 0 || fake.opens != before {
		t.Fatal("retried during pause")
	}
	s.Cache = nil
	s.openBlob = func(ctx context.Context, spec drive115.FileSpec) (driveBlob, error) {
		readerSessions.end(key)
		return original(ctx, spec)
	}
	if active, n := WarmupDrive115Pages(ctx, key.owner, key.comic, key.client, 2, 2); active || n != 0 || fake.opens != before+1 {
		t.Fatal("continued work after closing the tab")
	}
	if active, _ := WarmupDrive115Pages(ctx, key.owner, key.comic, key.client, 2, 1); active || fake.opens != before+1 {
		t.Fatal("late request reopened a closed lease")
	}
}
