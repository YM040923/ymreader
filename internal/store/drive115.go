package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
)

// 115 permits different remote IDs under the exact same path.
const comicLibraryPathIndex = `CREATE UNIQUE INDEX IF NOT EXISTS "Comic_library_path_key" ON "Comic"("libraryId", "relativePath") WHERE "libraryId" != '' AND "relativePath" != '' AND substr("libraryId",1,5) != 'd115_'`

func init() {
	Migrations = append(Migrations, Migration{Version: 61, Description: "Read-only cloud libraries and cached archive boundaries", SQL: `
	CREATE TABLE IF NOT EXISTS Drive115Library (
		libraryId TEXT PRIMARY KEY REFERENCES Library(id) ON DELETE CASCADE,
		account TEXT NOT NULL, folder TEXT NOT NULL, folderName TEXT NOT NULL,
		UNIQUE(account,folder)
	);
	CREATE TABLE IF NOT EXISTS Drive115File (
		comicId TEXT PRIMARY KEY REFERENCES Comic(id) ON DELETE CASCADE,
		libraryId TEXT NOT NULL REFERENCES Drive115Library(libraryId) ON DELETE CASCADE,
		remoteId TEXT NOT NULL, pickCode TEXT NOT NULL, sha1 TEXT NOT NULL, stamp INTEGER NOT NULL,
		revision TEXT NOT NULL, images TEXT NOT NULL DEFAULT '', layout TEXT NOT NULL DEFAULT '', pages TEXT NOT NULL DEFAULT '',
		available INTEGER NOT NULL DEFAULT 1, UNIQUE(libraryId,remoteId)
	);`}, Migration{Version: 62, Description: "Use remote IDs for 115 paths, keep local paths unique", SQL: `
	DROP INDEX IF EXISTS "Comic_library_path_key";
	` + comicLibraryPathIndex + `;`})
}

func IsDrive115Library(id string) bool { return strings.HasPrefix(id, "d115_") }
func IsDrive115Comic(id string) bool   { return strings.HasPrefix(id, "c115_") }
func IsDrive115Root(p string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(p)), "ym115:")
}

type Drive115Source struct {
	LibraryID  string `json:"libraryId"`
	Account    string `json:"-"`
	Folder     string `json:"-"`
	FolderName string `json:"folderName"`
	NeedsSync  bool   `json:"needsSync"`
	Enabled    bool   `json:"-"`
}

func CreateDrive115Library(account, folder, folderName, name string) (string, error) {
	if account == "" || folder == "" || folder == "0" || strings.Trim(account+folder, "0123456789") != "" || strings.TrimSpace(name) == "" || strings.TrimSpace(folderName) == "" {
		return "", errors.New("请选择网盘子文件夹并填写书库名")
	}
	id := "d115_" + uuid.NewString()
	tx, err := writeDB.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO Library(id,name,type,rootPath,enabled,defaultAccess,scanEnabled) VALUES(?,?,'comic',?,1,'private',0)`, id, name, "ym115://"+id); err != nil {
		return "", err
	}
	if _, err = tx.Exec(`INSERT INTO Drive115Library(libraryId,account,folder,folderName) VALUES(?,?,?,?)`, id, account, folder, folderName); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

func Drive115Libraries() ([]Drive115Source, error) {
	rows, err := db.Query(`SELECT d.libraryId,d.account,d.folder,d.folderName,l.lastScanAt IS NULL,l.enabled FROM Drive115Library d JOIN Library l ON l.id=d.libraryId ORDER BY l.sortOrder,l.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Drive115Source{}
	for rows.Next() {
		var s Drive115Source
		if err := rows.Scan(&s.LibraryID, &s.Account, &s.Folder, &s.FolderName, &s.NeedsSync, &s.Enabled); err != nil {
			return nil, err
		}
		result = append(result, s)
	}
	return result, rows.Err()
}

type Drive115Object struct {
	ID, Name, PickCode, SHA1 string
	Size, Updated            int64
}

type Drive115Book struct {
	Drive115Object
	Images []Drive115Object
}

