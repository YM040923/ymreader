package handler

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestExportProgress(t *testing.T) {
	read := "2026-01-01T00:00:00Z"
	for _, tc := range []struct {
		item store.ComicListItem
		want int
	}{
		{store.ComicListItem{PageCount: 1, IsFavorite: true}, 0},
		{store.ComicListItem{PageCount: 10, LastReadAt: &read}, 10},
		{store.ComicListItem{PageCount: 10, LastReadPage: 9, LastReadAt: &read}, 100},
		{store.ComicListItem{PageCount: 10, LastReadPage: 20}, 100},
		{store.ComicListItem{PageCount: 0, ReadingStatus: "finished"}, 100},
		{store.ComicListItem{PageCount: -1, LastReadAt: &read}, 0},
	} {
		if got := exportProgress(tc.item); got != tc.want {
			t.Errorf("progress(%+v) = %d, want %d", tc.item, got, tc.want)
		}
	}
}

func TestExportVisibleReadingData(t *testing.T) {
	r := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	alice := createWorkTestUserSession(t, "alice", "session-alice")
	bob := createWorkTestUserSession(t, "bob", "session-bob")
	createWorkTestLibrary(t, "available", "可见", "private")
	createWorkTestLibrary(t, "hidden", "不可见", "private")
	for _, uid := range []string{"alice", "bob"} {
		if err := store.SetUserLibraryAccess(uid, []store.LibraryAccessReq{{LibraryID: "available", CanView: true}}); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string) {
		t.Helper()
		if _, err := store.DB().Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	// 501 个同名文件跨过一批，最后一个版本附带个人记录。
	exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<501)
		INSERT INTO Comic(id,libraryId,title,filename,pageCount,genre,lastReadPage,lastReadAt,isFavorite,totalReadTime,rating,readingStatus)
		SELECT printf('f%03d',i),'available','同名,漫画',i||'.cbz',10,'冒险',5,CURRENT_TIMESTAMP,1,999,5,'finished' FROM n`)
	exec(`INSERT INTO Comic(id,libraryId,title,filename,relativePath,genre)
		VALUES('hidden-book','hidden','hidden-title','hidden.cbz','hidden-dir/a.cbz','hidden-genre')`)
	exec(`INSERT INTO UserComicState(userId,comicId,lastReadPage,lastReadAt,isFavorite,totalReadTime,rating,readingStatus)
		VALUES('alice','f501',9,CURRENT_TIMESTAMP,1,42,4,'finished'), ('bob','f501',2,CURRENT_TIMESTAMP,0,7,2,'reading')`)
	exec(`INSERT INTO ReadingSession(userId,comicId,duration,startPage,endPage,endedAt)
		SELECT 'alice',id,2,0,1,CURRENT_TIMESTAMP FROM Comic WHERE libraryId='available'`)
	exec(`INSERT INTO ReadingSession(userId,comicId,duration) VALUES
		('alice','hidden-book',888),('bob','f501',77),('alice','f001',0)`)
	exec(`INSERT INTO Tag(name) VALUES('visible-tag'),('hidden-tag')`)
	exec(`INSERT INTO Category(name,slug) VALUES('visible-cat','visible-cat'),('hidden-cat','hidden-cat')`)
	exec(`INSERT INTO ComicTag SELECT c.id,t.id FROM Comic c CROSS JOIN Tag t
		WHERE t.name IN ('visible-tag','hidden-tag') AND (c.id='hidden-book' OR (c.id='f501' AND t.name='visible-tag'))`)
	exec(`INSERT INTO ComicCategory SELECT c.id,k.id FROM Comic c CROSS JOIN Category k
		WHERE k.slug IN ('visible-cat','hidden-cat') AND (c.id='hidden-book' OR (c.id='f501' AND k.slug='visible-cat'))`)
	exec(`INSERT INTO ReaderMark(userId,comicId,kind,id,payload,updatedAt) VALUES
		('alice','f501','comic','page:1','{"pageIndex":1,"note":"mine"}',1),
		('alice','f501','comic','page:2',NULL,2),
		('alice','f501','novel','n','{"note":"hidden-kind"}',1),
		('alice','hidden-book','comic','page:1','{"note":"hidden-note"}',1),
		('bob','f501','comic','page:1','{"note":"bob-note"}',1)`)

	get := func(token, path string) string {
		t.Helper()
		res := performAuthedRequest(r, http.MethodGet, "/api/export/"+path, nil, token)
		if res.Code != http.StatusOK || !strings.HasPrefix(res.Header().Get("Content-Disposition"), "attachment;") {
			t.Fatalf("%s: status %d, headers %v", path, res.Code, res.Header())
		}
		body := res.Body.String()
		if strings.Contains(body, "hidden") || (token == alice && strings.Contains(body, "bob-note")) {
			t.Fatalf("%s leaked private data", path)
		}
		return body
	}
	readCSV := func(token, path string) [][]string {
		t.Helper()
		body := get(token, "csv/"+path)
		if !strings.HasPrefix(body, "\uFEFF") {
			t.Fatal("missing UTF-8 BOM")
		}
		rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, "\uFEFF"))).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	type download struct {
		Version         string
		ExportedAt      string
		Comics          []store.ComicListItem
		TotalComics     int
		Tags            []store.TagWithCount
		Categories      []store.CategoryWithCount
		ReadingStats    store.ExportStats
		ReadingSessions []store.RecentSessionItem
		Bookmarks       []store.ExportBookmark
	}
	readJSON := func(token string) download {
		t.Helper()
		var d download
		if err := json.Unmarshal([]byte(get(token, "json")), &d); err != nil {
			t.Fatal(err)
		}
		if d.Version != "1.0" || d.ExportedAt == "" || d.Comics == nil || d.Tags == nil || d.Categories == nil || d.ReadingSessions == nil || d.Bookmarks == nil {
			t.Fatal("missing export metadata or arrays")
		}
		return d
	}

	d := readJSON(alice)
	if d.TotalComics != 501 || len(d.Comics) != 501 || len(d.ReadingSessions) != 502 {
		t.Fatalf("total=%d comics=%d sessions=%d", d.TotalComics, len(d.Comics), len(d.ReadingSessions))
	}
	seen := map[string]bool{}
	for _, item := range d.Comics {
		if seen[item.ID] || item.LibraryID != "available" {
			t.Fatalf("duplicate or inaccessible file: %s", item.ID)
		}
		seen[item.ID] = true
	}
	if d.Comics[0].Rating != nil || d.Comics[0].LastReadAt != nil || d.Comics[0].IsFavorite || d.Comics[500].TotalReadTime != 42 {
		t.Fatal("wrong personal state")
	}
	if len(d.Tags) != 1 || d.Tags[0].Count != 1 || len(d.Categories) != 1 || d.Categories[0].Count != 1 {
		t.Fatalf("unscoped counts: %+v %+v", d.Tags, d.Categories)
	}
	if len(d.Bookmarks) != 1 || d.Bookmarks[0].ComicID != "f501" || !strings.Contains(string(d.Bookmarks[0].Bookmark), "mine") {
		t.Fatalf("wrong bookmarks: %+v", d.Bookmarks)
	}
	s := d.ReadingStats
	if len(s.RecentSessions) != 50 || s.TotalReadTime != 1002 || s.TotalSessions != 501 || s.TotalComicsRead != 501 || len(s.GenreStats) != 1 || s.AvgPagesPerHour != 1800 {
		t.Fatalf("unexpected summary: %d recent, %d seconds, %d sessions, %d books, %v genres, %f pages/h", len(s.RecentSessions), s.TotalReadTime, s.TotalSessions, s.TotalComicsRead, s.GenreStats, s.AvgPagesPerHour)
	}
	rows := readCSV(alice, "sessions")
	if len(rows) != 503 || rows[1][4] != "" || rows[1][5] != "0" {
		t.Fatalf("incomplete sessions CSV: %d rows", len(rows))
	}
	for i, row := range rows[1:] {
		if row[1] != d.ReadingSessions[i].ComicID || (i > 0 && row[5] != "2") {
			t.Fatalf("wrong session: %v", row)
		}
	}
	rows = readCSV(alice, "comics")
	if len(rows) != 502 || rows[1][10] != "0" || rows[1][11] != "0" || rows[1][12] != "" || rows[1][13] != "否" {
		t.Fatalf("incorrect list or global state leaked: %d rows", len(rows))
	}
	last := rows[501]
	if last[0] != "f501" || last[6] != "comic" || last[10] != "100" || last[11] != "42" || last[12] != "4" || last[13] != "是" || last[18] != "冒险" {
		t.Fatalf("wrong personal CSV row: %v", last)
	}
	other := readJSON(bob)
	if len(other.ReadingSessions) != 1 || other.ReadingStats.TotalReadTime != 77 || len(other.Bookmarks) != 1 || !strings.Contains(string(other.Bookmarks[0].Bookmark), "bob-note") {
		t.Fatal("wrong account data")
	}
	if row := readCSV(bob, "comics")[501]; row[10] != "30" || row[11] != "7" || row[12] != "2" || row[13] != "否" {
		t.Fatalf("wrong second account row: %v", row)
	}

	if err := store.SetUserLibraryAccess("alice", nil); err != nil {
		t.Fatal(err)
	}
	empty := readJSON(alice)
	if empty.TotalComics != 0 || len(empty.Comics)+len(empty.Tags)+len(empty.Categories)+len(empty.Bookmarks)+len(empty.ReadingSessions)+len(empty.ReadingStats.RecentSessions) != 0 || empty.ReadingStats.TotalReadTime != 0 {
		t.Fatal("data still visible after access revoked")
	}
	if len(readCSV(alice, "comics")) != 1 || len(readCSV(alice, "sessions")) != 1 {
		t.Fatal("expected headers only without library access")
	}
	if _, err := store.NewReadingExport(""); err == nil {
		t.Fatal("anonymous export should be rejected")
	}
}
