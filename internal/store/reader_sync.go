package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

type ReaderMarkChange struct {
	ID        string
	UpdatedAt int64
	Payload   []byte
}

func ListReaderMarks(userID, comicID, kind, after string) ([]json.RawMessage, string, error) {
	const limit = 100
	rows, err := db.Query(`SELECT id, payload FROM ReaderMark
		WHERE userId = ? AND comicId = ? AND kind = ? AND id > ? AND payload IS NOT NULL
		ORDER BY id LIMIT ?`, userID, comicID, kind, after, limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	items := make([]json.RawMessage, 0)
	var id string
	for rows.Next() {
		if len(items) == limit {
			return items, id, nil
		}
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return nil, "", err
		}
		items = append(items, data)
	}
	return items, "", rows.Err()
}

func MergeReaderMarks(userID, comicID, kind string, changes []ReaderMarkChange, importOnly bool) error {
	return runSerializedDBWrite("reader-marks", func() error {
		tx, err := writeDB.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Deleted IDs keep their clock so stale devices and legacy imports cannot resurrect them.
		stmt, err := tx.Prepare(`INSERT INTO ReaderMark (userId, comicId, kind, id, payload, updatedAt)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(userId, comicId, kind, id) DO UPDATE SET payload=excluded.payload, updatedAt=excluded.updatedAt
			WHERE ? = 0 AND (excluded.updatedAt > ReaderMark.updatedAt
				OR (excluded.updatedAt = ReaderMark.updatedAt AND excluded.payload IS NULL))`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, change := range changes {
			var value any
			if change.Payload != nil {
				value = string(change.Payload)
			}
			if _, err := stmt.Exec(userID, comicID, kind, change.ID, value, change.UpdatedAt, importOnly); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}

type ReaderPreferencePatch struct {
	Values     map[string]any `json:"values"`
	Reset      bool           `json:"reset"`
	ImportOnly bool           `json:"importOnly"`
}

func readPreferences(row *sql.Row) (map[string]any, bool, error) {
	var encoded string
	values := make(map[string]any)
	err := row.Scan(&encoded)
	if err == sql.ErrNoRows {
		return values, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	err = json.Unmarshal([]byte(encoded), &values)
	return values, true, err
}

const preferencesSQL = `SELECT payload FROM ReaderPreferences WHERE userId = ? AND kind = ? AND scope = ?`

func ReaderPreferences(userID, kind, scope string, patch *ReaderPreferencePatch) (map[string]any, error) {
	if patch == nil {
		values, _, err := readPreferences(db.QueryRow(preferencesSQL, userID, kind, scope))
		return values, err
	}
	var result map[string]any
	err := runSerializedDBWrite("reader-preferences", func() error {
		tx, err := writeDB.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		values, exists, err := readPreferences(tx.QueryRow(preferencesSQL, userID, kind, scope))
		if err != nil {
			return err
		}
		result = values
		if patch.ImportOnly && exists {
			return nil
		}
		if patch.Reset {
			clear(values)
		}
		for key, value := range patch.Values {
			if value == nil {
				delete(values, key)
			} else {
				values[key] = value
			}
		}
		data, err := json.Marshal(values)
		if err != nil {
			return err
		}
		if len(data) > 32768 {
			return fmt.Errorf("reader preferences too large")
		}
		_, err = tx.Exec(`INSERT INTO ReaderPreferences (userId, kind, scope, payload) VALUES (?,?,?,?)
			ON CONFLICT(userId, kind, scope) DO UPDATE SET payload = excluded.payload`, userID, kind, scope, string(data))
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	return result, err
}
