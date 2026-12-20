package store

import (
	"bytes"
	"database/sql"
	"os"
	"strings"
	"testing"
)

func TestSchemaGuardRefusesBeforeWrites(t *testing.T) {
	for _, tc := range []struct{ name, fixture, reason string }{
		{"upstream v1.3.0", `INSERT INTO _migrations VALUES(53,'Invalidate image-folder snapshots that may hide nested books')`, "53"},
		{"upstream current", `INSERT INTO _migrations VALUES(54,'Add Library.seriesEnabled for optional directory series in novel libraries')`, "54"},
		{"different meaning", `INSERT INTO _migrations VALUES(41,'Add shelf series sorting settings to comic groups')`, "41"},
		{"future version", `INSERT INTO _migrations VALUES(500,'future')`, "500"},
		{"missing shelf", `INSERT INTO _migrations VALUES(53,'Index automatic Work pages and track committed catalog changes')`, "WorkShelf"},
		{"legacy groups", `CREATE TABLE ComicGroup(id INTEGER PRIMARY KEY); INSERT INTO ComicGroup VALUES(1)`, "合集"},
		{"legacy links", `CREATE TABLE ComicGroupItem(groupId INTEGER); INSERT INTO ComicGroupItem VALUES(1)`, "合集"},
		{"upstream assets", `CREATE TABLE UserBookmark(id TEXT)`, "UserBookmark"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := testDBPath(t)
			src, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := src.Exec(`CREATE TABLE _migrations(version INTEGER PRIMARY KEY,description TEXT); ` + tc.fixture); err != nil {
				t.Fatal(err)
			}
			if err := src.Close(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := InitDB(path); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("expected rejection for %s: %v", tc.reason, err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("rejected database changed: %v", err)
			}
		})
	}
}

func TestSchemaGuardReopenAndPreflight(t *testing.T) {
	path := testDBPath(t)
	for i := 0; i < 2; i++ {
		if err := InitDB(path); err != nil {
			t.Fatal(err)
		}
		if err := RunMigrations(); err != nil {
			t.Fatal(err)
		}
		if err := CheckDatabase(path); err != nil {
			t.Fatal(err)
		}
		CloseDB()
	}
}
