package service

import (
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

// DataQAIssue 表示一个数据一致性问题。内部键保留原始值，不从展示字符串反解写入目标。
type DataQAIssue struct {
	ID          string `json:"id"`
	IssueType   string `json:"issueType"`
	Severity    string `json:"severity"`
	EntityType  string `json:"entityType"`
	EntityID    string `json:"entityId"`
	Title       string `json:"title,omitempty"`
	Message     string `json:"message"`
	CurrentVal  string `json:"currentVal,omitempty"`
	ExpectedVal string `json:"expectedVal,omitempty"`
	AutoFixable bool   `json:"autoFixable"`

	comicID, userID string
	parentID        int
	session         *qaSession
	page            *qaPage
	boundsError     bool
}

// DataQASummary 将待补和待核实提示与异常分开统计。
type DataQASummary struct {
	TotalIssues int            `json:"totalIssues"`
	Info        int            `json:"info"`
	P1          int            `json:"p1"`
	P2          int            `json:"p2"`
	P3          int            `json:"p3"`
	AutoFixable int            `json:"autoFixable"`
	ByType      map[string]int `json:"byType"`
}

// ScanDataIssues 只读数据库，不打开书籍或访问网盘。
func ScanDataIssues() ([]DataQAIssue, error) {
	return scanDataIssues(false)
}

func scanDataIssues(validateBounds bool) ([]DataQAIssue, error) {
	db := store.DB()
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	issues := []DataQAIssue{}
	add := func(i DataQAIssue) {
		// 行序号在两次巡检之间会漂移，不可用于确认写入。
		i.ID = i.IssueType + ":" + i.EntityID
		if i.EntityType == "UserComicState" {
			i.ID = i.IssueType + ":" + url.PathEscape(i.userID) + "/" + url.PathEscape(i.comicID)
		}
		issues = append(issues, i)
	}
	if err := scanQAPages(db, add); err != nil {
		return nil, err
	}
	for _, q := range []struct{ kind, query string }{
		{"Comic", `SELECT c.id, '', c.title, c.totalReadTime, SUM(rs.duration)
			FROM Comic c JOIN ReadingSession rs ON rs.comicId=c.id AND rs.duration>0
			WHERE c.totalReadTime<=0 GROUP BY c.id ORDER BY c.id LIMIT 200`},
		{"UserComicState", `SELECT u.comicId, u.userId, '', u.totalReadTime, SUM(rs.duration)
			FROM UserComicState u JOIN ReadingSession rs ON rs.userId=u.userId AND rs.comicId=u.comicId AND rs.duration>0
			WHERE u.totalReadTime<=0 GROUP BY u.userId,u.comicId ORDER BY u.userId,u.comicId LIMIT 200`},
	} {
		err := qaRows(db, q.query, func(rows *sql.Rows) error {
			i := DataQAIssue{EntityType: q.kind, IssueType: "TOTAL_TIME_ZERO", Severity: "p2", AutoFixable: true}
			if err := rows.Scan(&i.comicID, &i.userID, &i.Title, &i.CurrentVal, &i.ExpectedVal); err != nil {
				return err
			}
			i.EntityID = i.comicID
			if q.kind == "UserComicState" {
				i.IssueType = "UCS_TOTAL_TIME_ZERO"
				i.EntityID = i.userID + "/" + i.comicID
			}
			i.Message = "按已有正时长会话合计补齐阅读总秒数。"
			add(i)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, q := range []struct{ kind, issueType, query string }{
		{"ComicTag", "ORPHAN_TAG", `SELECT ct.comicId,ct.tagId FROM ComicTag ct
			LEFT JOIN Comic c ON c.id=ct.comicId LEFT JOIN Tag t ON t.id=ct.tagId
			WHERE c.id IS NULL OR t.id IS NULL ORDER BY ct.comicId,ct.tagId LIMIT 200`},
		{"ComicCategory", "ORPHAN_CATEGORY", `SELECT cc.comicId,cc.categoryId FROM ComicCategory cc
			LEFT JOIN Comic c ON c.id=cc.comicId LEFT JOIN Category cat ON cat.id=cc.categoryId
			WHERE c.id IS NULL OR cat.id IS NULL ORDER BY cc.comicId,cc.categoryId LIMIT 200`},
	} {
		err := qaRows(db, q.query, func(rows *sql.Rows) error {
			i := DataQAIssue{EntityType: q.kind, IssueType: q.issueType, Severity: "p3", AutoFixable: true}
			if err := rows.Scan(&i.comicID, &i.parentID); err != nil {
				return err
			}
			i.EntityID = i.comicID + "/" + strconv.Itoa(i.parentID)
			i.CurrentVal, i.ExpectedVal = "关联失效", "删除关联"
			i.Message = "仅删除缺少父记录的关联行。"
			add(i)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	// 先补已有正时长的汇总，再处理会改变汇总的旧会话。
	if err := scanQASessions(db, time.Now().UTC(), validateBounds, add); err != nil {
		return nil, err
	}
	return issues, nil
}

func qaRows(db *sql.DB, query string, visit func(*sql.Rows) error) error {
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := visit(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// CAST 保留原始时间及偏移量，不能用带空格的 SQLite 时间与 RFC3339 做字符串比较。
const qaSessionQuery = `SELECT rs.id,rs.comicId,rs.userId,rs.clientSessionId,rs.lastSequence,
	CAST(rs.startedAt AS TEXT),CAST(rs.endedAt AS TEXT),CAST(rs.lastActiveAt AS TEXT),
	CAST(c.lastReadAt AS TEXT),CAST(u.lastReadAt AS TEXT),rs.duration,rs.startPage,rs.endPage
	FROM ReadingSession rs JOIN Comic c ON c.id=rs.comicId
	LEFT JOIN UserComicState u ON u.comicId=rs.comicId AND u.userId=rs.userId`

type qaSession struct {
	id, comic, user, client string
	sequence                int64
	start                   string
	end, active, read, own  sql.NullString
	duration, from, to      int
}

func (s *qaSession) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&s.id, &s.comic, &s.user, &s.client, &s.sequence, &s.start, &s.end,
		&s.active, &s.read, &s.own, &s.duration, &s.from, &s.to)
}

func qaTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05 -0700 MST", "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if v, err := time.Parse(layout, raw); err == nil {
			return v.UTC()
		}
	}
	return time.Time{}
}

func scanQASessions(db *sql.DB, now time.Time, validateBounds bool, add func(DataQAIssue)) error {
	counts := map[string]int{}
	return qaRows(db, qaSessionQuery+` WHERE rs.endedAt IS NULL OR rs.duration<=0 ORDER BY rs.id`, func(rows *sql.Rows) error {
		var s qaSession
		if err := s.scan(rows); err != nil {
			return err
		}
		i := s.issue(now, validateBounds)
		if i.IssueType == "" {
			return nil
		}
		key := i.IssueType + i.Severity
		if counts[key] < 200 {
			counts[key]++
			add(i)
		}
		return nil
	})
}

func (s *qaSession) issue(now time.Time, validateBounds bool) DataQAIssue {
	i := DataQAIssue{EntityType: "ReadingSession", EntityID: s.id, session: s, Severity: "info"}
	start := qaTime(s.start)
	legacy := s.client == "" && s.sequence == 0 && !s.active.Valid
	if !s.end.Valid {
		i.IssueType = "SESSION_ORPHAN"
		i.CurrentVal = fmt.Sprintf("未结束，已记录 %d 秒", s.duration)
		i.Message = "无法确认阅读是否结束，仅提示，不改动会话或时长。"
		cutoff := now.Add(-time.Hour)
		if start.IsZero() || start.After(now) {
			return i
		}
		if !start.Before(cutoff) {
			return DataQAIssue{}
		}
		// 客户端可继续上报累计活跃秒数。不能用开始时间判断它已经退出。
		for _, stamp := range []sql.NullString{s.active, s.own, s.read} {
			if !stamp.Valid {
				continue
			}
			last := qaTime(stamp.String)
			if last.IsZero() || last.After(now) {
				return i
			}
			if !last.Before(cutoff) {
				return DataQAIssue{}
			}
		}
		if !legacy || s.duration != 0 || s.from != s.to {
			return i
		}
		i.AutoFixable, i.Severity = true, "p2"
		i.ExpectedVal = "结束时间设为开始时间，保留 0 秒"
		i.Message = "旧会话超过一小时无活动、无翻页且无时长，仅补结束标记。"
		return i
	}

	i.IssueType = "SESSION_ZERO_DURATION"
	i.CurrentVal = strconv.Itoa(s.duration)
	i.Message = "缺少可靠的阅读时长依据，仅提示，不按经过时间计入。"
	end := qaTime(s.end.String)
	if start.IsZero() || end.IsZero() || end.After(now) || end.Before(start) || s.duration != 0 {
		return i
	}
	elapsed := end.Sub(start)
	if elapsed < 3*time.Second {
		// 等时结束、正常短读不进入巡检。保留旧版显式按类型请求的越界校验。
		if validateBounds && legacy && elapsed > 0 && s.from != s.to {
			i.boundsError = true
			i.Message = "不足 3 秒，不补算。"
			return i
		}
		return DataQAIssue{}
	}
	if !legacy || s.from == s.to || s.from < 0 || s.to < 0 {
		return i
	}
	if elapsed > 12*time.Hour {
		i.boundsError = true
		i.Message = "会话跨度超过 12 小时，不补算。"
		return i
	}
	i.AutoFixable, i.Severity = true, "p3"
	i.ExpectedVal = strconv.Itoa(int(elapsed / time.Second))
	i.Message = fmt.Sprintf("旧会话有翻页记录，按起止时间补秒数，并按会话合计仅上调书籍 %s 的总时长", s.comic)
	if s.user != "" {
		i.Message += "及用户 " + s.user + " 的已有阅读状态总时长"
	}
	return i
}

func BuildSummary(issues []DataQAIssue) DataQASummary {
	summary := DataQASummary{ByType: make(map[string]int)}
	for _, iss := range issues {
		summary.ByType[iss.IssueType]++
		if iss.Severity == "info" {
			summary.Info++
			continue
		}
		summary.TotalIssues++
		switch iss.Severity {
		case "p1":
			summary.P1++
		case "p2":
			summary.P2++
		case "p3":
			summary.P3++
		}
		if iss.AutoFixable {
			summary.AutoFixable++
		}
	}
	return summary
}
