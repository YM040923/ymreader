package service

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type DataQAFixResultItem struct {
	IssueID    string `json:"issueId"`
	IssueType  string `json:"issueType"`
	EntityType string `json:"entityType"`
	EntityID   string `json:"entityId"`
	Action     string `json:"action"`
	Before     string `json:"before"`
	After      string `json:"after"`
	Success    bool   `json:"success"`
	Reason     string `json:"reason,omitempty"`
}

type DataQAFixResult struct {
	DryRun        bool                  `json:"dryRun"`
	TotalExecuted int                   `json:"totalExecuted"`
	Executed      []DataQAFixResultItem `json:"executed"`
	Skipped       []DataQASkip          `json:"skipped"`
	Errors        []DataQAFixResultItem `json:"errors"`
}

func ExecuteFix(issueTypes, issueIDs []string, fixAll bool) (*DataQAFixResult, error) {
	preview, err := BuildFixPreview(issueTypes, issueIDs, fixAll)
	if err != nil {
		return nil, err
	}
	result := &DataQAFixResult{Executed: []DataQAFixResultItem{}, Skipped: preview.Skipped, Errors: preview.Errors}
	for _, p := range preview.Plans {
		item := DataQAFixResultItem{IssueID: p.IssueID, IssueType: p.IssueType, EntityType: p.EntityType,
			EntityID: p.EntityID, Action: p.Action, Before: p.CurrentVal}
		err := applyQAPlan(p)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			result.Skipped = append(result.Skipped, DataQASkip{p.IssueID, "记录已变更，未写入。"})
		case err != nil:
			item.Reason = err.Error()
			result.Errors = append(result.Errors, item)
		default:
			item.Success, item.After = true, p.ExpectedVal
			result.Executed = append(result.Executed, item)
		}
	}
	result.TotalExecuted = len(result.Executed)
	return result, nil
}

