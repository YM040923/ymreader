package service

import (
	"github.com/nowen-reader/nowen-reader/internal/store"
	"reflect"
	"testing"
)

func TestFolderArchiveWholePageCoverage(t *testing.T) {
	for _, names := range [][]string{
		{"作品/Scene1 初见/1.jpg", "作品/Scene1 初见/2.jpg", "作品/Scene2/1.jpg"},
		{"01/1.jpg", "02/1.jpg", "03/1.jpg"},
	} {
		got := layoutFromImages(names)
		end := 0
		for _, u := range got.Units {
			if u.StartPage != end || u.PageCount == 0 {
				t.Fatalf("non-contiguous chapters: %+v", got)
			}
			end += u.PageCount
		}
		if len(got.Units) < 2 || end != len(names) {
			t.Fatalf("coverage: %+v", got)
		}
	}
	for _, names := range [][]string{{"01/1.jpg", "cover.jpg", "02/1.jpg"}, {"Scene1/1.jpg", "Scene2/2.jpg", "Scene1/3.jpg"}, {"images/1.jpg", "images/2.jpg"}} {
		if got := layoutFromImages(names); len(got.Units) != 0 || got.TotalPages != len(names) {
			t.Fatalf("unsafe expansion: %+v", got)
		}
	}
}

func TestFolderDriveChapterCopies(t *testing.T) {
	a := driveEditionItem("a", "书/Scene13 桃花运.cbz", driveSHAOne, 12)
	b := driveEditionItem("b", "书/Scene13 桃花运(1).cbz", driveSHAOne, 12)
	for _, tc := range []struct {
		hash  string
		count int
	}{{driveSHAOne, 1}, {driveSHATwo, 2}, {"", 2}} {
		b.DriveSHA1 = tc.hash
		work := driveEditionWork(t, []store.ComicListItem{b, a}, nil)
		view := ProjectEditions(work, "", b.ID)
		if view.ItemCount != tc.count || len(work.Units) != 2 || view.FileCount != 2 {
			t.Fatal(view)
		}
		if tc.count == 1 && (view.Units[0].Copies != 2 || view.Units[0].ComicID != b.ID) {
			t.Fatalf("explicit copy lost: %+v", view)
		}
	}
}

func TestMixedUnitOrderAndSupplements(t *testing.T) {
	var items []store.ComicListItem
	for _, name := range []string{"第57话 开开心心的返校日.cbz", "scene57 番外.cbz", "9·5 关于安达垣爱姬的调查报告.cbz", "第10话.zip", "第9话.cbz", "第9.05话.cbz", "35下 猪蹄的回忆.cbz", "35上 猪蹄的回忆.cbz", "Scene13 桃花运爆棚的暑假前.cbz", "Ch. 0039.5.cbz", "附 番外9 灭族.cbz", "作者寄语.cbz", "第9.5话 番外.cbz", "第12卷附赠番外.cbz", "Extras/Archive.601.cbz", "特别篇 租借男友政宗君.cbz", "后记.pdf", "特典.zip", "SP01.cbz"} {
		items = append(items, store.ComicListItem{ID: name, LibraryID: "lib", RelativePath: "作品/" + name, Filename: name})
	}
	works := BuildWorksFromComicList(items, WorkBuildOptions{})
	if len(works) != 1 || len(works[0].Units) != len(items) {
		t.Fatalf("expected 1 work and %d units: %d works", len(items), len(works))
	}
	main := []string{"第9话", "第9.05话", "第9.5话 关于安达垣爱姬的调查报告", "第10话", "第13话 桃花运爆棚的暑假前", "第35话（上） 猪蹄的回忆", "第35话（下） 猪蹄的回忆", "第39.5话", "第57话 开开心心的返校日"}
	if got := unitLabels(works[0].Units[:len(main)]); !reflect.DeepEqual(got, main) {
		t.Fatalf("order %q", got)
	}
	for index, u := range works[0].Units {
		if u.Supplement != (index >= len(main)) || u.SortIndex != index {
			t.Errorf("%s: %#v", u.DisplayLabel, u.Supplement)
		}
	}
	for _, s := range []string{"第12话 我们的番外是什么", "The Extraordinaries", "Specialist 5", "SPY×FAMILY", "第9.5话 初遇"} {
		if isSupplementLabel(s) {
			t.Errorf("false supplement: %s", s)
		}
	}
}
