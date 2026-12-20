package service

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// Only manual calls with omitted ComicIDs may resolve a scope. An explicit
// empty selection (including a filtered-out batch) must never become "all".
type ScanRuleRunOptions struct {
	BatchID       string
	ComicIDs      []string
	DryRun        bool
	Manual        bool
	OverrideRules *config.ScanRulesConfig
	ScanBatchID   string // optional guard against applying a different scan than the one previewed
}

type ScanRuleRunResult struct {
	BatchID            string                  `json:"batchId"`
	Total              int                     `json:"total"`
	PhysicalTotal      int                     `json:"physicalTotal"`
	AICandidates       int                     `json:"aiCandidates"`
	Inferred           int                     `json:"inferred"`
	DirectoryOrganized int                     `json:"directoryOrganized"`
	Skipped            int                     `json:"skipped"`
	Failed             int                     `json:"failed"`
	DryRun             bool                    `json:"dryRun"`
	Duration           int64                   `json:"durationMs"`
	Notice             string                  `json:"notice,omitempty"`
	Plans              []directoryOrganizePlan `json:"plans,omitempty"`
	Errors             []string                `json:"errors,omitempty"`
}

// Preview feedback lives only in the response, not in the operations table.
func (r *ScanRuleRunResult) record(entry store.ScanRuleOpLog) {
	if entry.Status == "failed" && len(r.Errors) < 5 {
		r.Errors = append(r.Errors, entry.Message)
	}
	if !r.DryRun {
		entry.BatchID = r.BatchID
		_ = store.InsertScanRuleOpLog(entry)
	}
}

func (r *ScanRuleRunResult) advance() {
	updateProgress(func(p *ScanRuleProgress) {
		p.Current++
		p.Inferred, p.DirectoryOrganized = r.Inferred, r.DirectoryOrganized
		p.Skipped, p.Failed = r.Skipped, r.Failed
	})
}

type ScanRuleProgress struct {
	Running            bool   `json:"running"`
	BatchID            string `json:"batchId,omitempty"`
	Stage              string `json:"stage"`
	StageLabel         string `json:"stageLabel,omitempty"`
	Current            int    `json:"current"`
	Total              int    `json:"total"`
	Inferred           int    `json:"inferred"`
	DirectoryOrganized int    `json:"directoryOrganized"`
	Skipped            int    `json:"skipped"`
	Failed             int    `json:"failed"`
	DryRun             bool   `json:"dryRun"`
	CurrentDir         string `json:"currentDir,omitempty"`
	StartedAt          int64  `json:"startedAt,omitempty"`
	UpdatedAt          int64  `json:"updatedAt,omitempty"`
	FinishedAt         int64  `json:"finishedAt,omitempty"`
	Manual             bool   `json:"manual"`
	Error              string `json:"error,omitempty"`
}

var (
	ErrScanRulesBusy  = errors.New("入库后任务正在运行，请稍后再试")
	ErrScanBatchStale = errors.New("最近一次本地扫描已变化，请刷新新增范围后重新预览")
	scanRuleProgress  ScanRuleProgress
	scanRuleProgMu    sync.RWMutex
)

func GetScanRulesProgress() ScanRuleProgress {
	scanRuleProgMu.RLock()
	defer scanRuleProgMu.RUnlock()
	return scanRuleProgress
}

func resetProgress(batchID string, manual, dryRun bool) {
	now := time.Now().UnixMilli()
	scanRuleProgMu.Lock()
	scanRuleProgress = ScanRuleProgress{
		Running: true, BatchID: batchID, Stage: "collecting", StageLabel: "收集目标文件",
		Manual: manual, DryRun: dryRun, StartedAt: now, UpdatedAt: now,
	}
	scanRuleProgMu.Unlock()
}

func updateProgress(fn func(p *ScanRuleProgress)) {
	scanRuleProgMu.Lock()
	fn(&scanRuleProgress)
	scanRuleProgress.UpdatedAt = time.Now().UnixMilli()
	scanRuleProgMu.Unlock()
}

