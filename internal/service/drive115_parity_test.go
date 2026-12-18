package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func parityZip(t *testing.T, names []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i, name := range names {
		entry, err := w.CreateHeader(&zip.FileHeader{Name: name, NonUTF8: true})
		if err != nil {
			t.Fatal(err)
		}
		im := image.NewRGBA(image.Rect(0, 0, 12, 120))
		for y := 0; y < 120; y++ {
			for x := 0; x < 12; x++ {
				im.SetRGBA(x, y, color.RGBA{R: byte(13 + i*4), G: byte(y * 2), B: 35, A: 255})
			}
		}
		if err := png.Encode(entry, im); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func publishParityBook(t *testing.T, s *Drive115Service, fake *driveFixture, src store.Drive115Source, name string) store.Drive115File {
	t.Helper()
	obj := store.Drive115Object{ID: "37", Name: name, Size: int64(len(fake.data)), PickCode: "offline"}
	if _, err := s.publishBooks(context.Background(), &driveWalk{src: src, books: []store.Drive115Book{{Drive115Object: obj}}}); err != nil {
		t.Fatal(err)
	}
	f, err := s.file(driveBooks(t, src.LibraryID)[0].Units[0].ComicID)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestDrive115LegacyCBZReadAfterReload(t *testing.T) {
	for _, mode := range []string{"read.cbz", "prepare.cbz", "read.zip", "prepare.zip"} {
		t.Run(mode, func(t *testing.T) {
			s, fake, src := newDriveFixture(t)
			const main = "\xb5\xda001\xbb\xb0"
			const extra = "\xb7\xac\xcd\xe2 01 - extra episode"
			raw := []string{"cover.png", main + "/1.png", main + "/2.png", extra + "/01.png"}
			fake.data = parityZip(t, raw)
			f := publishParityBook(t, s, fake, src, "书/书 - Vol. 001"+filepath.Ext(mode))
			src.NeedsSync = false
			file := filepath.Join(t.TempDir(), "本地"+filepath.Ext(mode))
			if err := os.WriteFile(file, fake.data, 0600); err != nil {
				t.Fatal(err)
			}
			local, err := archive.NewReader(file)
			if err != nil {
				t.Fatal(err)
			}
			defer local.Close()
			names := archive.GetImageEntries(local)
			if !slices.Equal(names, []string{"cover.png", "第001话/1.png", "第001话/2.png", "番外 01 - extra episode/01.png"}) {
				t.Fatal(names)
			}
			legacy := archiveLayout{TotalPages: 4, Units: []archiveUnit{{Title: extra, DisplayLabel: extra, Path: extra, StartPage: 3, PageCount: 1, CoverPage: 3}}}
			old, _ := json.Marshal(legacy)
			if err := store.SaveDrive115Layout(f, string(old), raw, true); err != nil {
				t.Fatal(err)
			}
			before := driveBooks(t, src.LibraryID)[0]
			lost, err := store.Drive115Pages(f)
			if err != nil || !strings.Contains(lost[1], "\ufffd") || len(before.Units) != 1 {
				t.Fatalf("not the old encoding failure: %v %v", lost, err)
			}
			if _, err := local.ExtractEntry(lost[1]); err == nil {
				t.Fatal("lossy key unexpectedly resolved")
			}
			cover, _ := local.ExtractEntry(names[0])
			s.saveCover(f, cover)
			if !hasDriveCover(f.ComicID) {
				t.Fatal("initial thumbnail missing")
			}
			if strings.HasPrefix(mode, "prepare.") {
				if _, err = s.Prepare(src); err != nil {
					t.Fatal(err)
				}
				if p := waitDriveJob(t, s, src.LibraryID); p.Prepared != 1 || p.ChapterCovers != 2 || p.Failed != 0 || fake.opens != 1 {
					t.Fatalf("repair: %+v opens=%d", p, fake.opens)
				}
			}
			InvalidateAllCaches()
			for _, page := range []int{1, 2, 3, 0} {
				want, err := local.ExtractEntry(names[page])
				got, readErr := GetPageImage(f.ComicID, page)
				if err != nil || readErr != nil || !bytes.Equal(got.Data, want) {
					t.Fatalf("page %d: local=%v cloud=%v", page, err, readErr)
				}
				InvalidateAllCaches()
			}
			stored, err := store.Drive115Pages(f)
			after := driveBooks(t, src.LibraryID)[0]
			if err != nil || !slices.Equal(names, stored) || len(after.Units) != 2 || after.Units[1].ID != before.Units[0].ID || strings.Contains(after.Units[1].DisplayLabel, "\ufffd") {
				t.Fatalf("index=%v chapters=%+v", stored, after.Units)
			}
			localWork := BuildWorksFromComicList([]store.ComicListItem{{ID: "local", LibraryID: "disk", RelativePath: f.Name, Filename: f.Name, PageCount: 4}}, WorkBuildOptions{
				ProbeInternalArchive: true, ResolveComicPath: func(store.ComicListItem) (string, bool) { return file, true },
			})[0]
			if len(localWork.Units) != len(after.Units) {
				t.Fatalf("disk vs 115: %+v %+v", localWork.Units, after.Units)
			}
			for i, unit := range localWork.Units {
				other := after.Units[i]
				if unit.DisplayLabel != other.DisplayLabel || unit.StartPage != other.StartPage || unit.PageCount != other.PageCount || unit.CoverPage != other.CoverPage {
					t.Fatalf("different chapter: %+v %+v", unit, other)
				}
			}
			if mode == "prepare.cbz" || mode == "prepare.zip" {
				for _, unit := range localWork.Units {
					data, err := local.ExtractEntry(names[unit.StartPage])
					if err != nil {
						t.Fatal(err)
					}
					want, err := archive.CropChapterCover(data)
					got, cacheErr := archive.ReadThumbnail(archive.ChapterThumbnailName(f.ComicID, f.Revision, unit.StartPage))
					if err != nil || cacheErr != nil || !bytes.Equal(got, want) {
						t.Fatalf("different chapter image: %v %v", err, cacheErr)
					}
				}
			}
			applyWorkCursor(&after, store.UserWorkProgress{UnitID: before.Units[0].ID, ComicID: f.ComicID, AbsolutePage: 3})
			if after.ContinueUnitID != after.Units[1].ID || after.ContinuePage != 3 {
				t.Fatal("lost previous bonus cursor")
			}
			calls := fake.opens
			if _, err := GetPageImage(f.ComicID, 2); err != nil || fake.opens != calls {
				t.Fatal("hot page reopened archive", err)
			}
		})
	}
}

func TestDrive115LegacyFullVolume(t *testing.T) {
	for _, tc := range []struct {
		name, folder string
		pages, last  int
	}{
		{"单行本/单行本 - Vol. 001.cbz", "1 - \xc7\xe0\xb4\xba", 167, 18},
		{"短篇/第1话.zip", "\xb5\xda1\xbb\xb0 \xc7\xe0\xb4\xba", 55, 5},
	} {
		t.Run(filepath.Ext(tc.name), func(t *testing.T) {
			s, fake, src := newDriveFixture(t)
			names := make([]string, tc.pages)
			for i := range names {
				names[i] = fmt.Sprintf("%s/%03d.png", tc.folder, i)
			}
			fake.data = parityZip(t, names)
			f := publishParityBook(t, s, fake, src, tc.name)
			layout, _ := json.Marshal(archiveLayout{TotalPages: tc.pages})
			if err := store.SaveDrive115Layout(f, string(layout), names, false); err != nil {
				t.Fatal(err)
			}
			fp := filepath.Join(t.TempDir(), filepath.Base(tc.name))
			if err := os.WriteFile(fp, fake.data, 0600); err != nil {
				t.Fatal(err)
			}
			local, err := archive.NewReader(fp)
			if err != nil {
				t.Fatal(err)
			}
			defer local.Close()
			want := archive.GetImageEntries(local)
			cover, err := local.ExtractEntry(want[0])
			if err != nil {
				t.Fatal(err)
			}
			s.saveCover(f, cover)
			old, err := store.Drive115Pages(f)
			if err != nil || !hasDriveCover(f.ComicID) || len(old) != tc.pages {
				t.Fatal("legacy cover or index missing", err)
			}
			for _, name := range old {
				if !strings.ContainsRune(name, '\ufffd') {
					t.Fatal("expected a lossy legacy key")
				}
			}
			InvalidateAllCaches()
			for page := 0; page <= tc.last; page++ {
				data, err := local.ExtractEntry(want[page])
				got, readErr := GetPageImage(f.ComicID, page)
				if err != nil || readErr != nil || !bytes.Equal(got.Data, data) {
					t.Fatalf("page %d: disk=%v 115=%v", page, err, readErr)
				}
			}
			InvalidateAllCaches()
			got, err := GetComicPagesEx(f.ComicID)
			if err != nil || !slices.Equal(got.Entries, want) || !strings.Contains(want[0], "青春") {
				t.Fatal("different persisted page names", err)
			}
			before := fake.opens
			if _, err := GetPageImage(f.ComicID, tc.last); err != nil || fake.opens != before {
				t.Fatal("reopen did not use disk cache", err)
			}
		})
	}
}

func TestBookCoverChoosesEmbeddedBeforeFirstPage(t *testing.T) {
	for _, tc := range []struct {
		names []string
		want  int
	}{
		{[]string{"01.png", "02.jpg", "COVER.JPG"}, 2},
		{[]string{"作品/01.png", "作品/封面.jpg"}, 1},
		{[]string{"第一话/001.jpg", "第二话/cover.png"}, 0},
		{[]string{"第一话/001.jpg", "第二话/001.jpg"}, 0},
	} {
		if got := archive.ComicCoverPage(tc.names); got != tc.want {
			t.Fatal(tc.names, got, tc.want)
		}
	}
}

func TestDrive115ChapterCoverSlices(t *testing.T) {
	s, fake, src := newDriveFixture(t)
	names := []string{"cover.png"}
	for i := 1; i <= 50; i++ {
		names = append(names, fmt.Sprintf("第%03d话/01.png", i))
	}
	fake.data = parityZip(t, names)
	f := publishParityBook(t, s, fake, src, "长篇.zip")
	revision := func() int64 {
		var v int64
		if err := store.DB().QueryRow(`SELECT revision FROM WorkRevision WHERE scope=''`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	initial := revision()
	src.NeedsSync = false
	if _, err := s.Prepare(src); err != nil {
		t.Fatal(err)
	}
	if p := waitDriveJob(t, s, src.LibraryID); p.Prepared != 1 || p.Failed != 0 || p.ChapterCovers != 50 {
		t.Fatalf("progress=%+v", p)
	}
	seen := map[string]bool{}
	for _, u := range driveBooks(t, src.LibraryID)[0].Units {
		if seen[u.CoverURL] || !strings.Contains(u.CoverURL, fmt.Sprintf("?chapter=%d&", u.StartPage)) {
			t.Fatalf("not a chapter thumbnail: %+v", u)
		}
		seen[u.CoverURL] = true
	}
	updates := revision() - initial
	t.Logf("50 chapters: opens=%d global revision delta=%d", fake.opens, updates)
	if updates < 1 || updates >= 25 {
		t.Fatalf("expected batched cover notifications, revision delta=%d", updates)
	}
	if len(seen) != 50 || fake.opens != 1 || !hasDriveCover(f.ComicID) {
		t.Fatalf("covers=%d opens=%d", len(seen), fake.opens)
	}
	thumb, err := archive.ReadThumbnail(archive.ChapterThumbnailName(f.ComicID, f.Revision, 20))
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(thumb))
	if err != nil || img.Bounds().Dx() != 240 || img.Bounds().Dy() != 336 {
		t.Fatal("wrong crop dimensions", err)
	}
	r, g, _, _ := img.At(120, 168).RGBA()
	if r>>8 < 80 || r>>8 > 108 || g>>8 > 35 {
		t.Fatalf("not the top of chapter 20: %d %d", r>>8, g>>8)
	}
	before := fake.opens
	if _, err := s.Prepare(src); err != nil {
		t.Fatal(err)
	}
	if p := waitDriveJob(t, s, src.LibraryID); p.PrepareTotal != 0 || fake.opens != before {
		t.Fatal("hot covers needed another read")
	}
	archive.ClearThumbnailCache(f.ComicID)
	if _, err := archive.StatThumbnail(archive.ChapterThumbnailName(f.ComicID, f.Revision, 20)); !os.IsNotExist(err) {
		t.Fatal("clearing replaced archive left a stale chapter image")
	}
}

func TestPartialArchiveKeepsBodyPages(t *testing.T) {
	var names []string
	for i := 0; i < 166; i++ {
		name := fmt.Sprintf("%03d.jpg", i)
		if i >= 135 && i < 145 {
			name = "番外01~02 - extra episode/" + name
		}
		names = append(names, name)
	}
	layout := layoutFromImages(names)
	seen := make([]bool, len(names))
	for _, ch := range layout.Units {
		for i := ch.StartPage; i < ch.StartPage+ch.PageCount; i++ {
			if seen[i] {
				t.Fatal("overlapping page", i)
			}
			seen[i] = true
		}
	}
	if len(layout.Units) != 3 || slices.Contains(seen, false) {
		t.Fatalf("incomplete layout: %+v", layout)
	}
}