type Drive115File struct {
	Drive115Book
	ComicID, LibraryID, Account, Revision, Layout string
	Available                                     bool
}

func GetDrive115File(id string) (Drive115File, error) {
	var f Drive115File
	var images string
	err := db.QueryRow(`SELECT f.comicId,f.libraryId,d.account,f.remoteId,c.relativePath,f.pickCode,f.sha1,c.fileSize,f.stamp,f.revision,f.layout,f.images,f.available
		FROM Drive115File f JOIN Drive115Library d ON d.libraryId=f.libraryId JOIN Library l ON l.id=f.libraryId AND l.enabled=1
		JOIN Comic c ON c.libraryId=f.libraryId AND c.id=f.comicId WHERE f.comicId=?`, id).
		Scan(&f.ComicID, &f.LibraryID, &f.Account, &f.ID, &f.Name, &f.PickCode, &f.SHA1, &f.Size, &f.Updated, &f.Revision, &f.Layout, &images, &f.Available)
	if err == nil && images != "" {
		err = json.Unmarshal([]byte(images), &f.Images)
	}
	return f, err
}

func LoadDrive115Layouts(items []ComicListItem) error {
	var ids []string
	for i := range items {
		if IsDrive115Comic(items[i].ID) {
			ids = append(ids, items[i].ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	byID := make(map[string]*ComicListItem, len(ids))
	for i := range items {
		if IsDrive115Comic(items[i].ID) {
			byID[items[i].ID] = &items[i]
		}
	}
	for start := 0; start < len(ids); start += batchSize {
		batch := ids[start:min(start+batchSize, len(ids))]
		rows, err := db.Query(`SELECT comicId,layout,sha1,available,revision FROM Drive115File WHERE comicId IN (`+placeholders(len(batch))+`)`, anyStrings(batch)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, layout, sha, revision string
			var available bool
			if err := rows.Scan(&id, &layout, &sha, &available, &revision); err != nil {
				rows.Close()
				return err
			}
			item := byID[id]
			item.DriveLayout, item.DriveUnavailable, item.DriveRevision = layout, !available, revision
			if len(sha) == 40 && strings.Trim(sha, "0123456789abcdefABCDEF") == "" {
				item.DriveSHA1 = strings.ToLower(sha)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// Cached catalogs contain versioned thumbnail URLs, including previously missing covers.
func NotifyDrive115Cover() {
	_, _ = writeDB.Exec(`UPDATE WorkRevision SET revision=revision+1 WHERE scope=''`)
}

type Drive115Candidate struct {
	ID, Name, SHA1 string
	Size           int64
	Indexed        bool
	Cover          bool
	Layout         string
	Revision       string
	DamagedNames   bool
}

func Drive115Candidates(ctx context.Context, src Drive115Source) ([]Drive115Candidate, error) {
	rows, err := db.QueryContext(ctx, `SELECT f.comicId,c.relativePath,f.sha1,c.fileSize,
		f.images<>'' OR (f.layout<>'' AND f.pages<>''), coalesce(c.coverImageUrl,'')<>'', f.layout, f.revision,
		instr(f.pages,'\ufffd')>0 OR instr(f.pages,'�')>0
		FROM Drive115File f JOIN Comic c ON c.id=f.comicId AND c.libraryId=f.libraryId
		JOIN Drive115Library d ON d.libraryId=f.libraryId JOIN Library l ON l.id=d.libraryId
		WHERE f.libraryId=? AND d.account=? AND d.folder=? AND l.enabled=1 AND f.available=1
		ORDER BY f.comicId IN (SELECT coverComicId FROM LogicalWork WHERE libraryId=? AND missingSince IS NULL AND coverComicId IS NOT NULL) DESC,
		c.relativePath COLLATE work_natural,f.comicId`, src.LibraryID, src.Account, src.Folder, src.LibraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []Drive115Candidate
	for rows.Next() {
		var file Drive115Candidate
		if err := rows.Scan(&file.ID, &file.Name, &file.SHA1, &file.Size, &file.Indexed, &file.Cover, &file.Layout, &file.Revision, &file.DamagedNames); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}

func IndexedDrive115IDs(ids []string) ([]string, error) {
	indexed, err := queryWorkValues[int](ids, `SELECT comicId,1 FROM Drive115File WHERE available=1 AND (images<>'' OR (pages<>'' AND layout<>'')) AND comicId IN `)
	if err != nil {
		return nil, err
	}
	ready := make([]string, 0, len(indexed))
	for _, id := range ids {
		if indexed[id] == 1 {
			ready = append(ready, id)
		}
	}
	return ready, nil
}

func Drive115Pages(f Drive115File) ([]string, error) {
	var data string
	if err := db.QueryRow(`SELECT pages FROM Drive115File WHERE comicId=? AND revision=?`, f.ComicID, f.Revision).Scan(&data); err != nil || data == "" {
		return nil, err
	}
	var pages []string
	err := json.Unmarshal([]byte(data), &pages)
	return pages, err
}

func SaveDrive115Layout(f Drive115File, layout string, pages []string, chapters bool) error {
	count := len(pages)
	data, err := json.Marshal(pages)
	if err != nil || count < 1 || !IsDrive115Comic(f.ComicID) {
		return errors.New("无效的网盘漫画页数")
	}
	tx, err := writeDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.Exec(`UPDATE Drive115File SET layout=?,pages=? WHERE comicId=? AND libraryId=? AND revision=? AND available=1`, layout, string(data), f.ComicID, f.LibraryID, f.Revision)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return errors.New("网盘文件已变更，请重新打开")
	}
	if _, err = tx.Exec(`UPDATE Comic SET pageCount=? WHERE id=?`, count, f.ComicID); err != nil {
		return err
	}
	// A flat volume's page count is read from Comic, not the cached unit list.
	if chapters {
		if _, err = tx.Exec(`UPDATE WorkShelfState SET ready=0,revision=revision+1 WHERE libraryId=?`, f.LibraryID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type Drive115Changes struct {
	Added, Updated, Missing int
	Invalidated             []string
	ConflictCount           int
	Conflicts               []string
}

type driveRecord struct {
	comicID, remoteID, name, revision, code string
	available                               bool
}

func driveRecords(tx *sql.Tx, libraryID string) (map[string]driveRecord, error) {
	rows, err := tx.Query(`SELECT f.comicId,f.remoteId,c.relativePath,f.revision,f.pickCode,f.available FROM Drive115File f JOIN Comic c ON c.id=f.comicId WHERE f.libraryId=?`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]driveRecord)
	for rows.Next() {
		var r driveRecord
		if err := rows.Scan(&r.comicID, &r.remoteID, &r.name, &r.revision, &r.code, &r.available); err != nil {
			return nil, err
		}
		out[r.remoteID] = r
	}
	return out, rows.Err()
}

func driveTitle(name string) string {
	if strings.HasSuffix(name, "/") {
		return path.Base(name)
	}
	return FilenameToSmartTitle(name)
}

var ErrDrive115InvalidEntry = errors.New("115 目录中存在重复编号或无效条目")

// Publish only a complete walk. Unavailable books retain their identity and reading history.
func ApplyDrive115Snapshot(ctx context.Context, src Drive115Source, books []Drive115Book) (Drive115Changes, error) {
	var result Drive115Changes
	if !IsDrive115Library(src.LibraryID) {
		return result, errors.New("不是网盘书库")
	}
	tx, err := writeDB.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var active int
	if err := tx.QueryRow(`SELECT 1 FROM Drive115Library d JOIN Library l ON l.id=d.libraryId WHERE l.enabled=1 AND d.libraryId=? AND d.account=? AND d.folder=?`, src.LibraryID, src.Account, src.Folder).Scan(&active); err != nil {
		return result, err
	}
	previous, err := driveRecords(tx, src.LibraryID)
	if err != nil {
		return result, err
	}
	seen := make(map[string]bool, len(books))
	names := make(map[string]int, len(books))
	for _, b := range books {
		if b.ID == "" || seen[b.ID] || !fs.ValidPath(strings.TrimSuffix(b.Name, "/")) || b.Name == "." || strings.ContainsAny(b.Name, "\\\x00") || b.Size < 1 {
			return result, ErrDrive115InvalidEntry
		}
		seen[b.ID] = true
		names[b.Name]++
		if names[b.Name] == 2 {
			result.ConflictCount++
			if len(result.Conflicts) < 5 {
				result.Conflicts = append(result.Conflicts, b.Name)
			}
		}
	}
	now := time.Now().UTC()
	for _, b := range books {
		r, found := previous[b.ID]
		images := ""
		if len(b.Images) > 0 {
			data, err := json.Marshal(b.Images)
			if err != nil {
				return result, err
			}
			images = string(data)
		}
		signature := fmt.Sprintf("%s:%d:%s:%d:%s", b.ID, b.Size, b.SHA1, b.Updated, images)
		rev := fmt.Sprintf("%x", sha256.Sum256([]byte(signature)))
		if !found {
			r.comicID = fmt.Sprintf("c115_%x", sha256.Sum256([]byte(src.LibraryID+":"+b.ID)))[:29]
			title := driveTitle(b.Name)
			// Older Comic tables require an explicit updatedAt even after migration.
			if _, err = tx.Exec(`INSERT INTO Comic(id,libraryId,relativePath,filename,title,titleSortKey,fileSize,pageCount,type,addedAt,updatedAt)
				VALUES(?,?,?,?,?,?,?,?,'comic',?,?)`, r.comicID, src.LibraryID, b.Name, b.Name, title, BuildTitleSortKey(title), b.Size, len(b.Images), now, now); err != nil {
				return result, err
			}
			result.Added++
		} else {
			if r.name == b.Name && r.revision == rev && r.code == b.PickCode && r.available {
				continue
			}
			changed := r.revision != rev
			if changed {
				result.Invalidated = append(result.Invalidated, r.comicID)
			}
			if _, err = tx.Exec(`UPDATE Comic SET relativePath=?,filename=?,fileSize=?,title=CASE WHEN title=? THEN ? ELSE title END,
				pageCount=CASE WHEN ? THEN ? ELSE pageCount END, updatedAt=CURRENT_TIMESTAMP WHERE id=?`, b.Name, b.Name, b.Size, driveTitle(r.name), driveTitle(b.Name), changed, len(b.Images), r.comicID); err != nil {
				return result, err
			}
			result.Updated++
		}
		if _, err = tx.Exec(`INSERT INTO Drive115File(comicId,libraryId,remoteId,pickCode,sha1,stamp,revision,images) VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(comicId) DO UPDATE SET remoteId=excluded.remoteId,pickCode=excluded.pickCode,sha1=excluded.sha1,stamp=excluded.stamp,
			layout=CASE WHEN revision=excluded.revision THEN layout ELSE '' END,
			pages=CASE WHEN revision=excluded.revision THEN pages ELSE '' END,revision=excluded.revision,images=excluded.images,available=1`, r.comicID, src.LibraryID, b.ID, b.PickCode, b.SHA1, b.Updated, rev, images); err != nil {
			return result, err
		}
	}
	for remote, r := range previous {
		if !seen[remote] {
			result.Missing++
			if r.available {
				if _, err = tx.Exec(`UPDATE Drive115File SET available=0 WHERE comicId=?`, r.comicID); err != nil {
					return result, err
				}
			}
		}
	}
	if _, err = tx.Exec(`UPDATE Library SET lastScanAt=?,lastScanAdded=?,lastScanTotal=? WHERE id=?`, time.Now().UTC(), result.Added, len(books), src.LibraryID); err != nil {
		return result, err
	}
	if len(result.Invalidated) > 0 {
		if _, err = tx.Exec(`UPDATE WorkShelfState SET ready=0,revision=revision+1 WHERE libraryId=?`, src.LibraryID); err != nil {
			return result, err
		}
	}
	return result, tx.Commit()
}