func finishProgress(errMsg string) {
	updateProgress(func(p *ScanRuleProgress) {
		p.Running = false
		p.Stage = "done"
		p.StageLabel = "已完成"
		p.FinishedAt = time.Now().UnixMilli()
		p.Error = errMsg
		if errMsg != "" {
			p.StageLabel = "执行失败"
		}
	})
}

func genBatchID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("batch-%d", time.Now().UnixNano())
	}
	return time.Now().UTC().Format("20060102-150405-") + hex.EncodeToString(b[:])
}

// Last completed local scan, not a time window and not the last non-empty
// scan. This is intentionally process-local. Never fall back to old records.
type ScanRuleAdditions struct {
	BatchID    string `json:"batchId"`
	Added      int    `json:"added"`
	FinishedAt int64  `json:"finishedAt"`
	ids        []string
	db         *sql.DB
}

var scanRuleLatest struct {
	sync.RWMutex
	batch ScanRuleAdditions
}

func LatestScanRuleAdditions() ScanRuleAdditions {
	scanRuleLatest.RLock()
	defer scanRuleLatest.RUnlock()
	if scanRuleLatest.batch.db != store.DB() {
		return ScanRuleAdditions{}
	}
	return scanRuleLatest.batch
}

// The slot is shared with synchronous manual runs. Hand it directly to the
// next automatic batch so no scanner races a manual run or drops its IDs.
type scanRuleQueue struct {
	sync.Mutex
	running bool
	pending []*ScanRuleRunOptions
}

var scanRuleJobs scanRuleQueue

func IsScanRulesRunning() bool {
	scanRuleJobs.Lock()
	defer scanRuleJobs.Unlock()
	return scanRuleJobs.running
}

func (q *scanRuleQueue) claim(auto *ScanRuleRunOptions) bool {
	q.Lock()
	defer q.Unlock()
	if q.running {
		if auto != nil {
			q.pending = append(q.pending, auto)
		}
		return false
	}
	q.running = true
	return true
}

func (q *scanRuleQueue) release() *ScanRuleRunOptions {
	q.Lock()
	defer q.Unlock()
	if len(q.pending) == 0 {
		q.running = false
		return nil
	}
	next := q.pending[0]
	q.pending[0] = nil
	q.pending = q.pending[1:]
	return next
}

func releaseScanRuleSlot() {
	if next := scanRuleJobs.release(); next != nil {
		go runAutomaticScanRules(next)
	}
}

func runAutomaticScanRules(opts *ScanRuleRunOptions) {
	defer releaseScanRuleSlot()
	// Do not carry an obsolete move permission across a settings change,
	// or apply a newly broadened filter to an already queued scan.
	cfg := config.GetSiteConfig()
	if !reflect.DeepEqual(cfg.ResolvedScanRules(), opts.OverrideRules) {
		log.Printf("[scan-rules] skipped batch=%s: settings changed", opts.BatchID)
		return
	}
	if _, err := executeScanRules(*opts); err != nil {
		log.Printf("[scan-rules] batch=%s: %v", opts.BatchID, err)
	}
}

// RunScanRulesForNewlyAdded receives the scanner's insert set, never its
// combined new/changed list. Capture all-mode IDs now, not when the slot frees.
func RunScanRulesForNewlyAdded(addedIDs []string) {
	batch := ScanRuleAdditions{
		BatchID: genBatchID(), Added: len(addedIDs), FinishedAt: time.Now().UnixMilli(),
		ids: append([]string(nil), addedIDs...), db: store.DB(),
	}
	scanRuleLatest.Lock()
	scanRuleLatest.batch = batch
	scanRuleLatest.Unlock()
	if batch.Added == 0 {
		return
	}
	cfg := config.GetSiteConfig()
	rules := cfg.ResolvedScanRules()
	if !rules.Enabled || rules.ApplyOn == "manual" || (!rules.AIInfer.Enabled && !rules.DirectoryOrganize.Enabled) {
		return
	}
	ids, err := automaticScanRuleIDs(batch.ids, rules.ApplyOn)
	if err != nil {
		log.Printf("[scan-rules] batch=%s: %v", batch.BatchID, err)
		return
	}
	if len(ids) == 0 {
		return
	}
	opts := &ScanRuleRunOptions{BatchID: batch.BatchID, ComicIDs: ids, OverrideRules: rules}
	if scanRuleJobs.claim(opts) {
		go runAutomaticScanRules(opts)
	}
}

