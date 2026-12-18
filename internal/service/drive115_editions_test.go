package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

const (
	driveEditionLib = "d115_editions"
	driveSHAOne     = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	driveSHATwo     = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func driveEditionItem(id, path, sha string, pages int) store.ComicListItem {
	return store.ComicListItem{ID: "c115_" + id, LibraryID: driveEditionLib, Filename: path, RelativePath: path,
		Title: "同名", DriveSHA1: sha, PageCount: pages, FileSize: 100}
}

func driveEditionWork(t *testing.T, items []store.ComicListItem, choices map[string]string) Work {
	t.Helper()
	layouts := map[string]store.LibraryLayout{items[0].LibraryID: {Depth: 1}}
	works := BuildWorksFromComicList(items, WorkBuildOptions{Layouts: layouts, ProbeInternalArchive: true,
		ResolveComicPath: func(store.ComicListItem) (string, bool) { return "", false }})
	if len(works) != 1 {
		t.Fatalf("got %d works", len(works))
	}
	applyWorkEditions(works, items, layouts, choices)
	return works[0]
}

func TestDrive115EditionCopiesAndSelection(t *testing.T) {
	items := []store.ComicListItem{
		driveEditionItem("a", "书/01.cbz", driveSHAOne, 10),
		driveEditionItem("b", "书/01.cbz", strings.ToUpper(driveSHAOne), 10),
		driveEditionItem("c", "书/01.cbz", driveSHATwo, 17),
	}
	items[0].DriveUnavailable = true
	physical := driveEditionWork(t, items, nil)
	view := ProjectEditions(physical, "", "")
	if view.FileCount != 3 || view.ItemCount != 1 || view.PageCount != 10 || view.Units[0].ComicID != items[1].ID ||
		view.Units[0].Copies != 2 || len(view.Units[0].Editions) != 2 {
		t.Fatalf("default selection: %+v", view)
	}
	data, err := json.Marshal(view)
	if err != nil || strings.Contains(strings.ToLower(string(data)), driveSHAOne) || strings.Contains(string(data), `"copies":1`) {
		t.Fatalf("unexpected edition JSON: %s, %v", data, err)
	}
	stamp := "2026-01-02T00:00:00Z"
	items[2].LastReadAt, items[2].LastReadPage = &stamp, 16
	physical = driveEditionWork(t, items, nil)
	view = ProjectEditions(physical, "", "")
	if view.PageCount != 17 || view.ReadingStatus != "finished" || view.CompletedItemCount != 1 || view.Units[0].Copies != 0 {
		t.Fatalf("resume: %+v", view)
	}
	pinned := ProjectEditions(physical, "", items[0].ID)
	unit := pinned.Units[0]
	if unit.ComicID != items[0].ID || unit.Copies != 2 || pinned.ContinueUnitID != unit.ID || pinned.ContinuePage != 0 ||
		ProjectEditions(physical, unit.ID, items[2].ID).Units[0].ComicID != items[0].ID {
		t.Fatalf("explicit copy: %+v", pinned)
	}
	if len(physical.Units) != 3 || len(PhysicalComicIDs(physical)) != 3 || physical.PageCount != 37 || physical.ContinuePage != 16 ||
		len(ExpandEditionSelection(physical, []string{unit.ID})) != 1 {
		t.Fatalf("changed physical state or expanded write: %+v", physical)
	}
}

func TestDrive115EditionBoundaries(t *testing.T) {
	a := driveEditionItem("a", "书/甲/1.cbz", driveSHAOne, 10)
	b := driveEditionItem("b", a.RelativePath, driveSHAOne, 10)
	for _, other := range []store.ComicListItem{
		driveEditionItem("c", a.RelativePath, "", 10),
		driveEditionItem("d", a.RelativePath, strings.Repeat("z", 40), 10),
		driveEditionItem("e", "书/乙/1.cbz", driveSHAOne, 10),
		driveEditionItem("f", "书/甲/1(1).cbz", driveSHAOne, 10),
		driveEditionItem("g", "书/甲/1.CBZ", driveSHAOne, 10),
	} {
		work := driveEditionWork(t, []store.ComicListItem{a, b, other}, nil)
		if view := ProjectEditions(work, "", ""); view.ItemCount != 2 || view.PageCount != 20 {
			t.Fatalf("incorrect collision for %s: %+v", other.ID, view)
		}
	}
	pdf := driveEditionItem("p", "书/甲/1.pdf", driveSHATwo, 13)
	work := driveEditionWork(t, []store.ComicListItem{a, b, pdf}, nil)
	if v := ProjectEditions(work, "", pdf.ID); v.ItemCount != 1 || v.PageCount != 13 || len(v.Units[0].Editions) != 2 {
		t.Fatalf("cross-format projection: %+v", v)
	}
	choices := map[string]string{a.ID: "", b.ID: "manual", pdf.ID: "manual"}
	work = driveEditionWork(t, []store.ComicListItem{a, b, pdf}, choices)
	if v := ProjectEditions(work, "", pdf.ID); v.ItemCount != 2 || v.PageCount != 23 {
		t.Fatalf("split/binding ignored: %+v", v)
	}
	a.LibraryID, b.LibraryID = "local", "local"
	if v := ProjectEditions(driveEditionWork(t, []store.ComicListItem{a, b}, nil), "", ""); v.ItemCount != 2 {
		t.Fatalf("local copies folded: %+v", v)
	}
}

const driveChapterLayout = `{"TotalPages":6,"Units":[{"Path":"A/01","DisplayLabel":"01","StartPage":1,"PageCount":2},{"Path":"A/02","DisplayLabel":"02","StartPage":3,"PageCount":3}]}`

func TestDrive115EditionChapterIdentity(t *testing.T) {
	a := driveEditionItem("a", "书/合订.cbz", driveSHAOne, 0)
	b := driveEditionItem("b", a.RelativePath, driveSHAOne, 6)
	c := driveEditionItem("c", a.RelativePath, driveSHATwo, 6)
	d := driveEditionItem("d", a.RelativePath, driveSHAOne, 7)
	e := driveEditionItem("e", "书/另册.cbz", driveSHAOne, 6)
	a.DriveLayout, b.DriveLayout, e.DriveLayout = driveChapterLayout, driveChapterLayout, driveChapterLayout
	c.DriveLayout = strings.Replace(driveChapterLayout, "A/02", "B/02", 1)
	physical := driveEditionWork(t, []store.ComicListItem{a, b, c, d, e}, nil)
	view := ProjectEditions(physical, "", b.ID)
	// One shared chapter, two distinct 02 paths, a whole file and a second volume.
	if view.FileCount != 5 || view.ItemCount != 6 || view.PageCount != 9+7+6 {
		t.Fatalf("archive projection: %+v", view)
	}
	matched := 0
	for _, u := range view.Units {
		if u.ComicID == b.ID {
			matched++
			if u.Copies != 2 || (u.InternalPath == "A/01" && len(u.Editions) != 2) || (u.InternalPath == "A/02" && len(u.Editions) != 0) {
				t.Fatalf("wrong chapter matches: %+v", u)
			}
		}
	}
	if matched != 2 {
		t.Fatalf("pinned %d chapters", matched)
	}
}

func TestDrive115EditionShelfOrder(t *testing.T) {
	_, _, source := newDriveFixture(t)
	var books []store.Drive115Book
	for i, path := range []string{"合订.cbz", "合订.cbz", "短篇.pdf", "长篇.pdf"} {
		id := []string{"1", "2", "3", "4"}[i]
		books = append(books, store.Drive115Book{Drive115Object: store.Drive115Object{ID: id, Name: path, PickCode: id, Size: 100, SHA1: driveSHAOne}})
	}
	if _, err := store.ApplyDrive115Snapshot(context.Background(), source, books); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`UPDATE Drive115File SET layout=? WHERE remoteId IN ('1','2')`, driveChapterLayout); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`UPDATE Comic SET pageCount=CASE filename WHEN '短篇.pdf' THEN 5 WHEN '长篇.pdf' THEN 7 ELSE 6 END`); err != nil {
		t.Fatal(err)
	}
	works := driveBooks(t, source.LibraryID)
	var entries []store.WorkShelfEntry
	var middle string
	for _, w := range works {
		entries = append(entries, workShelfEntry(w))
		if len(w.Units) == 4 {
			middle = w.ID
		}
	}
	ids := []string{source.LibraryID}
	dirty, err := store.DirtyWorkShelves(ids)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceWorkShelf(source.LibraryID, dirty[source.LibraryID], entries); err != nil {
		t.Fatal(err)
	}
	page, err := store.GetWorkShelfPage(store.WorkShelfQuery{LibraryIDs: ids, SortBy: "pageCount", Limit: 3})
	if err != nil || page == nil || len(page.WorkIDs) != 3 || middle == "" || page.WorkIDs[1] != middle {
		t.Fatalf("expected 5, 6 (two copies with cover), 7: shelf=%+v, middle=%s, err=%v", page, middle, err)
	}
}
