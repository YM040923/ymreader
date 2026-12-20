package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
)

func TestOrphanThumbnailShards(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	old := time.Now().Add(-2 * orphanCacheMinAge)
	valid := map[string]struct{}{"still_here": {}}
	var keep []string
	for _, id := range []string{"gone", "still_here", "series_1", "work_1", "group_1", "recent"} {
		name := archive.ThumbnailCacheName(id)
		if err := archive.SaveThumbnail(name, []byte("cached")); err != nil {
			t.Fatal(err)
		}
		path, _, err := archive.ResolveThumbnail(name)
		if err != nil {
			t.Fatal(err)
		}
		if id != "recent" {
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
		if id != "gone" {
			keep = append(keep, path)
		}
	}
	for _, name := range []string{"lost_300x400.webp", "lost_notes.webp", "lost_300x400.jpg", "work_2_300x400.webp"} {
		path := filepath.Join(config.GetThumbnailsDir(), name)
		if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		if name != "lost_300x400.webp" {
			keep = append(keep, path)
		}
	}
	if got := cleanupOrphanThumbnails(valid); got != 2 {
		t.Fatalf("removed %d, want 2", got)
	}
	for _, path := range keep {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProtectedCacheOwner(t *testing.T) {
	protected := []string{"work_6be280cc44f9532624a5", "group_13", "series_ser_123"}
	for _, owner := range protected {
		if !protectedCacheOwner(owner) {
			t.Fatalf("protectedCacheOwner(%q) = false, want true", owner)
		}
	}
	if protectedCacheOwner("a0e5bb105cc9") {
		t.Fatal("comic cache owner must not be protected")
	}
}

func TestThumbnailCacheOwnerID(t *testing.T) {
	cases := map[string]string{
		"abc123_300x400.webp":                    "abc123",
		"legacy_id_with_underscore_300x400.webp": "legacy_id_with_underscore",
		"group_13_300x400.webp":                  "group_13",
		"series_ser_123_300x400.webp":            "series_ser_123",
		"invalid.webp":                           "",
	}
	for name, want := range cases {
		if got := thumbnailCacheOwnerID(name); got != want {
			t.Fatalf("thumbnailCacheOwnerID(%q)=%q, want %q", name, got, want)
		}
	}
}
