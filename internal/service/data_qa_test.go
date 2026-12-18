package service

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func setupTestDB(t *testing.T) {
	t.Helper()
	tmp := t.TempDir() + "/test.db"
	t.Setenv("NOWEN_DB_PATH", tmp)
	if err := store.InitDB(tmp); err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	t.Cleanup(func() {
		store.CloseDB()
	})
}

func qaExec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := store.DB().Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func qaCheckInt(t *testing.T, query string, want int) {
	t.Helper()
	var got int
	if err := store.DB().QueryRow(query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: got %d, want %d, err=%v", query, got, want, err)
	}
}

func TestDataQAPageSourcesAndBoundedRescan(t *testing.T) {
	setupTestDB(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	file := filepath.Join(root, "local.cbz")
	for name, entries := range map[string][]string{"local.cbz": {"01.jpg", "02.jpg", "note.txt"}, "retry.zip": {"1.jpg"}} {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		for _, entry := range entries {
			if _, err := w.Create(entry); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	qaExec(t, `INSERT INTO Library(id,name,rootPath) VALUES ('local','local',?),('d115_test','remote','ym115://remote')`, root)
	qaExec(t, `INSERT INTO Drive115Library(libraryId,account,folder,folderName) VALUES ('d115_test','1','2','test')`)
	qaExec(t, `INSERT INTO Comic(id,filename,title,libraryId,pageCount,missingSince) VALUES
		('a','retry.zip','retry','local',-1,NULL), ('b','local.cbz','local','local',0,NULL),
		('c','gone.zip','gone','local',-1,datetime('now')), ('d','gone2.zip','gone2','local',0,datetime('now')),
		('e','other.txt','other','local',0,NULL), ('c115_f','local.cbz','legacy','local',0,NULL),
		('g','local.cbz','offline','d115_test',-1,NULL), ('h','local.cbz','pending','d115_test',0,NULL),
		('i','local.cbz','indexed','d115_test',0,NULL), ('j','ym115://dir/x.cbz','remote','local',0,NULL)`)
	qaExec(t, `INSERT INTO Drive115File(comicId,libraryId,remoteId,pickCode,sha1,stamp,revision,available,layout,pages) VALUES
		('g','d115_test','1','','',0,'1',0,'',''),('h','d115_test','2','','',0,'1',1,'',''),
		('i','d115_test','3','','',0,'1',1,'comic','["1.jpg"]')`)
	issues, err := ScanDataIssues()
	if err != nil {
		t.Fatal(err)
	}
	s := BuildSummary(issues)
	if s.Info != 3 || s.ByType["DRIVE115_INDEX_PENDING"] != 3 || s.ByType["PAGE_COUNT_NEGATIVE"] != 1 || s.TotalIssues != 4 || s.AutoFixable != 2 {
		t.Fatalf("summary=%+v issues=%+v", s, issues)
	}
	p, err := BuildFixPreview(nil, nil, true)
	if err != nil || p.TotalPlanned != 2 || len(p.Skipped) != 5 {
		t.Fatalf("preview=%+v err=%v", p, err)
	}
	qaCheckInt(t, `SELECT pageCount FROM Comic WHERE id='b'`, 0)
	r, err := TriggerPageCountRescan(1, false)
	if err != nil || r.Queued != 0 || r.Updated != 1 || r.ComicIDs[0] != "b" {
		t.Fatalf("rescan=%+v err=%v", r, err)
	}
	qaCheckInt(t, `SELECT pageCount FROM Comic WHERE id='b'`, 2)
	qaCheckInt(t, `SELECT pageCount FROM Comic WHERE id='a'`, -1)
	result, err := ExecuteFix(nil, []string{p.Plans[0].IssueID}, true)
	if err != nil || result.TotalExecuted != 1 || result.Executed[0].After != "1" || result.Executed[0].Action != p.Plans[0].Action {
		t.Fatalf("fix=%+v err=%v", result, err)
	}
	qaCheckInt(t, `SELECT COUNT(*) FROM Comic WHERE pageCount>0`, 2)
	after, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("source archive changed")
	}
}

func TestDataQASessionEvidenceAndRevalidation(t *testing.T) {
	setupTestDB(t)
	qaExec(t, `INSERT INTO Comic(id,filename,title,pageCount,totalReadTime) VALUES ('c','f.cbz','c',10,5000)`)
	now := time.Now().UTC()
	old := now.Add(-4 * time.Hour)
	qaExec(t, `INSERT INTO ReadingSession(id,comicId,startedAt,lastActiveAt,clientSessionId,duration,endedAt,endPage) VALUES
		(1,'c',datetime('now','-5 minutes'),NULL,'',0,NULL,0),
		(2,'c',?,?,'active',60,NULL,3),
		(3,'c',?,?,'stale',85,NULL,3),
		(4,'c','invalid',NULL,'',0,NULL,0),
		(5,'c',?,NULL,'',0,NULL,0),
		(6,'c',?,NULL,'',0,?,4),
		(7,'c',?,NULL,'',0,?,0),
		(8,'c',?,?,'tracked',0,?,4),
		(9,'c',?,NULL,'',12,NULL,0),
		(10,'c',?,NULL,'',0,?,4)`,
		old, now.Add(-time.Minute), old, old, old,
		old.Format("2006-01-02 15:04:05"), old.Add(3*time.Second).In(time.FixedZone("east", 8*3600)).Format(time.RFC3339),
		old, old, old, old, old.Add(time.Hour), old, old, old.Add(time.Second))
	issues, err := ScanDataIssues()
	if err != nil {
		t.Fatal(err)
	}
	if s := BuildSummary(issues); s.Info != 4 || s.TotalIssues != 2 || s.AutoFixable != 2 {
		t.Fatalf("summary=%+v issues=%+v", s, issues)
	}
	p, err := BuildFixPreview(nil, nil, true)
	if err != nil || p.TotalPlanned != 2 || p.Plans[0].EntityID != "5" || p.Plans[1].ExpectedVal != "3" {
		t.Fatalf("preview=%+v err=%v", p, err)
	}
	qaExec(t, `UPDATE ReadingSession SET lastActiveAt=?, duration=90 WHERE id=5`, now)
	if err := applyQAPlan(p.Plans[0]); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected stale plan to be rejected: %v", err)
	}
	r, err := ExecuteFix(nil, nil, true)
	if err != nil || r.TotalExecuted != 1 || len(r.Errors) != 0 || r.Executed[0].EntityID != "6" {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	qaCheckInt(t, `SELECT SUM(duration) FROM ReadingSession WHERE endedAt IS NULL`, 247)
	qaCheckInt(t, `SELECT totalReadTime FROM Comic`, 5000)
	qaCheckInt(t, `SELECT duration FROM ReadingSession WHERE id=6`, 3)
}

func TestDataQASessionAggregateRollback(t *testing.T) {
	setupTestDB(t)
	qaExec(t, `INSERT INTO Comic(id,filename,title,pageCount) VALUES ('c','book.cbz','c',10)`)
	qaExec(t, `INSERT INTO ReadingSession(comicId,startedAt,endedAt,duration,endPage)
		VALUES ('c','2020-01-01 00:00:00','2020-01-01T00:05:00Z',0,4)`)
	qaExec(t, `CREATE TRIGGER qa_reject BEFORE UPDATE OF totalReadTime ON Comic
		BEGIN SELECT RAISE(ABORT,'aggregate blocked'); END`)
	r, err := ExecuteFix(nil, nil, true)
	if err != nil || r.TotalExecuted != 0 || len(r.Errors) != 1 || r.Errors[0].Success {
		t.Fatalf("unexpected status: %+v %v", r, err)
	}
	qaCheckInt(t, `SELECT duration FROM ReadingSession`, 0)
}

func TestDataQAFiltersStableAndFailClosed(t *testing.T) {
	setupTestDB(t)
	qaExec(t, `INSERT INTO Comic(id,filename,title,pageCount) VALUES ('b','b.cbz','b',10),('a','a.cbz','a',10)`)
	qaExec(t, `INSERT INTO ReadingSession(comicId,duration,endedAt) VALUES ('b',20,datetime('now'))`)
	p, err := BuildFixPreview(nil, nil, true)
	if err != nil || p.TotalPlanned != 1 {
		t.Fatalf("preview=%+v err=%v", p, err)
	}
	ids := []string{p.Plans[0].IssueID}
	qaExec(t, `INSERT INTO ReadingSession(comicId,duration,endedAt) VALUES ('a',10,datetime('now'))`)
	if r, err := ExecuteFix(nil, nil, false); err != nil || r.TotalExecuted != 0 {
		t.Fatalf("empty filter widened: %+v %v", r, err)
	}
	if r, err := ExecuteFix([]string{"ORPHAN_TAG"}, ids, true); err != nil || r.TotalExecuted != 0 {
		t.Fatalf("intersection widened: %+v %v", r, err)
	}
	if r, err := ExecuteFix(nil, ids, true); err != nil || r.TotalExecuted != 1 || r.Executed[0].EntityID != "b" {
		t.Fatalf("unstable ID: %+v %v", r, err)
	}
	if r, err := ExecuteFix(nil, ids, false); err != nil || r.TotalExecuted != 0 || len(r.Skipped) != 1 {
		t.Fatalf("stale ID: %+v %v", r, err)
	}
	qaCheckInt(t, `SELECT totalReadTime FROM Comic WHERE id='a'`, 0)
}

func TestScanDataIssues_PageCountZero(t *testing.T) {
	setupTestDB(t)
	db := store.DB()

	_, err := db.Exec(`INSERT INTO "Comic" ("id","filename","title","pageCount","fileSize","addedAt","updatedAt")
		VALUES ('test1','f.cbz','Test Comic',0,100,datetime('now'),datetime('now'))`)
	if err != nil {
		t.Fatalf("insert comic: %v", err)
	}

	issues, err := ScanDataIssues()
	if err != nil {
		t.Fatalf("ScanDataIssues: %v", err)
	}

	found := false
	for _, iss := range issues {
		if iss.IssueType == "PAGE_COUNT_ZERO" && iss.EntityID == "test1" {
			found = true
			if iss.Severity != "p2" {
				t.Errorf("expected severity p2, got %s", iss.Severity)
			}
			if !iss.AutoFixable {
				t.Error("expected AutoFixable=true")
			}
		}
	}
	if !found {
		t.Error("PAGE_COUNT_ZERO issue not found")
	}
}

func TestScanDataIssues_SessionOrphan(t *testing.T) {
	setupTestDB(t)
	db := store.DB()

	_, err := db.Exec(`INSERT INTO "Comic" ("id","filename","title","pageCount","fileSize","addedAt","updatedAt")
		VALUES ('comic2','f.cbz','Test',100,100,datetime('now'),datetime('now'))`)
	if err != nil {
		t.Fatalf("insert comic: %v", err)
	}

	twoHoursAgo := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	_, err = db.Exec(`INSERT INTO "ReadingSession" ("comicId","startedAt","duration","startPage","endPage")
		VALUES ('comic2',?,?,0,0)`, twoHoursAgo, 0)
	if err != nil {
		t.Fatalf("insert session: %v", err)
	}

	issues, err := ScanDataIssues()
	if err != nil {
		t.Fatalf("ScanDataIssues: %v", err)
	}

	found := false
	for _, iss := range issues {
		if iss.IssueType == "SESSION_ORPHAN" {
			found = true
			if iss.Severity != "p2" {
				t.Errorf("expected severity p2, got %s", iss.Severity)
			}
		}
	}
	if !found {
		t.Error("SESSION_ORPHAN issue not found")
	}
}

func TestScanDataIssues_TotalTimeZero(t *testing.T) {
	setupTestDB(t)
	db := store.DB()

	_, err := db.Exec(`INSERT INTO "Comic" ("id","filename","title","pageCount","fileSize","totalReadTime","addedAt","updatedAt")
		VALUES ('comic3','f.cbz','Test',100,100,0,datetime('now'),datetime('now'))`)
	if err != nil {
		t.Fatalf("insert comic: %v", err)
	}

	oneHourAgo := time.Now().UTC().Add(-1 * time.Hour).Format(time.RFC3339)
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`INSERT INTO "ReadingSession" ("comicId","startedAt","endedAt","duration","startPage","endPage")
		VALUES ('comic3',?,?,30,0,5)`, oneHourAgo, now)
	if err != nil {
		t.Fatalf("insert session: %v", err)
	}

	issues, err := ScanDataIssues()
	if err != nil {
		t.Fatalf("ScanDataIssues: %v", err)
	}

	found := false
	for _, iss := range issues {
		if iss.IssueType == "TOTAL_TIME_ZERO" && iss.EntityID == "comic3" {
			found = true
			if iss.Severity != "p2" {
				t.Errorf("expected severity p2, got %s", iss.Severity)
			}
		}
	}
	if !found {
		t.Error("TOTAL_TIME_ZERO issue not found")
	}
}

func TestBuildSummary(t *testing.T) {
	issues := []DataQAIssue{
		{Severity: "p2", IssueType: "PAGE_COUNT_ZERO", AutoFixable: true},
		{Severity: "p2", IssueType: "SESSION_ORPHAN", AutoFixable: true},
		{Severity: "p3", IssueType: "SESSION_ZERO_DURATION", AutoFixable: false},
	}
	s := BuildSummary(issues)
	if s.TotalIssues != 3 {
		t.Errorf("expected 3, got %d", s.TotalIssues)
	}
	if s.P2 != 2 {
		t.Errorf("expected p2=2, got %d", s.P2)
	}
	if s.P3 != 1 {
		t.Errorf("expected p3=1, got %d", s.P3)
	}
	if s.AutoFixable != 2 {
		t.Errorf("expected autoFixable=2, got %d", s.AutoFixable)
	}
	if s.ByType["PAGE_COUNT_ZERO"] != 1 {
		t.Errorf("expected PAGE_COUNT_ZERO=1, got %d", s.ByType["PAGE_COUNT_ZERO"])
	}
}