// RunScanRules is synchronous for API callers. A busy manual request gets an
// explicit conflict; only scanner-originated batches are queued.
func RunScanRules(opts ScanRuleRunOptions) (*ScanRuleRunResult, error) {
	if !scanRuleJobs.claim(nil) {
		return nil, ErrScanRulesBusy
	}
	defer releaseScanRuleSlot()
	return executeScanRules(opts)
}

func executeScanRules(opts ScanRuleRunOptions) (result *ScanRuleRunResult, err error) {
	startedAt := time.Now()
	cfg := config.SiteConfig{ScanRules: opts.OverrideRules}
	if cfg.ScanRules == nil {
		cfg = config.GetSiteConfig()
	}
	rules := cfg.ResolvedScanRules()
	if opts.BatchID == "" {
		opts.BatchID = genBatchID()
	}
	resetProgress(opts.BatchID, opts.Manual, opts.DryRun)
	defer func() {
		if err != nil {
			finishProgress(err.Error())
			return
		}
		result.Duration = time.Since(startedAt).Milliseconds()
		finishProgress("")
	}()
	result = &ScanRuleRunResult{BatchID: opts.BatchID, DryRun: opts.DryRun}
	if !rules.Enabled || (!opts.Manual && rules.ApplyOn == "manual") {
		result.Notice = "未启用此触发方式"
		return result, nil
	}
	if err := ValidateScanRules(rules); err != nil {
		return nil, err
	}
	if !rules.AIInfer.Enabled && !rules.DirectoryOrganize.Enabled {
		result.Notice = "未选择入库后操作"
		return result, nil
	}

	ids := opts.ComicIDs
	if opts.Manual && ids == nil {
		if rules.ApplyOn == "all" {
			ids, err = localScanRuleIDs(nil)
			if err != nil {
				return nil, err
			}
		} else {
			latest := LatestScanRuleAdditions()
			if opts.ScanBatchID != "" && latest.BatchID != opts.ScanBatchID {
				return nil, ErrScanBatchStale
			}
			ids = latest.ids
			if len(ids) == 0 {
				result.Notice = "最近一次本地扫描没有新增记录，或服务重启后尚未扫描"
				return result, nil
			}
		}
	}
	updateProgress(func(p *ScanRuleProgress) {
		p.Stage, p.StageLabel, p.Total = "filtering", "筛选本地文件", len(ids)
	})
	items, err := scanRuleItems(ids, rules.Filters)
	if err != nil {
		return nil, err
	}
	result.PhysicalTotal = len(items)
	if len(items) == 0 {
		result.Notice = "没有符合条件的本地文件"
		return result, nil
	}
	works, err := buildScanRuleWorks(items)
	if err != nil {
		return nil, err
	}
	result.Total = len(works)
	// Shelf persistence belongs to the scanner. Never upsert a partial Work
	// (which could replace its cover or title) just to preview or link files.
	if rules.AIInfer.Enabled {
		if err := runAIInferWorkAction(result, works, items, rules.AIInfer); err != nil {
			return nil, err
		}
	}
	if rules.DirectoryOrganize.Enabled {
		runDirectoryOrganizeAction(result, items, rules.DirectoryOrganize, workRootForComic(works))
	}
	return result, nil
}

func meetsConfidence(actual, required string) bool {
	rank := func(s string) int {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "high":
			return 3
		case "medium":
			return 2
		case "low":
			return 1
		}
		return 0
	}
	return rank(required) > 0 && rank(actual) >= rank(required)
}
