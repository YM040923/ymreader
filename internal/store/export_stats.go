package store

import (
	"database/sql"
	"time"
)

// ExportStats 保留原 readingStats 的字段和正时长口径。最近会话由明细流填充。
type ExportStats struct {
	ReadingStatsResult
	TodayReadTime   int              `json:"todayReadTime"`
	WeekReadTime    int              `json:"weekReadTime"`
	CurrentStreak   int              `json:"currentStreak"`
	LongestStreak   int              `json:"longestStreak"`
	AvgPagesPerHour float64          `json:"avgPagesPerHour"`
	MonthlyStats    []map[string]any `json:"monthlyStats"`
	GenreStats      []map[string]any `json:"genreStats"`
}

// GetEnhancedReadingStats 不限制书库；导出时所有聚合也必须先过滤可见文件。
func (e *ReadingExport) Stats(now time.Time) (*ExportStats, error) {
	from, args := e.sessionScope()
	from += ` AND rs.duration > 0`
	stats := &ExportStats{
		ReadingStatsResult: ReadingStatsResult{DailyStats: []DailyStatItem{}, RecentSessions: []RecentSessionItem{}},
		MonthlyStats:       []map[string]any{},
		GenreStats:         []map[string]any{},
	}
	err := db.QueryRow(`SELECT COALESCE(SUM(rs.duration),0), COUNT(*), COUNT(DISTINCT rs.comicId),
		COALESCE(3600.0 * SUM(CASE WHEN rs.endPage > rs.startPage THEN rs.endPage-rs.startPage END)
		/ SUM(CASE WHEN rs.endPage > rs.startPage THEN rs.duration END), 0)`+from, args...).Scan(
		&stats.TotalReadTime, &stats.TotalSessions, &stats.TotalComicsRead, &stats.AvgPagesPerHour)
	if err != nil {
		return nil, err
	}

	start := normalizedSQLiteDateTimeExpr("rs.startedAt")
	today := localDayStart(now)
	week := localWeekStart(now)
	var previous time.Time
	streak := 0
	err = walkExportRows(`SELECT DATE(`+start+`, 'localtime') AS day, SUM(rs.duration), COUNT(*)`+from+`
		GROUP BY day ORDER BY day`, args, func(rows *sql.Rows) error {
		var d DailyStatItem
		if err := rows.Scan(&d.Date, &d.Duration, &d.Sessions); err != nil {
			return err
		}
		day, err := time.ParseInLocation("2006-01-02", d.Date, time.Local)
		if err != nil {
			return err
		}
		if !day.Equal(previous.AddDate(0, 0, 1)) {
			streak = 0
		}
		streak++
		previous = day
		stats.LongestStreak = max(stats.LongestStreak, streak)
		if day.Equal(today) || day.Equal(today.AddDate(0, 0, -1)) {
			stats.CurrentStreak = streak
		}
		if day.Equal(today) {
			stats.TodayReadTime = d.Duration
		}
		if !day.Before(week) && day.Before(week.AddDate(0, 0, 7)) {
			stats.WeekReadTime += d.Duration
		}
		if !day.Before(today.AddDate(0, 0, -90)) {
			stats.DailyStats = append(stats.DailyStats, d)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	err = walkExportRows(`SELECT strftime('%Y-%m', `+start+`, 'localtime') AS month,
		SUM(rs.duration), COUNT(*), COUNT(DISTINCT rs.comicId)`+from+` AND `+start+` >= ?
		GROUP BY month ORDER BY month`, append(args, sqliteUTCDateTime(today.AddDate(-1, 0, 0))), func(rows *sql.Rows) error {
		var month string
		var duration, sessions, comics int
		if err := rows.Scan(&month, &duration, &sessions, &comics); err != nil {
			return err
		}
		stats.MonthlyStats = append(stats.MonthlyStats, map[string]any{
			"month": month, "duration": duration, "sessions": sessions, "comics": comics,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	err = walkExportRows(`SELECT c.genre, SUM(rs.duration), COUNT(DISTINCT rs.comicId)`+from+`
		AND c.genre != '' GROUP BY c.genre ORDER BY SUM(rs.duration) DESC, c.genre LIMIT 10`, args, func(rows *sql.Rows) error {
		var genre string
		var duration, count int
		if err := rows.Scan(&genre, &duration, &count); err != nil {
			return err
		}
		stats.GenreStats = append(stats.GenreStats, map[string]any{
			"genre": genre, "totalTime": duration, "comicCount": count,
		})
		return nil
	})
	return stats, err
}
