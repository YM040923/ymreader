package store

import (
	"fmt"
	"strings"
	"testing"
)

func TestWorkPageComicsBatchesAndScopesIDs(t *testing.T) {
	setupTestDB(t)
	createTestLibrary(t, "allowed", "Allowed", "private", true)
	createTestLibrary(t, "other", "Other", "private", true)
	createTestUser(t, "reader", "reader", "user")
	if _, err := db.Exec(`WITH RECURSIVE files(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM files WHERE n < 503)
		INSERT INTO Comic(id,libraryId,filename,title) SELECT 'c'||n, CASE WHEN n=503 THEN 'other' ELSE 'allowed' END, n||'.pdf', 'Book' FROM files`); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 503)
	for i := range ids {
		ids[i] = fmt.Sprintf("c%d", i+1)
	}
	for _, user := range []string{"", "reader"} {
		items, err := GetWorkPageComics(ComicListOptions{ContentType: "comic", UserID: user, LibraryIDs: []string{"allowed"}, FilterLibraryIDs: true}, ids)
		if err != nil || len(items) != 502 {
			t.Fatalf("user=%q got %d items: %v", user, len(items), err)
		}
		seen := make(map[string]bool)
		for _, item := range items {
			if seen[item.ID] || item.LibraryID != "allowed" {
				t.Fatalf("unexpected item: %+v", item)
			}
			seen[item.ID] = true
		}
	}
}

func TestWorkShelfSeekAcrossEqualKeys(t *testing.T) {
	setupTestDB(t)
	if _, err := db.Exec(`INSERT INTO WorkShelfState(libraryId) VALUES ('seek')`); err != nil {
		t.Fatal(err)
	}
	var entries []WorkShelfEntry
	for i, date := range []string{"b", "a", "b", "b", "a", "c", "a", "a", "a"} {
		id := fmt.Sprint(i)
		entries = append(entries, WorkShelfEntry{ID: id, BaseTitle: "same", AddedAt: date, ComicIDs: []string{"c" + id}})
	}
	if err := ReplaceWorkShelf("seek", 1, entries); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sort string
		desc bool
		want string
	}{
		{"title", false, "012345678"},
		{"addedAt", false, "146780235"},
		{"addedAt", true, "502314678"},
	} {
		q := WorkShelfQuery{LibraryIDs: []string{"seek"}, Limit: 2, SortBy: tc.sort, Descending: tc.desc}
		var got string
		for q.Offset < len(entries) {
			page, err := GetWorkShelfPage(q)
			if err != nil || page == nil || page.Total != len(entries) || len(page.WorkIDs) != min(q.Limit, len(entries)-q.Offset) {
				t.Fatalf("%+v page=%+v err=%v", q, page, err)
			}
			got += strings.Join(page.WorkIDs, "")
			q.Offset += q.Limit
			q.After = page.Next
			if (q.After != nil) != (q.Offset < len(entries)) {
				t.Fatalf("unexpected next cursor at %d: %+v", q.Offset, page.Next)
			}
		}
		if got != tc.want {
			t.Fatalf("%+v: got %s", tc, got)
		}
	}
}

func TestWorkShelfLookupsUseIndexes(t *testing.T) {
	setupTestDB(t)
	ids := make([]string, 240)
	for i := range ids {
		ids[i] = fmt.Sprintf("comic-%d", i)
	}
	for _, tc := range []struct {
		name, query, expect string
		args                []any
	}{
		{"page", `SELECT workId, comicIds FROM WorkShelf WHERE libraryId = ? ORDER BY position LIMIT ? OFFSET ?`, "WorkShelf_library_idx", []any{"lib", 24, 936}},
		{"directory", `SELECT workId FROM WorkShelf WHERE libraryId=? AND directory=? ORDER BY position LIMIT ?`, "WorkShelf_directory_idx", []any{"lib", "作品", 24}},
		{"seekTitle", `SELECT workId, comicIds FROM WorkShelf WHERE libraryId IN (?) AND position > ? ORDER BY position LIMIT ?`, "WorkShelf_library_idx (libraryId=? AND position>?)", []any{"lib", 935, 24}},
		{"seekTie", `SELECT workId, comicIds FROM WorkShelf WHERE libraryId IN (?) AND addedAt = ? AND position > ? ORDER BY position LIMIT ?`, "WorkShelf_added_idx (libraryId=? AND addedAt=? AND position>?)", []any{"lib", "date", 935, 24}},
		{"seekOlder", `SELECT workId, comicIds FROM WorkShelf WHERE libraryId IN (?) AND addedAt < ? ORDER BY addedAt DESC, position LIMIT ?`, "WorkShelf_added_idx (libraryId=? AND addedAt<?)", []any{"lib", "date", 24}},
		{"path", `SELECT COUNT(*) FROM Comic WHERE COALESCE(libraryId, '') = ? AND COALESCE(NULLIF(relativePath, ''), filename) = ? AND id <> ?`, "Comic_resolved_path_idx", []any{"lib", "path", "id"}},
		{"files", `SELECT c.id, c.title, ucs.lastReadPage FROM ` + workPageSource(len(ids)) + ` LEFT JOIN UserComicState ucs ON ucs.comicId = c.id AND ucs.userId = ? WHERE c.type = 'comic'`, "(id=?)", append(anyStrings(ids), "reader")},
		{"scopedFiles", `SELECT c.id, c.title FROM ` + workPageSource(len(ids)) + ` WHERE c.type = 'comic' AND c.libraryId IN (?)`, "(id=?)", append(anyStrings(ids), "lib")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := db.Query("EXPLAIN QUERY PLAN "+tc.query, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var plan []string
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, detail)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			t.Log(plan)
			if !strings.Contains(strings.Join(plan, "\n"), tc.expect) {
				t.Fatalf("expected indexed lookup by %s", tc.expect)
			}
		})
	}
}
