package store

import "testing"

func TestEbookScanItemsRespectIncrementalScope(t *testing.T) {
	setupTestDB(t)
	countExec(t, `INSERT INTO Comic(id,title,filename,type,pageCount) VALUES
		('old','旧册','旧册.epub','comic',8),('new','新增','新增.EPUB','comic',12),
		('zip','漫画','漫画.cbz','comic',5),('other','另一册','另一册.azw3','novel',3)`)
	for _, tc := range []struct {
		ids  []string
		want int
	}{{nil, 3}, {[]string{}, 0}, {[]string{"zip"}, 0}, {[]string{"new", "zip", "new"}, 1}} {
		items, err := EbookScanItems(tc.ids)
		if err != nil || len(items) != tc.want || (tc.want == 1 && items[0].ID != "new") {
			t.Fatalf("ids=%v got=%+v err=%v", tc.ids, items, err)
		}
	}
}

func TestComicSearchIndexUpgradeAndIncrementalUpdates(t *testing.T) {
	setupTestDB(t)
	countExec(t, `INSERT INTO Comic(id,title,author,filename,libraryId,seriesName) VALUES
		('visible','夜行山海图鉴','Lin','漫画/一.cbz','a','时光列车'),
		('other','夜行山海图鉴','Wu','漫画/二.cbz','a',''),
		('private','夜行山海图鉴','Lin','漫画/三.cbz','b','时光列车')`)
	check := func(query, want string) {
		t.Helper()
		got, err := GetAllComics(ComicListOptions{LibraryIDs: []string{"a"}, FilterLibraryIDs: true, Search: query, Page: 1, PageSize: 10})
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && got.Total == 0 {
			return
		}
		if got.Total != 1 || len(got.Comics) != 1 || got.Comics[0].ID != want {
			t.Fatalf("%q: total=%d, want only %q", query, got.Total, want)
		}
	}
	check("山海图  LIN", "visible")
	if changed, err := EnsureComicSearchIndex(); err != nil || !changed {
		t.Fatalf("first upgrade: changed=%v err=%v", changed, err)
	}
	check("山海图　LIN", "visible")
	check("光列车 海", "visible")
	check("图鉴 wu", "other")
	check("山海图 missing", "")
	check(`a"b:*`, "")
	countExec(t, `UPDATE Comic SET seriesName='漫漫长夜',title='漫漫回家路' WHERE id='visible'`)
	check("时光列车", "")
	check("漫回家 长夜", "visible")
	countExec(t, `INSERT INTO Comic(id,title,author,filename,libraryId) VALUES('new','海边的猫','林','猫.cbz','a')`)
	check("边的猫", "new")
	countExec(t, `DELETE FROM Comic WHERE id='new'`)
	check("边的猫", "")
	if changed, err := EnsureComicSearchIndex(); err != nil || changed {
		t.Fatalf("healthy index rebuilt: changed=%v err=%v", changed, err)
	}
	countExec(t, `DROP TRIGGER Comic_ai_fts`)
	if changed, err := EnsureComicSearchIndex(); err != nil || !changed {
		t.Fatalf("missing trigger: changed=%v err=%v", changed, err)
	}
	check("漫回家  lin", "visible")
}