// 单项事务：会话和关联汇总同时提交，条件更新没有命中时绝不计为成功。
func applyQAPlan(p DataQAFixPlan) error {
	tx, err := store.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	i := p.issue
	var res sql.Result
	switch i.IssueType {
	case "TOTAL_TIME_ZERO":
		res, err = tx.Exec(`UPDATE Comic SET totalReadTime=? WHERE id=? AND totalReadTime=? AND totalReadTime<=0
			AND (SELECT SUM(duration) FROM ReadingSession WHERE comicId=? AND duration>0)=CAST(? AS INTEGER)`,
			p.ExpectedVal, i.comicID, p.CurrentVal, i.comicID, p.ExpectedVal)
	case "UCS_TOTAL_TIME_ZERO":
		res, err = tx.Exec(`UPDATE UserComicState SET totalReadTime=? WHERE userId=? AND comicId=? AND totalReadTime=? AND totalReadTime<=0
			AND (SELECT SUM(duration) FROM ReadingSession WHERE userId=? AND comicId=? AND duration>0)=CAST(? AS INTEGER)`,
			p.ExpectedVal, i.userID, i.comicID, p.CurrentVal, i.userID, i.comicID, p.ExpectedVal)
	case "ORPHAN_TAG":
		res, err = tx.Exec(`DELETE FROM ComicTag WHERE comicId=? AND tagId=? AND
			(NOT EXISTS (SELECT 1 FROM Comic WHERE id=ComicTag.comicId) OR NOT EXISTS (SELECT 1 FROM Tag WHERE id=ComicTag.tagId))`, i.comicID, i.parentID)
	case "ORPHAN_CATEGORY":
		res, err = tx.Exec(`DELETE FROM ComicCategory WHERE comicId=? AND categoryId=? AND
			(NOT EXISTS (SELECT 1 FROM Comic WHERE id=ComicCategory.comicId) OR NOT EXISTS (SELECT 1 FROM Category WHERE id=ComicCategory.categoryId))`, i.comicID, i.parentID)
	case "SESSION_ORPHAN", "SESSION_ZERO_DURATION":
		var current qaSession
		if err := current.scan(tx.QueryRow(qaSessionQuery+` WHERE rs.id=?`, i.EntityID)); err != nil {
			return err
		}
		if current != *i.session || !current.issue(time.Now().UTC(), false).AutoFixable {
			return sql.ErrNoRows
		}
		if i.IssueType == "SESSION_ORPHAN" {
			res, err = tx.Exec(`UPDATE ReadingSession SET endedAt=startedAt WHERE id=? AND endedAt IS NULL AND duration=0`, current.id)
		} else {
			res, err = tx.Exec(`UPDATE ReadingSession SET duration=? WHERE id=? AND endedAt IS NOT NULL AND duration=0`, p.ExpectedVal, current.id)
		}
	case "PAGE_COUNT_ZERO", "PAGE_COUNT_NEGATIVE":
		res, err = i.page.update(tx, p.ExpectedVal)
	default:
		return sql.ErrNoRows
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	if i.IssueType == "SESSION_ZERO_DURATION" {
		s := i.session
		// 旧汇总可能包含已归档历史，绝不以现存会话总和下调它。
		if _, err := tx.Exec(`UPDATE Comic SET totalReadTime=MAX(totalReadTime,
			(SELECT SUM(duration) FROM ReadingSession WHERE comicId=? AND duration>0)) WHERE id=?`, s.comic, s.comic); err != nil {
			return err
		}
		if s.user != "" {
			if _, err := tx.Exec(`UPDATE UserComicState SET totalReadTime=MAX(totalReadTime,
				(SELECT SUM(duration) FROM ReadingSession WHERE comicId=? AND userId=? AND duration>0))
				WHERE comicId=? AND userId=?`, s.comic, s.user, s.comic, s.user); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

const qaPageLimit = 100

type qaPage struct {
	id, filename, relative, library, root string
	before                                int
	hasDriveTable                         bool
	path                                  string
	stamp                                 os.FileInfo
}

func scanQAPages(db *sql.DB, add func(DataQAIssue)) error {
	// Drive115File 由迁移创建；仅初始化基础表的旧库仍须识别 115 标识，不能回退成本地。
	var hasDrive bool
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='Drive115File')`).Scan(&hasDrive); err != nil {
		return err
	}
	fields, join := `0,0`, ""
	if hasDrive {
		fields = `f.comicId IS NOT NULL, COALESCE(f.images<>'' OR (f.layout<>'' AND f.pages<>''),0)`
		join = `LEFT JOIN Drive115File f ON f.comicId=c.id`
	}
	query := `SELECT c.id,c.title,c.pageCount,c.filename,c.relativePath,c.libraryId,COALESCE(l.rootPath,''),` + fields + `
		FROM Comic c LEFT JOIN Library l ON l.id=c.libraryId ` + join + `
		WHERE c.pageCount<=0 AND (c.missingSince IS NULL OR c.missingSince='')
		AND (c.libraryId='' OR l.enabled=1 OR (l.id IS NULL AND substr(c.libraryId,1,5)='d115_'))`
	if hasDrive {
		query += ` AND (f.comicId IS NULL OR (f.available=1 AND f.libraryId=c.libraryId AND l.enabled=1))`
	}
	counts := map[string]int{}
	return qaRows(db, query+` ORDER BY c.id`, func(rows *sql.Rows) error {
		p := qaPage{hasDriveTable: hasDrive}
		var title string
		var mapped, indexed bool
		if err := rows.Scan(&p.id, &title, &p.before, &p.filename, &p.relative, &p.library, &p.root, &mapped, &indexed); err != nil {
			return err
		}
		i := DataQAIssue{IssueType: "PAGE_COUNT_ZERO", EntityType: "Comic", EntityID: p.id, Title: title,
			Severity: "p2", CurrentVal: strconv.Itoa(p.before), Message: "请在书库管理中检查文件并手动扫描。"}
		if p.before < 0 {
			i.IssueType = "PAGE_COUNT_NEGATIVE"
		}
		switch {
		case mapped || store.IsDrive115Comic(p.id) || store.IsDrive115Library(p.library) || store.HasDrive115Root(p.filename, p.relative, p.root):
			i.Message = "115 页数与目录状态不一致，请在书库管理中手动核实。"
			if !indexed && p.before == 0 {
				i.IssueType, i.Severity = "DRIVE115_INDEX_PENDING", "info"
				i.Message = "115 本地目录索引待补，不代表文件损坏。可在书库管理中手动选择“补齐封面和目录”。"
			}
		case p.eligible():
			i.page, i.AutoFixable = &p, true
			i.Message = "只读核验本地 CBZ/ZIP 目录，核验通过后仅更新数据库页数。"
		}
		if counts[i.IssueType] < 200 {
			counts[i.IssueType]++
			add(i)
		}
		return nil
	})
}

func (p qaPage) eligible() bool {
	ext := strings.ToLower(filepath.Ext(p.filename))
	return (p.before == 0 || p.before == -1) && (ext == ".cbz" || ext == ".zip") &&
		filepath.IsLocal(p.filename) && !strings.Contains(p.filename, ":") &&
		(p.library == "" || p.root != "")
}

func (p *qaPage) count() (int, error) {
	var roots []string
	if p.library == "" {
		roots = config.GetAllScanDirs()
	} else {
		lib, err := store.GetLibraryByID(p.library)
		if err != nil || lib == nil || !lib.Enabled || lib.RootPath != p.root || !store.IsLocalLibrary(*lib) {
			return 0, errors.New("书库不可用")
		}
		roots = lib.RootPaths
	}
	for _, root := range roots {
		if root == "" || store.IsDrive115Root(root) || strings.HasPrefix(filepath.ToSlash(root), "//") {
			continue
		}
		path := filepath.Join(root, p.filename)
		actual, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(root, actual)
		if err != nil || !filepath.IsLocal(rel) || p.path != "" {
			return 0, errors.New("本地文件位置不唯一或不在书库内")
		}
		p.path = actual
	}
	info, err := os.Stat(p.path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || archive.DetectType(p.path) != archive.TypeZip {
		return 0, errors.New("本地文件不可用或不是图片压缩包")
	}
	reader, err := archive.NewReader(p.path)
	if err != nil {
		return 0, errors.New("本地压缩包无法打开")
	}
	defer reader.Close()
	count := len(archive.GetImageEntries(reader))
	if count <= 0 {
		return 0, errors.New("未能核验本地图片页数")
	}
	p.stamp = info
	return count, nil
}

func (p qaPage) update(tx *sql.Tx, expected string) (sql.Result, error) {
	now, err := os.Stat(p.path)
	if err != nil || !os.SameFile(now, p.stamp) || !now.ModTime().Equal(p.stamp.ModTime()) || now.Size() != p.stamp.Size() {
		return nil, sql.ErrNoRows
	}
	query := `UPDATE Comic SET pageCount=? WHERE id=? AND pageCount=? AND filename=? AND relativePath=? AND libraryId=?
		AND (missingSince IS NULL OR missingSince='') AND (libraryId='' OR EXISTS
		(SELECT 1 FROM Library WHERE id=Comic.libraryId AND enabled=1 AND rootPath=?))`
	if p.hasDriveTable {
		query += ` AND NOT EXISTS (SELECT 1 FROM Drive115File WHERE comicId=Comic.id)`
	}
	return tx.Exec(query, expected, p.id, p.before, p.filename, p.relative, p.library, p.root)
}

type PageCountRescanResult struct {
	Queued   int      `json:"queued"`
	ComicIDs []string `json:"comicIds"`
	Updated  int      `json:"updated"`
	Skipped  int      `json:"skipped"`
	Message  string   `json:"message"`
}

// TriggerPageCountRescan 同步核验有界数量的本地候选；没有后台队列。
func TriggerPageCountRescan(limit int, includeNegative bool) (*PageCountRescanResult, error) {
	db := store.DB()
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if limit <= 0 || limit > qaPageLimit {
		limit = qaPageLimit
	}
	var candidates []DataQAIssue
	err := scanQAPages(db, func(i DataQAIssue) {
		if i.page != nil && len(candidates) < limit && (includeNegative || i.page.before == 0) {
			candidates = append(candidates, i)
		}
	})
	if err != nil {
		return nil, err
	}
	r := &PageCountRescanResult{ComicIDs: []string{}}
	for _, i := range candidates {
		count, err := i.page.count()
		if err != nil {
			r.Skipped++
			continue
		}
		err = applyQAPlan(DataQAFixPlan{issue: i, ExpectedVal: strconv.Itoa(count)})
		if errors.Is(err, sql.ErrNoRows) {
			r.Skipped++
			continue
		}
		if err != nil {
			return nil, err
		}
		r.ComicIDs = append(r.ComicIDs, i.EntityID)
		r.Updated++
	}
	r.Message = fmt.Sprintf("本地 CBZ/ZIP 页数已更新 %d 项，跳过 %d 项。115 请在书库管理中手动补齐封面和目录。", r.Updated, r.Skipped)
	return r, nil
}
