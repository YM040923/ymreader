package archive

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestZipKindCacheIsInvalidatedOnReplacement(t *testing.T) {
	file := filepath.Join(t.TempDir(), "漫画.cbz")
	t.Cleanup(func() { ClearZipKindCache(file) })
	write := func(entry string, sec int64) {
		t.Helper()
		out, err := os.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(out)
		if _, err := w.Create(entry); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, time.Unix(sec, 0), time.Unix(sec, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	DetectType(file)
	zipKinds.Lock()
	_, cached := zipKinds.items[file]
	zipKinds.Unlock()
	if cached {
		t.Fatal("partial ZIP was cached")
	}
	write("META-INF/container.jpg", 100000)
	if DetectType(file) != TypeZip || DetectType(file) != TypeZip {
		t.Fatal("comic not detected")
	}
	write("META-INF/container.xml", 100005)
	if DetectType(file) != TypeEpub {
		t.Fatal("new signature not detected")
	}
	write("META-INF/container.jpg", 100005)
	ClearZipKindCache(file)
	if DetectType(file) != TypeZip {
		t.Fatal("explicit refresh retained stale type")
	}
}
