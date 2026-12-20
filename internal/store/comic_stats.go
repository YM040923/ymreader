package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// placeholders 生成 n 个 SQL 占位符 (?, ?, ...)，用于 IN 子句。
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

// ============================================================
// 阅读会话
// ============================================================

// RecordReadingActivity 幂等记录阅读活动，并可在同一事务内同步用户进度。
// activeSeconds 是客户端本次会话累计的有效阅读秒数，只取最大值，不做重复累加。
func RecordReadingActivity(comicID, userID, clientSessionID string, page, totalPages, activeSeconds, sequence int, finalize, trackProgress bool) error {
	_, err := RecordReadingActivityWithWork(ReadingActivityInput{
		ComicID: comicID, UserID: userID, ClientSessionID: clientSessionID,
		Page: page, TotalPages: totalPages, ActiveSeconds: activeSeconds,
		Sequence: sequence, Finalize: finalize, TrackProgress: trackProgress,
	})
	return err
}

type ReadingActivityInput struct {
	ComicID         string
	UserID          string
	ClientSessionID string
	Page            int
	TotalPages      int
	ActiveSeconds   int
	Sequence        int
	Finalize        bool
	TrackProgress   bool
	WorkID          string
	UnitID          string
	RelativePage    int
	PositionRatio   *float64
	ReplayAtMs      *int64
	UnitStartPage   int
	UnitPageCount   int
	Chapters        []ChapterWindow // server-resolved siblings in one physical archive
	CompleteUnit    bool
}

type ReadingActivityResult struct {
	Page         int               `json:"page"`
	TotalPages   int               `json:"totalPages"`
	WorkProgress     *UserWorkProgress `json:"workProgress,omitempty"`
	PositionAccepted bool              `json:"positionAccepted"`
}

func (input ReadingActivityInput) hasWorkContext() bool {
	return input.WorkID != "" || input.UnitID != ""
}

