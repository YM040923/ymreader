package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/workmodel"
)

func countExec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func checkWorkCounts(t *testing.T, id string, works, files int) {
	t.Helper()
	w, u, f, err := GetLibraryWorkCounts(id)
	if err != nil || w != works || u != files || f != files {
		t.Fatalf("%s: got (%d,%d,%d), want (%d,%d,%d): %v", id, w, u, f, works, files, files, err)
	}
}

func countRevision(t *testing.T, id string) int64 {
	t.Helper()
	var revision int64
	if err := db.QueryRow(`SELECT revision FROM LibraryCountRevision WHERE libraryId = ?`, id).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	return revision
}

func TestLibraryCountsBeforeAndAfterMigration(t *testing.T) {
	if err := InitDB(testDBPath(t)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(CloseDB)
	db.SetMaxOpenConns(1)
	checkWorkCounts(t, "a", 0, 0)
	countExec(t, `INSERT INTO Comic(id,libraryId,filename,title) VALUES ('old','a','old.cbz','')`)
	checkWorkCounts(t, "a", 1, 1)
	countExec(t, `DELETE FROM Comic WHERE id = 'old'`)
	checkWorkCounts(t, "a", 0, 0)
	if err := RunMigrations(); err != nil {
		t.Fatal(err)
	}
	countExec(t, `INSERT INTO Comic(id,libraryId,filename,relativePath,title) VALUES
		('1','a','1','国漫\甲\第一季\第1话.cbz',''), ('2','a','2','国漫/甲/第2话.cbz',''),
		('3','a','3','国漫/乙.PDF',''), ('4','a','丙 第1卷.zip','  ',''),
		('5','a','5','丙 第2卷.cbz',''), ('6','a','6','../invalid','')`)
	countExec(t, `PRAGMA query_only = ON`)
	checkWorkCounts(t, "a", 3, 6)
	countExec(t, `PRAGMA query_only = OFF`)
	countExec(t, `UPDATE Comic SET filename = '丁.pdf' WHERE id = '4'`)
	checkWorkCounts(t, "a", 4, 6)
	countExec(t, `UPDATE Comic SET relativePath = '丙/第3话.zip' WHERE id = '4'`)
	checkWorkCounts(t, "a", 3, 6)
	countExec(t, `UPDATE Comic SET type = 'novel', contentType = 'comic' WHERE id = '3'`)
	checkWorkCounts(t, "a", 2, 6)
	countExec(t, `UPDATE Comic SET contentType = 'novel' WHERE id = '3'`)
	checkWorkCounts(t, "a", 2, 5)
	version := countRevision(t, "a")
	countExec(t, `UPDATE Comic SET lastReadPage = 4, totalReadTime = 10, filename = filename`)
	if countRevision(t, "a") != version {
		t.Fatal("progress invalidated counts")
	}
	countExec(t, `CREATE TEMP VIEW Comic AS SELECT * FROM unavailable_source`)
	checkWorkCounts(t, "a", 2, 5)
}

func TestLibraryCountsManualMergeMoveUndoAndRollback(t *testing.T) {
	setupTestDB(t)
	createTestLibrary(t, "a", "A", "public", true)
	createTestLibrary(t, "b", "B", "public", true)
	target := workmodel.StableWorkID("a", "甲")
	countExec(t, `INSERT INTO LogicalWork(id,libraryId,rootPath) VALUES (?, 'a', '甲'), ('manual','a','other'), ('stale','a','stale')`, target)
	checkWorkCounts(t, "a", 0, 0)
	countExec(t, `INSERT INTO Comic(id,libraryId,filename,title) VALUES
		('1','a','甲/第1话.cbz',''), ('2','a','甲/第2话.cbz',''), ('3','a','乙.cbz','')`)
	checkWorkCounts(t, "a", 2, 3)
	if err := SetWorkMemberships([]WorkMembershipEntry{{ComicID: "3", WorkID: target, LibraryID: "a"}}); err != nil {
		t.Fatal(err)
	}
	checkWorkCounts(t, "a", 1, 3)
	countExec(t, `UPDATE WorkMembership SET workId = 'manual'`)
	checkWorkCounts(t, "a", 2, 3)
	if err := UndoWorkOperation(WorkOperation{ID: "undo", Snapshot: []WorkMembershipSnapshot{{ComicID: "3", LibraryID: "a", WorkID: target}}}); err != nil {
		t.Fatal(err)
	}
	checkWorkCounts(t, "a", 1, 3)
	before := countRevision(t, "a")
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM Comic WHERE id = '3'`); err != nil {
		t.Fatal(err)
	}
	checkWorkCounts(t, "a", 1, 3)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if countRevision(t, "a") != before {
		t.Fatal("revision survived rollback")
	}
	countExec(t, `UPDATE WorkMembership SET libraryId = 'b'`)
	checkWorkCounts(t, "a", 2, 3)
	b := countRevision(t, "b")
	countExec(t, `UPDATE WorkMembership SET libraryId = 'a'`)
	if countRevision(t, "b") <= b {
		t.Fatal("old membership scope did not change")
	}
	checkWorkCounts(t, "a", 1, 3)
	if _, err := DeleteWorkMemberships([]string{"3"}); err != nil {
		t.Fatal(err)
	}
	checkWorkCounts(t, "a", 2, 3)
	countExec(t, `DELETE FROM Comic WHERE id = '1'`)
	checkWorkCounts(t, "a", 2, 2)
	checkWorkCounts(t, "b", 0, 0)
	countExec(t, `UPDATE Comic SET libraryId = 'b' WHERE id = '2'`)
	counts, err := GetLibraryCounts(map[string]string{"a": "comic", "b": "comic"})
	if err != nil || counts["a"] != (LibraryCounts{1, 1, 1, 1}) || counts["b"] != counts["a"] {
		t.Fatalf("move: %v, %v", counts, err)
	}
	countExec(t, `DELETE FROM Comic WHERE libraryId = 'a'`)
	checkWorkCounts(t, "a", 0, 0)
}

func TestLibraryCountsSingleConnectionAndPermissions(t *testing.T) {
	setupTestDB(t)
	db.SetMaxOpenConns(1)
	countExec(t, `DELETE FROM Library WHERE id = 'default'`)
	createTestUser(t, "reader", "reader", "user")
	createTestUser(t, "owner", "owner", "admin")
	createTestLibrary(t, "a", "A", "private", true)
	createTestLibrary(t, "b", "B", "public", true)
	createTestLibrary(t, "c", "C", "private", true)
	countExec(t, `UPDATE Library SET type = 'novel' WHERE id = 'a'`)
	countExec(t, `INSERT INTO library_root_paths(libraryId,rootPath) VALUES ('a','/second'),('a','/third')`)
	countExec(t, `INSERT INTO UserLibraryAccess(userId,libraryId,canManage) VALUES ('reader','a',1)`)
	countExec(t, `INSERT INTO Comic(id,libraryId,filename,title,type) VALUES ('1','a','a.txt','','novel'),('2','a','b.zip','','comic')`)
	checkWorkCounts(t, "a", 1, 1)
	all, err := GetAllLibraries()
	if err != nil || len(all) != 3 || len(all[0].RootPaths) != 3 || all[0].RootPaths[2] != "/third" {
		t.Fatalf("library paths: %v, %v", all, err)
	}
	libs, err := GetAccessibleLibrariesWithCount("reader")
	if err != nil || len(libs) != 2 || !libs[0].CanManage || libs[1].CanManage || libs[1].ComicCount != 0 {
		t.Fatalf("reader: %v, %v", libs, err)
	}
	if lib := libs[0]; lib.ComicCount != 2 || lib.WorkCount != 2 || lib.UnitCount != 2 || lib.FileCount != 2 {
		t.Fatalf("novels: %+v", lib)
	}
	libs, err = GetAccessibleLibrariesWithCount("owner")
	if err != nil || len(libs) != 3 || !libs[1].CanManage || !libs[2].CanManage {
		t.Fatalf("admin: %v, %v", libs, err)
	}
}

func TestLibraryCountsAccessibleLargeLibrary(t *testing.T) {
	setupTestDB(t)
	createTestUser(t, "reader", "reader", "user")
	createTestLibrary(t, "large", "Large", "private", true)
	countExec(t, `INSERT INTO UserLibraryAccess(userId,libraryId,canView) VALUES ('reader','large',1)`)
	countExec(t, `WITH RECURSIVE files(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM files WHERE n<9999)
		INSERT INTO Comic(id,libraryId,filename,title) SELECT n,'large',printf('Book%d/第%d话.cbz',n/10,n%10),'Book' FROM files`)
	read := func() {
		libs, err := GetAccessibleLibrariesWithCount("reader")
		if err != nil || len(libs) != 1 || libs[0].WorkCount != 1000 || libs[0].FileCount != 10000 {
			t.Fatalf("large counts: %v, %v", libs, err)
		}
	}
	start := time.Now()
	read()
	cold := time.Since(start)
	start = time.Now()
	for i := 0; i < 100; i++ {
		read()
	}
	t.Logf("GetAccessibleLibrariesWithCount: cold=%v, warm mean=%v", cold, time.Since(start)/100)
}

func TestLibraryCountsBoundAndDatabaseIsolation(t *testing.T) {
	for i := 0; i < 2; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			setupTestDB(t)
			countExec(t, `INSERT INTO Comic(id,libraryId,filename,title,type) VALUES ('1','same','a.cbz','',?)`, []string{"novel", "comic"}[i])
			checkWorkCounts(t, "same", i, i)
			if i == 1 {
				types := map[string]string{}
				for n := 0; n <= libraryCountCacheLimit; n++ {
					types[fmt.Sprint(n)] = "comic"
				}
				counts, err := GetLibraryCounts(types)
				if err != nil || len(counts) != len(types) || len(libraryCountCache.entries) > libraryCountCacheLimit {
					t.Fatalf("counts=%d cached=%d err=%v", len(counts), len(libraryCountCache.entries), err)
				}
			}
		})
	}
}
