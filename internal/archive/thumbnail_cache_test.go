package archive

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/config"
)

func flatThumbnail(t *testing.T, name, value string) string {
	t.Helper()
	dir := config.GetThumbnailsDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRepairAnimatedThumbnail(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	backup := zeroLengthAnimatedWebP(t)
	want := bytes.Clone(backup)
	binary.LittleEndian.PutUint32(want[4:], uint32(len(want)-8))
	for _, name := range []string{"comic_160x56.webp", "work_book_160x56.webp"} {
		path := flatThumbnail(t, name, string(backup))
		if name == "comic_160x56.webp" {
			var err error
			path, _, err = ResolveThumbnail(name)
			if err != nil {
				t.Fatal(err)
			}
		}
		other := flatThumbnail(t, ThumbnailOwner(name)+"_20x28.webp", "manual")
		before, err := StatThumbnail(name)
		if err != nil {
			t.Fatal(err)
		}
		if changed, err := RepairAnimatedThumbnail(name, backup, 2); !changed || err != nil {
			t.Fatalf("repair %s: %v, %v", name, changed, err)
		}
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, want) {
			t.Fatalf("not repaired at original path: %v", err)
		}
		if changed, err := RepairAnimatedThumbnail(name, backup, 2); changed || err != nil {
			t.Fatalf("stale backup applied twice: %v, %v", changed, err)
		}
		info, err := StatThumbnail(name)
		if err != nil || info.ModTime().Unix() <= before.ModTime().Unix() {
			t.Fatalf("URL version did not advance: %v", err)
		}
		if _, resolved, err := ResolveThumbnail(name); err != nil || !resolved.ModTime().Equal(info.ModTime()) {
			t.Fatalf("stale metadata at resolve: %v", err)
		}
		if data, err := ReadThumbnail(name); err != nil || !bytes.Equal(data, want) {
			t.Fatalf("stale thumbnail: %v", err)
		}
		if data, err := os.ReadFile(other); err != nil || string(data) != "manual" {
			t.Fatalf("other size affected: %v", err)
		}
	}
}

func TestRepairAnimatedThumbnailWithTrailingLength(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	name := "work_book_160x56.webp"
	want := zeroLengthAnimatedWebP(t)
	raw := binary.LittleEndian.AppendUint32(bytes.Clone(want), uint32(len(want)-8))
	binary.LittleEndian.PutUint32(want[4:], uint32(len(want)-8))
	path := flatThumbnail(t, name, string(raw))
	if changed, err := RepairAnimatedThumbnail(name, raw, 2); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, want) {
		t.Fatal("frame data changed", err)
	}
}

func TestRepairAnimatedThumbnailSkipsUnrelated(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	name := "series_book_160x56.webp"
	backup := zeroLengthAnimatedWebP(t)
	manual := bytes.Repeat([]byte{'x'}, len(backup))
	path := flatThumbnail(t, name, string(manual))
	if changed, err := RepairAnimatedThumbnail(name, backup, 2); changed || err != nil {
		t.Fatalf("replaced a newer cover: %v, %v", changed, err)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, manual) {
		t.Fatalf("manual cover changed: %v", err)
	}
	flatThumbnail(t, name, string(backup))
	if changed, err := RepairAnimatedThumbnail(name, backup, 3); changed || err == nil {
		t.Fatal("accepted a missing whole frame")
	}
	bad := backup[:len(backup)-1]
	flatThumbnail(t, name, string(bad))
	if changed, err := RepairAnimatedThumbnail(name, bad, 2); changed || err == nil {
		t.Fatal("accepted truncated cache")
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, bad) {
		t.Fatalf("truncated cache modified: %v", err)
	}
}

func TestThumbnailConcurrentMigration(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	for _, name := range []string{ThumbnailCacheName("comic_1"), WorkCoverCacheName("book"), SeriesCoverCacheName("book")} {
		flat := flatThumbnail(t, name, "custom")
		if _, err := StatThumbnail(name); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(flat); err != nil {
			t.Fatal("stat migrated a cover")
		}
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if data, err := ReadThumbnail(name); err != nil || string(data) != "custom" {
					t.Errorf("concurrent read: %q %v", data, err)
				}
			}()
		}
		wg.Wait()
		if _, err := os.Stat(flat); !os.IsNotExist(err) {
			t.Fatalf("not migrated: %v", err)
		}
		flatThumbnail(t, name, "stale")
		if data, err := ReadThumbnail(name); err != nil || string(data) != "custom" {
			t.Fatalf("flat shadowed shard: %q %v", data, err)
		}
	}
	ClearWorkCoverCache("book")
	if _, err := StatThumbnail(WorkCoverCacheName("book")); err == nil {
		t.Fatal("work cache survived clear")
	}
	if _, err := StatThumbnail(SeriesCoverCacheName("book")); err != nil {
		t.Fatal("series removed with work")
	}
}

func TestThumbnailBatchClear(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	name := ThumbnailCacheName("book")
	for _, item := range []string{name, WorkCoverCacheName("book"), SeriesCoverCacheName("book"), ThumbnailCacheName("book_extra")} {
		if err := SaveThumbnail(item, []byte("new")); err != nil {
			t.Fatal(err)
		}
	}
	flatThumbnail(t, name, "old")
	flatThumbnail(t, "book.webp", "legacy")
	if n := ClearComicThumbnails(map[string]struct{}{"book": {}}); n != 3 {
		t.Fatalf("removed %d, want 3", n)
	}
	if _, err := StatThumbnail(name); err == nil {
		t.Fatal("stale cache survived batch clear")
	}
	if n := ClearComicThumbnails(nil); n != 1 {
		t.Fatalf("removed %d, want 1", n)
	}
	for _, item := range []string{WorkCoverCacheName("book"), SeriesCoverCacheName("book")} {
		if _, err := StatThumbnail(item); err != nil {
			t.Fatal(err)
		}
	}
}

func TestThumbnailMergeAndClear(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	src, dst := ThumbnailCacheName("a"), ThumbnailCacheName("b")
	if err := SaveThumbnail(src, []byte("new")); err != nil {
		t.Fatal(err)
	}
	flatThumbnail(t, src, "old")
	flatThumbnail(t, "a_15x17.webp", "small")
	flatThumbnail(t, "a_22x23.webp", "source")
	flatThumbnail(t, "b_22x23.webp", "target")
	keep := []string{flatThumbnail(t, "a_b_15x17.webp", "other"), flatThumbnail(t, "a_notes.webp", "notes"), flatThumbnail(t, "a_15x17.txt", "other")}
	MigrateThumbnailCache("a", "b")
	for name, want := range map[string]string{dst: "new", "b_15x17.webp": "small", "b_22x23.webp": "target"} {
		if got, err := ReadThumbnail(name); err != nil || string(got) != want {
			t.Fatalf("merge %s: %q %v", name, got, err)
		}
	}
	if _, err := StatThumbnail(src); err == nil {
		t.Fatal("source resurrected")
	}
	flatThumbnail(t, "a.webp", "unsized")
	if data, err := ReadThumbnail(src); err != nil || string(data) != "unsized" {
		t.Fatalf("legacy: %q %v", data, err)
	}
	ClearThumbnailCache("a")
	for _, path := range keep {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
}