// RecordReadingActivityWithWork records session time, physical Comic state and
// an explicit logical Work cursor in one transaction.
func RecordReadingActivityWithWork(input ReadingActivityInput) (ReadingActivityResult, error) {
	if input.ComicID == "" || input.UserID == "" || input.ClientSessionID == "" {
		return ReadingActivityResult{}, fmt.Errorf("comicId, userId and clientSessionId are required")
	}
	if input.ActiveSeconds < 0 {
		input.ActiveSeconds = 0
	}
	if input.Sequence < 0 {
		input.Sequence = 0
	}

	tx, err := writeDB.Begin()
	if err != nil {
		return ReadingActivityResult{}, err
	}
	defer tx.Rollback()

	var pageCount int
	if err := tx.QueryRow(`SELECT "pageCount" FROM "Comic" WHERE "id" = ?`, input.ComicID).Scan(&pageCount); err != nil {
		return ReadingActivityResult{}, err
	}
	if pageCount > 0 {
		input.TotalPages = pageCount
	}

	var sessionID int64
	var storedComicID string
	var storedDuration, storedSequence int
	var ended bool
	err = tx.QueryRow(`
		SELECT id, comicId, duration, lastSequence, endedAt IS NOT NULL FROM ReadingSession
		WHERE userId = ? AND clientSessionId = ?
	`, input.UserID, input.ClientSessionID).Scan(&sessionID, &storedComicID, &storedDuration, &storedSequence, &ended)
	newSession := err == sql.ErrNoRows
	if err != nil && !newSession {
		return ReadingActivityResult{}, err
	}
	if !newSession && storedComicID != input.ComicID {
		return ReadingActivityResult{}, fmt.Errorf("clientSessionId belongs to another comic")
	}
	isCurrent := newSession || (!ended && input.Sequence > storedSequence)
	writePosition := input.TrackProgress && isCurrent
	if writePosition && input.ReplayAtMs != nil {
		writePosition, err = acceptOfflinePosition(tx, input)
		if err != nil {
			return ReadingActivityResult{}, err
		}
	}
	result := ReadingActivityResult{TotalPages: input.TotalPages}
	if input.hasWorkContext() {
		if input.WorkID == "" || input.UnitID == "" {
			return ReadingActivityResult{}, fmt.Errorf("workId and unitId must be provided together")
		}
		update := WorkProgressUpdate{
			UserID: input.UserID, WorkID: input.WorkID, UnitID: input.UnitID,
			ComicID: input.ComicID, RelativePage: input.RelativePage,
			UnitStartPage: input.UnitStartPage, UnitPageCount: input.UnitPageCount,
			ClientSessionID: input.ClientSessionID, Sequence: input.Sequence,
		}
		if input.UnitStartPage < 0 || input.UnitPageCount <= 0 || input.RelativePage < 0 || input.RelativePage >= input.UnitPageCount {
			return ReadingActivityResult{}, fmt.Errorf("relative page is outside the Work unit")
		}
		input.Page = input.UnitStartPage + input.RelativePage
		if writePosition {
			progress, applied, progressErr := UpsertUserWorkProgressTx(tx, update)
			if progressErr != nil {
				return ReadingActivityResult{}, progressErr
			}
			result.WorkProgress = &progress
			writePosition = applied
		} else if input.TrackProgress {
			progress, readErr := getUserWorkProgressTx(tx, input.UserID, input.WorkID)
			if readErr == nil {
				result.WorkProgress = &progress
			} else if readErr != sql.ErrNoRows {
				return ReadingActivityResult{}, readErr
			}
		}
	}
	input.Page = normalizePageIndex(input.Page, input.TotalPages)
	result.Page = input.Page
	result.PositionAccepted = writePosition
	now := time.Now().UTC()
	if writePosition {
		if err := updateActivityPositionTx(tx, input, now); err != nil {
			return ReadingActivityResult{}, err
		}
	}
	if newSession {
		var endedAt interface{}
		if input.Finalize {
			endedAt = now
		}
		_, err = tx.Exec(`
			INSERT INTO "ReadingSession"
				("comicId", "userId", "clientSessionId", "startedAt", "lastActiveAt", "endedAt", "startPage", "endPage", "duration", "lastSequence")
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, input.ComicID, input.UserID, input.ClientSessionID, now, now, endedAt,
			input.Page, input.Page, input.ActiveSeconds, input.Sequence)
		if err != nil {
			return ReadingActivityResult{}, err
		}
		if input.ActiveSeconds > 0 {
			if err := incrementReadingTimeTx(tx, input.ComicID, input.UserID, input.ActiveSeconds); err != nil {
				return ReadingActivityResult{}, err
			}
		}
		if err := tx.Commit(); err != nil {
			return ReadingActivityResult{}, err
		}
		return result, nil
	}
	newDuration := input.ActiveSeconds
	if storedDuration > newDuration {
		newDuration = storedDuration
	}
	if isCurrent {
		if input.Finalize {
			_, err = tx.Exec(`
				UPDATE "ReadingSession"
				SET "endPage" = ?, "duration" = ?, "lastActiveAt" = ?, "lastSequence" = ?, "endedAt" = COALESCE("endedAt", ?)
				WHERE "id" = ?
			`, input.Page, newDuration, now, input.Sequence, now, sessionID)
		} else {
			_, err = tx.Exec(`
				UPDATE "ReadingSession"
				SET "endPage" = ?, "duration" = ?, "lastActiveAt" = ?, "lastSequence" = ?
				WHERE "id" = ?
			`, input.Page, newDuration, now, input.Sequence, sessionID)
		}
	} else if input.Finalize {
		_, err = tx.Exec(`
			UPDATE "ReadingSession"
			SET "duration" = ?, "lastActiveAt" = ?, "endedAt" = COALESCE("endedAt", ?)
			WHERE "id" = ?
		`, newDuration, now, now, sessionID)
	} else if newDuration > storedDuration {
		_, err = tx.Exec(`UPDATE "ReadingSession" SET "duration" = ?, "lastActiveAt" = ? WHERE "id" = ?`, newDuration, now, sessionID)
	}
	if err != nil {
		return ReadingActivityResult{}, err
	}
	if delta := newDuration - storedDuration; delta > 0 {
		if err := incrementReadingTimeTx(tx, input.ComicID, input.UserID, delta); err != nil {
			return ReadingActivityResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ReadingActivityResult{}, err
	}
	return result, nil
}

// A standalone position update must not start a phantom reading session.
func SaveReaderPosition(input ReadingActivityInput) error {
	return SaveReaderPositions([]ReadingActivityInput{input})
}

// SaveReaderPositions commits a series request as one operation, in client order.
func SaveReaderPositions(inputs []ReadingActivityInput) error {
	tx, err := writeDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	prepared := make(map[[2]string]bool)
	for _, input := range inputs {
		key := [2]string{input.UserID, input.ComicID}
		if len(input.Chapters) > 0 && !prepared[key] {
			if err := prepareChaptersTx(tx, input); err != nil {
				return err
			}
			prepared[key] = true
		}
		if err := saveReaderPositionTx(tx, input); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func saveReaderPositionTx(tx *sql.Tx, input ReadingActivityInput) error {
	if input.hasWorkContext() {
		progress, accepted, err := UpsertUserWorkProgressTx(tx, WorkProgressUpdate{
			UserID: input.UserID, WorkID: input.WorkID, ComicID: input.ComicID, UnitID: input.UnitID,
			UnitStartPage: input.UnitStartPage, UnitPageCount: input.UnitPageCount, RelativePage: input.RelativePage,
			ClientSessionID: input.ClientSessionID, Sequence: input.Sequence,
		})
		if err != nil {
			return err
		}
		if !accepted {
			return fmt.Errorf("superseded position")
		}
		input.Page = progress.AbsolutePage
	}
	return updateActivityPositionTx(tx, input, time.Now().UTC())
}

func updateActivityPositionTx(tx *sql.Tx, input ReadingActivityInput, now time.Time) error {
	if err := updateReadingProgressTx(tx, input.ComicID, input.UserID, input.Page, input.TotalPages, now, input.hasWorkContext()); err != nil {
		return err
	}
	if input.PositionRatio == nil || input.hasWorkContext() {
		return nil
	}
	_, err := tx.Exec(`UPDATE "UserComicState" SET "positionRatio" = ? WHERE "userId" = ? AND "comicId" = ? AND "lastReadPage" = ?`,
		*input.PositionRatio, input.UserID, input.ComicID, input.Page)
	return err
}

func incrementReadingTimeTx(tx *sql.Tx, comicID, userID string, seconds int) error {
	if seconds <= 0 {
		return nil
	}
	if _, err := tx.Exec(`UPDATE "Comic" SET "totalReadTime" = "totalReadTime" + ? WHERE "id" = ?`, seconds, comicID); err != nil {
		return err
	}
	_, err := tx.Exec(`
		INSERT INTO "UserComicState" ("userId", "comicId", "totalReadTime")
		VALUES (?, ?, ?)
		ON CONFLICT("userId", "comicId") DO UPDATE SET "totalReadTime" = "totalReadTime" + ?
	`, userID, comicID, seconds, seconds)
	return err
}

// StartReadingSession 创建一个新的阅读会话。
func StartReadingSession(comicID string, startPage int, userID ...string) (int64, error) {
	uid := ""
	if len(userID) > 0 {
		uid = userID[0]
	}
	var pageCount int
	if err := db.QueryRow(`SELECT "pageCount" FROM "Comic" WHERE "id" = ?`, comicID).Scan(&pageCount); err != nil {
		return 0, err
	}
	startPage = normalizePageIndex(startPage, pageCount)

	now := time.Now().UTC().Format(time.RFC3339)
	res, err := writeDB.Exec(`
		INSERT INTO "ReadingSession" ("comicId", "userId", "startPage", "startedAt")
		VALUES (?, ?, ?, ?)
	`, comicID, uid, startPage, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetReadingSessionComicID 根据会话 ID 获取关联的漫画 ID。
func GetReadingSessionComicID(sessionID int) (string, error) {
	var comicID string
	err := db.QueryRow(`SELECT "comicId" FROM "ReadingSession" WHERE "id" = ?`, sessionID).Scan(&comicID)
	return comicID, err
}

// EndReadingSession 完成一个阅读会话并更新漫画的总阅读时间。
func EndReadingSession(sessionID int, endPage int, duration int, userID ...string) error {
	tx, err := writeDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var comicID, sessionUserID string
	var endedAt sql.NullTime
	var pageCount int
	err = tx.QueryRow(`
		SELECT rs."comicId", rs."userId", rs."endedAt", c."pageCount"
		FROM "ReadingSession" rs
		JOIN "Comic" c ON c."id" = rs."comicId"
		WHERE rs."id" = ?
	`, sessionID).Scan(&comicID, &sessionUserID, &endedAt, &pageCount)
	if err != nil {
		return err
	}
	if endedAt.Valid {
		return nil
	}

	endPage = normalizePageIndex(endPage, pageCount)
	if duration < 0 {
		duration = 0
	}

	now := time.Now().UTC().Format(time.RFC3339)
	result, err := tx.Exec(`
		UPDATE "ReadingSession" SET "endedAt" = ?, "endPage" = ?, "duration" = ?
		WHERE "id" = ? AND "endedAt" IS NULL
	`, now, endPage, duration, sessionID)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated == 0 {
		return tx.Commit()
	}

	_, err = tx.Exec(`
		UPDATE "Comic" SET "totalReadTime" = "totalReadTime" + ? WHERE "id" = ?
	`, duration, comicID)
	if err != nil {
		return err
	}

	uid := sessionUserID
	if uid == "" && len(userID) > 0 {
		uid = userID[0]
	}
	if uid != "" {
		_, err = tx.Exec(`
			INSERT INTO "UserComicState" ("userId", "comicId", "totalReadTime")
			VALUES (?, ?, ?)
			ON CONFLICT("userId", "comicId") DO UPDATE SET "totalReadTime" = "totalReadTime" + ?
		`, uid, comicID, duration, duration)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ============================================================
// 阅读统计
// ============================================================

// ReadingStatsResult 保存聚合的阅读统计数据。
type ReadingStatsResult struct {
	TotalReadTime   int                 `json:"totalReadTime"`
	TotalSessions   int                 `json:"totalSessions"`
	TotalComicsRead int                 `json:"totalComicsRead"`
	RecentSessions  []RecentSessionItem `json:"recentSessions"`
	DailyStats      []DailyStatItem     `json:"dailyStats"`
}

type RecentSessionItem struct {
	ID         int     `json:"id"`
	ComicID    string  `json:"comicId"`
	ComicTitle string  `json:"comicTitle"`
	StartedAt  string  `json:"startedAt"`
	EndedAt    *string `json:"endedAt"`
	Duration   int     `json:"duration"`
	StartPage  int     `json:"startPage"`
	EndPage    int     `json:"endPage"`
}

// ReadingSessionRecord is the lossless storage DTO used by higher-level
// Work-aware statistics. ComicID always remains the physical Comic row ID.
type ReadingSessionRecord struct {
	ID          int
	UserID      string
	ComicID     string
	ContentType string
	LibraryID   string
	Title       string
	Genre       string
	CoverURL    string
	StartedAt   time.Time
	EndedAt     *time.Time
	Duration    int
	StartPage   int
	EndPage     int
}

// GetRecallPages takes the most recent distinct endpoints, never the pages between them.
func GetRecallPages(userID, comicID string, before int, inWork func(int) bool) ([]int, error) {
	if userID == "" || comicID == "" || before <= 0 {
		return nil, nil
	}
	// Resetting to unread can leave an older logical work cursor in place.
	rows, err := db.Query(`
		SELECT endPage, startPage FROM ReadingSession rs
		WHERE rs.userId = ? AND rs.comicId = ? AND rs.duration > 0
		  AND NOT EXISTS (
			SELECT 1 FROM UserComicState s WHERE s.userId = rs.userId AND s.comicId = rs.comicId
			  AND s.lastReadAt IS NULL AND s.lastReadPage = 0 AND s.readingStatus = ''
		  )
		ORDER BY `+normalizedSQLiteDateTimeExpr("rs.startedAt")+` DESC, rs.id DESC`, userID, comicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	const limit = 6
	seen := make(map[int]bool, limit)
	var pages []int
	for len(pages) < limit && rows.Next() {
		var end, start sql.NullInt64
		if err := rows.Scan(&end, &start); err != nil {
			return nil, err
		}
		for _, endpoint := range []sql.NullInt64{end, start} {
			if !endpoint.Valid || endpoint.Int64 < 0 || endpoint.Int64 >= int64(before) {
				continue
			}
			page := int(endpoint.Int64)
			if !seen[page] && inWork(page) {
				seen[page] = true
				pages = append(pages, page)
				if len(pages) == limit {
					break
				}
			}
		}
	}
	sort.Ints(pages)
	return pages, rows.Err()
}

// GetReadingSessionRecords returns lossless physical reading sessions for
// higher-level Work aggregation. Library filtering is applied before records
// leave the store so inaccessible titles cannot leak through statistics.
func GetReadingSessionRecords(userID string, libraryIDs []string, filterLibraryIDs bool) ([]ReadingSessionRecord, error) {
	conditions := []string{`rs."duration" > 0`}
	args := []interface{}{}
	if userID != "" {
		conditions = append(conditions, `rs."userId" = ?`)
		args = append(args, userID)
	}
	if filterLibraryIDs {
		if len(libraryIDs) == 0 {
			return []ReadingSessionRecord{}, nil
		}
		conditions = append(conditions, `c."libraryId" IN (`+placeholders(len(libraryIDs))+`)`)
		for _, libraryID := range libraryIDs {
			args = append(args, libraryID)
		}
	}
	startedAtExpr := normalizedSQLiteDateTimeExpr(`rs."startedAt"`)
	rows, err := db.Query(`
		SELECT rs."id", rs."userId", rs."comicId", c."type", c."libraryId",
		       c."title", c."genre", rs."startedAt", rs."endedAt",
		       rs."duration", rs."startPage", rs."endPage"
		FROM "ReadingSession" rs
		JOIN "Comic" c ON c."id" = rs."comicId"
		WHERE `+strings.Join(conditions, " AND ")+`
		ORDER BY `+startedAtExpr+` DESC, rs."id" DESC
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := []ReadingSessionRecord{}
	for rows.Next() {
		var record ReadingSessionRecord
		var endedAt sql.NullTime
		if err := rows.Scan(
			&record.ID, &record.UserID, &record.ComicID, &record.ContentType,
			&record.LibraryID, &record.Title, &record.Genre, &record.StartedAt,
			&endedAt, &record.Duration, &record.StartPage, &record.EndPage,
		); err != nil {
			return nil, err
		}
		record.CoverURL = BuildComicCoverURL(record.ComicID)
		if endedAt.Valid {
			value := endedAt.Time
			record.EndedAt = &value
		}
		result = append(result, record)
	}
	return result, rows.Err()
}

type DailyStatItem struct {
	Date     string `json:"date"`
	Duration int    `json:"duration"`
	Sessions int    `json:"sessions"`
}

// GetReadingStats 返回聚合的阅读统计数据（可按 userId 过滤）。
func GetReadingStats(userID ...string) (*ReadingStatsResult, error) {
	result := &ReadingStatsResult{
		RecentSessions: []RecentSessionItem{},
		DailyStats:     []DailyStatItem{},
	}
	startedAtExpr := normalizedSQLiteDateTimeExpr(`rs."startedAt"`)

	uidFilter := ""
	var args []interface{}
	if len(userID) > 0 && userID[0] != "" {
		uidFilter = ` AND rs."userId" = ?`
		args = append(args, userID[0])
	}

	// Recent 50 sessions
	rows, err := db.Query(`
		SELECT rs."id", rs."comicId", c."title", rs."startedAt", rs."endedAt",
		       rs."duration", rs."startPage", rs."endPage"
		FROM "ReadingSession" rs
		JOIN "Comic" c ON rs."comicId" = c."id"
		WHERE rs."duration" > 0`+uidFilter+`
		ORDER BY `+startedAtExpr+` DESC
		LIMIT 50
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var s RecentSessionItem
		var startedAt time.Time
		var endedAt sql.NullTime
		if err := rows.Scan(&s.ID, &s.ComicID, &s.ComicTitle, &startedAt, &endedAt, &s.Duration, &s.StartPage, &s.EndPage); err != nil {
			continue
		}
		s.StartedAt = startedAt.UTC().Format(time.RFC3339Nano)
		if endedAt.Valid {
			e := endedAt.Time.UTC().Format(time.RFC3339Nano)
			s.EndedAt = &e
		}
		result.RecentSessions = append(result.RecentSessions, s)
	}

	// Aggregates
	aggArgs := []interface{}{}
	aggFilter := ` WHERE "duration" > 0`
	if len(userID) > 0 && userID[0] != "" {
		aggFilter += ` AND "userId" = ?`
		aggArgs = append(aggArgs, userID[0])
	}
	db.QueryRow(`SELECT COALESCE(SUM("duration"), 0), COUNT(*) FROM "ReadingSession"`+aggFilter, aggArgs...).
		Scan(&result.TotalReadTime, &result.TotalSessions)

	db.QueryRow(`SELECT COUNT(DISTINCT "comicId") FROM "ReadingSession"`+aggFilter, aggArgs...).
		Scan(&result.TotalComicsRead)

	// Daily stats (last 30 days)
	thirtyDaysAgo := sqliteUTCDateTime(localDayStart(time.Now()).AddDate(0, 0, -30))
	dailyArgs := []interface{}{thirtyDaysAgo}
	dailyFilter := ""
	if len(userID) > 0 && userID[0] != "" {
		dailyFilter = ` AND rs."userId" = ?`
		dailyArgs = append(dailyArgs, userID[0])
	}
	dailyRows, err := db.Query(`
		SELECT DATE(`+startedAtExpr+`, 'localtime') as d, SUM(rs."duration"), COUNT(*)
		FROM "ReadingSession" rs
		WHERE `+startedAtExpr+` >= ? AND rs."duration" > 0`+dailyFilter+`
		GROUP BY d
		ORDER BY d ASC
	`, dailyArgs...)
	if err == nil {
		defer dailyRows.Close()
		for dailyRows.Next() {
			var ds DailyStatItem
			if dailyRows.Scan(&ds.Date, &ds.Duration, &ds.Sessions) == nil {
				result.DailyStats = append(result.DailyStats, ds)
			}
		}
	}

	return result, nil
}

// GetComicReadingHistory 返回单个漫画的最近 20 条阅读会话。
func GetComicReadingHistory(comicID string) ([]RecentSessionItem, error) {
	startedAtExpr := normalizedSQLiteDateTimeExpr(`rs."startedAt"`)
	rows, err := db.Query(`
		SELECT rs."id", rs."comicId", '' as title, rs."startedAt", rs."endedAt",
		       rs."duration", rs."startPage", rs."endPage"
		FROM "ReadingSession" rs
		WHERE rs."comicId" = ? AND rs."duration" > 0
		ORDER BY `+startedAtExpr+` DESC
		LIMIT 20
	`, comicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []RecentSessionItem
	for rows.Next() {
		var s RecentSessionItem
		var startedAt time.Time
		var endedAt sql.NullTime
		if err := rows.Scan(&s.ID, &s.ComicID, &s.ComicTitle, &startedAt, &endedAt, &s.Duration, &s.StartPage, &s.EndPage); err != nil {
			continue
		}
		s.StartedAt = startedAt.UTC().Format(time.RFC3339Nano)
		if endedAt.Valid {
			e := endedAt.Time.UTC().Format(time.RFC3339Nano)
			s.EndedAt = &e
		}
		sessions = append(sessions, s)
	}
	if sessions == nil {
		sessions = []RecentSessionItem{}
	}
	return sessions, nil
}

// ============================================================
// 重复检测
// ============================================================

// DuplicateGroup 表示一组重复的漫画。
type DuplicateGroup struct {
	Reason     string               `json:"reason"`
	Confidence int                  `json:"confidence"` // 置信度 0-100
	Details    string               `json:"details"`    // 详细说明
	Comics     []DuplicateComicInfo `json:"comics"`
}

type DuplicateComicInfo struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	Title     string `json:"title"`
	FileSize  int64  `json:"fileSize"`
	PageCount int    `json:"pageCount"`
	AddedAt   string `json:"addedAt"`
	CoverURL  string `json:"coverUrl"`
	Author    string `json:"author,omitempty"`
	Genre     string `json:"genre,omitempty"`
	Format    string `json:"format,omitempty"` // cbz, cbr, pdf, zip 等
}

// DetectDuplicates 通过多种策略查找重复漫画。
// 4 pass 检测：MD5 哈希（数据库预计算）→ 大小+页数 → 标准化标题 → 模糊标题匹配。
// libraryIDs 可选：如果非空，只在指定书库范围内检测重复。
// filterLibraryIDs 为 true 且 libraryIDs 为空时，强制返回空结果，用于无书库权限用户。
func DetectDuplicates(comicsDir string, libraryIDs []string, filterLibraryIDs bool) ([]DuplicateGroup, error) {
	var rows *sql.Rows
	var err error
	if filterLibraryIDs && len(libraryIDs) == 0 {
		return []DuplicateGroup{}, nil
	}
	if len(libraryIDs) > 0 {
		// 按书库过滤
		query := `SELECT "id", "filename", "title", "fileSize", "pageCount", "addedAt",
		        COALESCE("author", ''), COALESCE("genre", ''), COALESCE("md5Hash", ''), "seriesIndex"
			FROM "Comic" WHERE "libraryId" IN (` + placeholders(len(libraryIDs)) + `) ` + TitleSortOrderSQL("", "ASC")
		args := make([]interface{}, len(libraryIDs))
		for i, id := range libraryIDs {
			args[i] = id
		}
		rows, err = db.Query(query, args...)
	} else {
		rows, err = db.Query(`
			SELECT "id", "filename", "title", "fileSize", "pageCount", "addedAt",
			       COALESCE("author", ''), COALESCE("genre", ''), COALESCE("md5Hash", ''), "seriesIndex"
			FROM "Comic" ` + TitleSortOrderSQL("", "ASC") + `
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type comicInfo struct {
		ID          string
		Filename    string
		Title       string
		FileSize    int64
		PageCount   int
		AddedAt     time.Time
		Author      string
		Genre       string
		MD5Hash     string
		SeriesIndex float64
		format      string
		normalized  string
	}

	var comics []comicInfo
	for rows.Next() {
		var c comicInfo
		if err := rows.Scan(&c.ID, &c.Filename, &c.Title, &c.FileSize, &c.PageCount, &c.AddedAt, &c.Author, &c.Genre, &c.MD5Hash, &c.SeriesIndex); err != nil {
			return nil, err
		}
		c.format = strings.ToLower(strings.TrimPrefix(filepath.Ext(c.Filename), "."))
		c.MD5Hash = strings.ToLower(strings.TrimSpace(c.MD5Hash))
		comics = append(comics, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	toInfo := func(c comicInfo) DuplicateComicInfo {
		return DuplicateComicInfo{
			ID:        c.ID,
			Filename:  c.Filename,
			Title:     c.Title,
			FileSize:  c.FileSize,
			PageCount: c.PageCount,
			AddedAt:   c.AddedAt.UTC().Format(time.RFC3339Nano),
			CoverURL:  BuildComicCoverURL(c.ID),
			Author:    c.Author,
			Genre:     c.Genre,
			Format:    c.format,
		}
	}

	groups := []DuplicateGroup{}
	used := make([]bool, len(comics))
	addGroup := func(ids []int, reason string, confidence int, details string) {
		infos := make([]DuplicateComicInfo, 0, len(ids))
		var authors []string
		for _, i := range ids {
			used[i] = true
			infos = append(infos, toInfo(comics[i]))
			authors = append(authors, comics[i].Author)
		}
		if (reason == "sameName" || reason == "fuzzyName") && hasDuplicateAuthor(authors) {
			confidence += 15
			if reason == "fuzzyName" && confidence > 75 {
				confidence = 75
			}
		}
		groups = append(groups, DuplicateGroup{Reason: reason, Confidence: confidence, Details: details, Comics: infos})
	}

	// 只有相同的预计算 MD5 可以跨卷、跨格式匹配。
	hashes := make(map[string][]int)
	for i, c := range comics {
		if len(c.MD5Hash) == 32 && strings.Trim(c.MD5Hash, "0123456789abcdef") == "" {
			hashes[c.MD5Hash] = append(hashes[c.MD5Hash], i)
		}
	}
	for hash, ids := range hashes {
		if len(ids) > 1 {
			addGroup(ids, "sameFile", 100, fmt.Sprintf("MD5 hash identical (%s)", hash))
		}
	}

	// 先分区，避免大小相同或模糊匹配的中间节点把不同版本串起来。
	type edition struct {
		format, units string
		seriesIndex   float64
	}
	editions := make(map[edition][]int)
	for i := range comics {
		if used[i] {
			continue
		}
		c := &comics[i]
		title := normalizeTitleForSort(toSimplified(c.Title))
		c.normalized = strings.ReplaceAll(title, " ", "")
		key := edition{c.format, duplicateUnits(title, c.Filename), c.SeriesIndex}
		editions[key] = append(editions[key], i)
	}
	for _, partition := range editions {
		if len(partition) < 2 {
			continue
		}
		type sizePages struct {
			size  int64
			pages int
		}
		bySize := make(map[sizePages][]int)
		for _, i := range partition {
			c := &comics[i]
			if c.FileSize > 1 && c.PageCount > 0 {
				key := sizePages{c.FileSize, c.PageCount}
				bySize[key] = append(bySize[key], i)
			}
		}
		for key, ids := range bySize {
			if len(ids) > 1 {
				addGroup(ids, "sameSize", 80, fmt.Sprintf("File size: %d bytes, Pages: %d", key.size, key.pages))
			}
		}

		byTitle := make(map[string][]int)
		for _, i := range partition {
			if title := comics[i].normalized; !used[i] && title != "" {
				byTitle[title] = append(byTitle[title], i)
			}
		}
		for title, ids := range byTitle {
			if len(ids) > 1 {
				addGroup(ids, "sameName", 70, "Normalized title: "+title)
			}
		}

		var remaining []int
		var titles []string
		for _, i := range partition {
			if !used[i] && comics[i].normalized != "" {
				remaining = append(remaining, i)
				titles = append(titles, comics[i].normalized)
			}
		}
		if len(titles) < 2 {
			continue
		}
		for _, match := range fuzzyTitleGroups(titles) {
			var ids []int
			var names []string
			for _, j := range match.members {
				i := remaining[j]
				ids = append(ids, i)
				names = append(names, comics[i].Title)
			}
			details := fmt.Sprintf("Titles: %s (similarity: %.0f%%)", strings.Join(names, " ↔ "), match.minSimilarity*100)
			addGroup(ids, "fuzzyName", int(match.minSimilarity*65), details)
		}
	}

	// 组内保持查询顺序；组间同分时用唯一 ID 打破 map 迭代顺序的不确定性。
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Confidence == groups[j].Confidence {
			return groups[i].Comics[0].ID < groups[j].Comics[0].ID
		}
		return groups[i].Confidence > groups[j].Confidence
	})
	return groups, nil
}

// 标题可能被元数据覆盖成系列名，因此也检查文件名。不能用会删掉卷号的 normalizeTitle。
var duplicateUnitPattern = regexp.MustCompile(
	`第? *(\d+|[零〇一二三四五六七八九十百千万两]+) *([卷巻册话話章回集部季篇])` +
		`|([卷巻册话話章回集部季篇]|volume|vol|chapter|ch|episode|ep|part|book|season|\b[vc]) *(\d+|[零〇一二三四五六七八九十百千万两]+)` +
		`|([上中下]) *[卷巻篇册]` +
		`|第 *(\d+|[零〇一二三四五六七八九十百千万两]+)` +
		`|(?:^| |[\p{Han}])(\d+)$` +
		`|(?:^| )([上中下])$`)

var duplicateAttachedNumber = regexp.MustCompile(`[a-z](\d+)$`)

func duplicateUnits(title, filename string) string {
	units := func(s string) string {
		var key strings.Builder
		for _, m := range duplicateUnitPattern.FindAllStringSubmatch(s, -1) {
			// 前两种分别是“数字+单位”和“单位+数字”，其余为单独的序号。
			kind, n := m[2]+m[3], m[1]+m[4]+m[5]+m[6]+m[7]+m[8]
			switch kind {
			case "巻", "卷", "册", "volume", "vol", "v":
				kind = "卷"
			case "话", "話", "chapter", "ch", "c":
				kind = "话"
			}
			key.WriteString(kind + ":" + strings.TrimLeft(n, "0") + ";")
		}
		// 英文紧连尾号也可表示卷次。文件名须与书名对应，避免把 file1/file2 等存储编号当成卷次。
		if key.Len() == 0 && title != "" && strings.HasPrefix(s, title) {
			if m := duplicateAttachedNumber.FindStringSubmatch(s); m != nil {
				return ":" + strings.TrimLeft(m[1], "0") + ";"
			}
		}
		return key.String()
	}
	stem := FilenameToTitle(filepath.Base(strings.ReplaceAll(filename, `\`, "/")))
	fromTitle := units(title)
	fromFile := units(normalizeTitleForSort(toSimplified(stem)))
	if fromFile == "" || fromFile == fromTitle {
		return fromTitle
	}
	if fromTitle == "" {
		return fromFile
	}
	return fromTitle + "/" + fromFile
}

// 每对只回调一次。按 rune 长度递增建倒排，列表尾部即满足长度界的区间。
// 对长串 L，距离最多 k=L/5；选 k+1 个互不重叠的二元片段，单次编辑
// 最多破坏其中一个，故必有完整片段仍在短串中（包括 4 对 5 字的边界）。
func forEachFuzzyCandidate(titles []string, visit func(i, j int)) {
	type bigram [2]rune
	lengths := make([]int, len(titles))
	order := make([]int, len(titles))
	for i, title := range titles {
		lengths[i] = utf8.RuneCountInString(title)
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		return lengths[a] < lengths[b] || lengths[a] == lengths[b] && a < b
	})

	index := make(map[bigram][]int)
	seen := make([]int, len(titles))
	var probes []bigram
	for _, i := range order {
		chars := []rune(titles[i])
		n := len(chars)
		// 精确同名已在上一轮处理；不足 4 字不可能与不同标题达到 0.80。
		if n < 4 {
			continue
		}
		k := n / 5
		probes = probes[:0]
		for p := 1; p < n; p += 2 {
			probes = append(probes, bigram{chars[p-1], chars[p]})
		}
		// 优先探测稀有片段，避免所有标题都扫一遍常见前缀的长列表。
		sort.Slice(probes, func(a, b int) bool { return len(index[probes[a]]) < len(index[probes[b]]) })
		for _, gram := range probes[:k+1] {
			list := index[gram]
			for p := len(list) - 1; p >= 0; p-- {
				j := list[p]
				if lengths[j] < n-k {
					break
				}
				if seen[j] != i+1 {
					seen[j] = i + 1
					visit(j, i)
				}
			}
		}
		// 短串必须索引所有相邻位置，插入/删除会移动片段边界。
		for p := 1; p < n; p++ {
			gram := bigram{chars[p-1], chars[p]}
			list := index[gram]
			if len(list) == 0 || list[len(list)-1] != i {
				index[gram] = append(list, i)
			}
		}
	}
}

type fuzzyTitleGroup struct {
	members       []int
	minSimilarity float64
}

func fuzzyTitleGroups(titles []string) []fuzzyTitleGroup {
	parent := make([]int, len(titles))
	size := make([]int, len(titles))
	minimum := make([]float64, len(titles))
	for i := range titles {
		parent[i], size[i], minimum[i] = i, 1, 1
	}
	root := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	// 合并所有命中边（含桥接两组的边），只统计命中边的最低相似度，不再组内全量重算。
	forEachFuzzyCandidate(titles, func(i, j int) {
		sim := titleSimilarity(titles[i], titles[j])
		if sim < 0.80 {
			return
		}
		a, b := root(i), root(j)
		if size[a] < size[b] {
			a, b = b, a
		}
		if a != b {
			parent[b] = a
			size[a] += size[b]
		}
		if minimum[b] < minimum[a] {
			minimum[a] = minimum[b]
		}
		if sim < minimum[a] {
			minimum[a] = sim
		}
	})
	var groups []fuzzyTitleGroup
	positions := make(map[int]int)
	for i := range titles {
		r := root(i)
		if size[r] < 2 {
			continue
		}
		pos, ok := positions[r]
		if !ok {
			pos = len(groups)
			positions[r] = pos
			groups = append(groups, fuzzyTitleGroup{minSimilarity: minimum[r]})
		}
		groups[pos].members = append(groups[pos].members, i)
	}
	return groups
}

// hasDuplicateAuthor 检查作者列表中是否有相同的非空作者
func hasDuplicateAuthor(authors []string) bool {
	counts := make(map[string]int)
	for _, a := range authors {
		a = strings.TrimSpace(strings.ToLower(a))
		if a != "" {
			counts[a]++
		}
	}
	for _, cnt := range counts {
		if cnt >= 2 {
			return true
		}
	}
	return false
}

// titleSimilarity 计算两个标题的相似度 (0.0 ~ 1.0)，使用编辑距离。
func titleSimilarity(a, b string) float64 {
	if a == b {
		return 1.0
	}
	ra := []rune(a)
	rb := []rune(b)
	lenA := len(ra)
	lenB := len(rb)

	// 长度差异过大直接返回低相似度
	if lenA == 0 || lenB == 0 {
		return 0.0
	}
	lenDiff := lenA - lenB
	if lenDiff < 0 {
		lenDiff = -lenDiff
	}
	maxLen := lenA
	if lenB > maxLen {
		maxLen = lenB
	}
	if float64(lenDiff)/float64(maxLen) > 0.5 {
		return 0.0
	}

	// Levenshtein 距离（优化：只保留两行）
	prev := make([]int, lenB+1)
	curr := make([]int, lenB+1)
	for j := 0; j <= lenB; j++ {
		prev[j] = j
	}
	for i := 1; i <= lenA; i++ {
		curr[0] = i
		for j := 1; j <= lenB; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			curr[j] = min3(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	dist := prev[lenB]
	return 1.0 - float64(dist)/float64(maxLen)
}

func min3(a, b, c int) int {
	if a < b {
		if a < c {
			return a
		}
		return c
	}
	if b < c {
		return b
	}
	return c
}

// ============================================================
// 年度阅读报告
// ============================================================

// YearlyReadingReport 年度阅读报告数据。
type YearlyReadingReport struct {
	Year              int                     `json:"year"`
	TotalReadTime     int                     `json:"totalReadTime"`     // 总阅读时长(秒)
	TotalSessions     int                     `json:"totalSessions"`     // 总阅读次数
	TotalComicsRead   int                     `json:"totalComicsRead"`   // 阅读过的作品数
	TotalPagesRead    int                     `json:"totalPagesRead"`    // 翻阅总页数
	MonthlyStats      []MonthlyReadingStat    `json:"monthlyStats"`      // 月度统计
	TopComics         []TopReadComic          `json:"topComics"`         // 阅读时长Top10
	GenreDistribution []GenreDistributionItem `json:"genreDistribution"` // 类型分布
}

type MonthlyReadingStat struct {
	Month    int `json:"month"`
	Duration int `json:"duration"` // 秒
	Sessions int `json:"sessions"`
	Comics   int `json:"comics"`
}

type TopReadComic struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	CoverURL    string `json:"coverUrl,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	DetailHref  string `json:"detailHref,omitempty"`
	ReadTime    int    `json:"readTime"` // 秒
	Sessions    int    `json:"sessions"`
}

type GenreDistributionItem struct {
	Genre    string `json:"genre"`
	Count    int    `json:"count"`
	ReadTime int    `json:"readTime"`
}

// GetYearlyReadingReport 查询指定年份的阅读统计，可按用户过滤。
func GetYearlyReadingReport(year int, userID ...string) (*YearlyReadingReport, error) {
	startDate := sqliteUTCDateTime(time.Date(year, time.January, 1, 0, 0, 0, 0, time.Local))
	endDate := sqliteUTCDateTime(time.Date(year+1, time.January, 1, 0, 0, 0, 0, time.Local))
	startedAtExpr := normalizedSQLiteDateTimeExpr(`rs."startedAt"`)
	uid := ""
	if len(userID) > 0 {
		uid = userID[0]
	}
	userFilter := ""
	if uid != "" {
		userFilter = ` AND rs."userId" = ?`
	}
	queryArgs := func() []interface{} {
		args := []interface{}{startDate, endDate}
		if uid != "" {
			args = append(args, uid)
		}
		return args
	}

	report := &YearlyReadingReport{Year: year}

	// 1. 年度汇总
	err := db.QueryRow(`
		SELECT COALESCE(SUM("duration"), 0),
		       COUNT(*),
		       COUNT(DISTINCT "comicId"),
		       COALESCE(SUM("endPage" - "startPage"), 0)
		FROM "ReadingSession" rs
		WHERE `+startedAtExpr+` >= ? AND `+startedAtExpr+` < ? AND rs."duration" > 0`+userFilter,
		queryArgs()...).Scan(
		&report.TotalReadTime,
		&report.TotalSessions,
		&report.TotalComicsRead,
		&report.TotalPagesRead,
	)
	if err != nil {
		return nil, err
	}

	// 2. 月度统计
	rows, err := db.Query(`
		SELECT CAST(strftime('%m', `+startedAtExpr+`, 'localtime') AS INTEGER) as month,
		       COALESCE(SUM("duration"), 0),
		       COUNT(*),
		       COUNT(DISTINCT "comicId")
		FROM "ReadingSession" rs
		WHERE `+startedAtExpr+` >= ? AND `+startedAtExpr+` < ? AND rs."duration" > 0`+userFilter+`
		GROUP BY month ORDER BY month
	`, queryArgs()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	monthMap := make(map[int]MonthlyReadingStat)
	for rows.Next() {
		var s MonthlyReadingStat
		if err := rows.Scan(&s.Month, &s.Duration, &s.Sessions, &s.Comics); err == nil {
			monthMap[s.Month] = s
		}
	}
	// 填充12个月
	for m := 1; m <= 12; m++ {
		if s, ok := monthMap[m]; ok {
			report.MonthlyStats = append(report.MonthlyStats, s)
		} else {
			report.MonthlyStats = append(report.MonthlyStats, MonthlyReadingStat{Month: m})
		}
	}

	// 3. Top 10 最多阅读的作品
	topRows, err := db.Query(`
		SELECT rs."comicId", COALESCE(c."title", rs."comicId"),
		       SUM(rs."duration"), COUNT(*)
		FROM "ReadingSession" rs
		LEFT JOIN "Comic" c ON c."id" = rs."comicId"
		WHERE `+startedAtExpr+` >= ? AND `+startedAtExpr+` < ? AND rs."duration" > 0`+userFilter+`
		GROUP BY rs."comicId"
		ORDER BY SUM(rs."duration") DESC
		LIMIT 10
	`, queryArgs()...)
	if err != nil {
		return nil, err
	}
	defer topRows.Close()

	for topRows.Next() {
		var tc TopReadComic
		if err := topRows.Scan(&tc.ID, &tc.Title, &tc.ReadTime, &tc.Sessions); err == nil {
			report.TopComics = append(report.TopComics, tc)
		}
	}
	if report.TopComics == nil {
		report.TopComics = []TopReadComic{}
	}

	// 4. 类型分布
	genreRows, err := db.Query(`
		SELECT COALESCE(c."genre", '未分类'),
		       COUNT(DISTINCT c."id"),
		       COALESCE(SUM(rs."duration"), 0)
		FROM "ReadingSession" rs
		LEFT JOIN "Comic" c ON c."id" = rs."comicId"
		WHERE `+startedAtExpr+` >= ? AND `+startedAtExpr+` < ? AND rs."duration" > 0`+userFilter+`
		GROUP BY c."genre"
		ORDER BY SUM(rs."duration") DESC
	`, queryArgs()...)
	if err != nil {
		return nil, err
	}
	defer genreRows.Close()

	for genreRows.Next() {
		var g GenreDistributionItem
		if err := genreRows.Scan(&g.Genre, &g.Count, &g.ReadTime); err == nil {
			report.GenreDistribution = append(report.GenreDistribution, g)
		}
	}
	if report.GenreDistribution == nil {
		report.GenreDistribution = []GenreDistributionItem{}
	}

	return report, nil
}

// ============================================================
// 阅读历史彻底删除
// ============================================================

// DeleteReadingHistoryByComicIDs 从数据库彻底删除指定漫画的阅读会话记录，
// 并重置对应的阅读进度与状态（lastReadPage=0, lastReadAt=NULL, readingStatus=''）。
// 与 SetUserReadingStatus("") 的区别：这里会真正删除 ReadingSession 行，而不是仅隐藏。
func DeleteReadingHistoryByComicIDs(comicIDs []string, userID string) (int, error) {
	if len(comicIDs) == 0 {
		return 0, nil
	}
	ids := uniqueStrings(comicIDs)

	tx, err := writeDB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	deleted := 0
	for _, comicID := range ids {
		res, dErr := tx.Exec(`DELETE FROM "ReadingSession" WHERE "comicId" = ? AND "userId" = ?`, comicID, userID)
		if dErr != nil {
			return 0, dErr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted += int(n)
		}
		// 重置全局与该用户的阅读进度
		if err := resetUnitPositionsTx(tx, userID, &comicID); err != nil {
			return 0, err
		}
		if userID != "" {
			_, _ = tx.Exec(`
				INSERT INTO "UserComicState" ("userId", "comicId", "lastReadPage", "lastReadAt", "readingStatus", "totalReadTime")
				VALUES (?, ?, 0, NULL, '', 0)
				ON CONFLICT("userId", "comicId") DO UPDATE SET
					"lastReadPage" = 0, "lastReadAt" = NULL, "readingStatus" = '', "totalReadTime" = 0
			`, userID, comicID)
		}
		_, _ = tx.Exec(`UPDATE "Comic" SET "lastReadPage" = 0, "lastReadAt" = NULL, "readingStatus" = '' WHERE "id" = ?`, comicID)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

// DeleteAllReadingHistory 彻底删除当前用户的全部阅读会话记录并重置所有阅读进度。
func DeleteAllReadingHistory(userID string) (int, error) {
	if userID == "" {
		return 0, fmt.Errorf("userID is required")
	}
	tx, err := writeDB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM "ReadingSession" WHERE "userId" = ?`, userID)
	if err != nil {
		return 0, err
	}
	deleted, _ := res.RowsAffected()
	if _, err := tx.Exec(`
		UPDATE "UserComicState"
		SET "lastReadPage" = 0, "lastReadAt" = NULL, "readingStatus" = '', "totalReadTime" = 0
		WHERE "userId" = ?
	`, userID); err != nil {
		return 0, err
	}
	if err := resetUnitPositionsTx(tx, userID, nil); err != nil {
		return 0, err
	}
	return int(deleted), tx.Commit()
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
