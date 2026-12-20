package store

import (
	"database/sql"
	"encoding/json"
)

func init() {
	Migrations = append(Migrations, Migration{
		Version:     58,
		Description: "Remember fully scanned leaf directories per library",
		SQL: `CREATE TABLE IF NOT EXISTS ScanDirectories (
			libraryId TEXT PRIMARY KEY REFERENCES Library(id) ON DELETE CASCADE ON UPDATE CASCADE,
			root TEXT NOT NULL, pattern TEXT NOT NULL, leaves TEXT NOT NULL
		);`,
	})
}

type ScanLeaf struct {
	Modified int64  `json:"m"`
	Checked  int64  `json:"t"`
	Sample   string `json:"s"`
}

type ScanRoots map[string]map[string]ScanLeaf

func LoadScanDirectories(libraryID, root, pattern string) (ScanRoots, error) {
	if !workTableExists("ScanDirectories") {
		return nil, nil
	}
	var data string
	err := db.QueryRow(`SELECT leaves FROM ScanDirectories WHERE libraryId=? AND root=? AND pattern=?`, libraryID, root, pattern).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var leaves ScanRoots
	err = json.Unmarshal([]byte(data), &leaves)
	return leaves, err
}

func SaveScanDirectories(libraryID, root, pattern string, leaves ScanRoots) error {
	if !workTableExists("ScanDirectories") {
		return nil
	}
	if len(leaves) == 0 {
		_, err := writeDB.Exec(`DELETE FROM ScanDirectories WHERE libraryId=?`, libraryID)
		return err
	}
	data, err := json.Marshal(leaves)
	if err != nil {
		return err
	}
	_, err = writeDB.Exec(`INSERT INTO ScanDirectories(libraryId,root,pattern,leaves) VALUES(?,?,?,?)
		ON CONFLICT(libraryId) DO UPDATE SET root=excluded.root, pattern=excluded.pattern, leaves=excluded.leaves
		WHERE root<>excluded.root OR pattern<>excluded.pattern OR leaves<>excluded.leaves`, libraryID, root, pattern, string(data))
	return err
}
