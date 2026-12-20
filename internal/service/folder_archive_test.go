package service

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestNumberedArchiveWithCover(t *testing.T) {
	names := []string{"cover.png", "书/000放料/a.png", "书/000预告/b.png", "书/001初见/a.png", "书/002序章/a.png", "书/003套话五品/cover.png", "书/003套话五品/1.png", "书/004取回一切/a.png"}
	got := layoutFromImages(names)
	if !got.Numbered || len(got.Units) != 6 || got.Units[0].StartPage != 1 || got.Units[4].PageCount != 2 || got.TotalPages != 8 {
		t.Fatalf("lost range: %+v", got)
	}
	file := filepath.Join(t.TempDir(), "书.zip")
	createTestZip(t, file, names)
	works := BuildWorksFromComicList([]store.ComicListItem{{ID: "disk", Title: "书", Filename: "书.zip", RelativePath: "书.zip"}}, WorkBuildOptions{
		ProbeInternalArchive: true, ResolveComicPath: func(store.ComicListItem) (string, bool) { return file, true },
	})
	want := []string{"第0话 放料", "第0话 预告", "第1话 初见", "第2话 序章", "第3话 套话五品", "第4话 取回一切"}
	if len(works) != 1 || !slices.Equal(unitLabels(works[0].Units), want) || works[0].PageCount != 8 {
		t.Fatalf("disk layout: %+v", works)
	}
	for _, pages := range [][]string{
		{"cover.png", "01/a.png", "05/a.png"}, {"01/a.png", "loose.png", "02/a.png"},
		{"2024年/1.jpg", "2025年/1.jpg"}, {"01章/1.jpg", "02章/1.jpg", "01章/2.jpg"},
		{"01/1.jpg", "02/番外/1.jpg", "02/2.jpg"}, {"01/1.jpg", "02/1.jpg", "附录/2.jpg"},
	} {
		if result := layoutFromImages(pages); result.Numbered {
			t.Fatalf("unexpected number inference: %+v", result)
		}
	}
}

func TestNumberedArchiveOfflineUpgrade(t *testing.T) {
	s, fake, source := newDriveFixture(t)
	names := []string{"cover.jpg", "大奉打更人/354书院震惊/1.jpg", "大奉打更人/355混入其中/1.jpg", "大奉打更人/355混入其中/2.jpg", "大奉打更人/356套话五品/1.jpg", "大奉打更人/357暴徒/1.jpg", "大奉打更人/358亦真亦假/1.jpg"}
	fake.data = parityZip(t, names)
	f := publishParityBook(t, s, fake, source, "大奉打更人.zip")
	layout := archiveLayout{IndexVersion: 2, TotalPages: len(names), Units: []archiveUnit{
		{Title: "356套话五品", DisplayLabel: "356套话五品", Path: "大奉打更人/356套话五品", StartPage: 4, PageCount: 1, CoverPage: 4},
		{Title: "正文 1", DisplayLabel: "正文 1", Path: "/body/1", StartPage: 1, PageCount: 3, CoverPage: 1},
		{Title: "正文 2", DisplayLabel: "正文 2", Path: "/body/5", StartPage: 5, PageCount: 2, CoverPage: 5},
	}}
	data, err := json.Marshal(layout)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SaveDrive115Layout(f, string(data), names, true); err != nil {
		t.Fatal(err)
	}
	if err = PersistDetectedWorksForLibraries([]string{source.LibraryID}); err != nil {
		t.Fatal(err)
	}
	before := driveBooks(t, source.LibraryID)[0]
	if len(before.Units) != 3 {
		t.Fatal(before.Units)
	}
	var body, chapter string
	for _, u := range before.Units {
		if u.StartPage == 1 {
			body = u.ID
		} else if u.StartPage == 4 {
			chapter = u.ID
		}
	}
	if err = store.SaveWorkUnitTitles([]store.WorkUnitTitle{{UnitID: chapter, WorkID: before.ID, Title: "手工标题"}}); err != nil {
		t.Fatal(err)
	}
	db := store.DB()
	if _, err = db.Exec(`INSERT OR IGNORE INTO WorkRevision(scope,revision) VALUES('folder-grouping-v1',1);
		INSERT INTO User(id,username,password,role) VALUES('reader','reader','','user')`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO UserWorkProgress(userId,workId,unitId,comicId,relativePage,absolutePage,clientSessionId,lastSequence) VALUES('reader',?,?,?,2,3,'offline',17)`, before.ID, body, f.ComicID); err != nil {
		t.Fatal(err)
	}
	if err = EnsureFolderGrouping(); err != nil {
		t.Fatal(err)
	}
	after := driveBooks(t, source.LibraryID)[0]
	if len(after.Units) != 5 || after.Units[2].ID != chapter || after.Units[2].DisplayLabel != "第356话 套话五品" || after.Units[3].StartPage != 5 {
		t.Fatal(after.Units)
	}
	progress, err := store.GetUserWorkProgress("reader", before.ID)
	if err != nil || progress == nil || progress.AbsolutePage != 3 || progress.UnitID != after.Units[1].ID || progress.RelativePage != 1 || progress.LastSequence != 17 || progress.ClientSessionID != "offline" {
		t.Fatal(progress, err)
	}
	applyWorkCursor(&after, *progress)
	if after.ContinueUnitID != after.Units[1].ID || after.ContinuePage != 3 {
		t.Fatal("resume page mismatch")
	}
	stored, err := store.Drive115Pages(f)
	if err != nil || !slices.Equal(stored, names) {
		t.Fatal(stored, err)
	}
	check := func() int {
		var revision int
		if err := db.QueryRow(`SELECT st.revision FROM WorkShelfState st JOIN WorkShelf s USING(libraryId) WHERE st.ready=1 AND s.workId=? AND json_array_length(s.unitData)=5 AND instr(s.unitText,'第356话 套话五品')>0`, before.ID).Scan(&revision); err != nil {
			t.Fatal(err)
		}
		return revision
	}
	rev := check()
	if err = EnsureFolderGrouping(); err != nil || check() != rev || fake.opens != 0 {
		t.Fatal("unexpected reindex or drive read", err, fake.opens)
	}
}
