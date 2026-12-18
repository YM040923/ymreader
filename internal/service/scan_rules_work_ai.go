package service

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// Infer once per work. Preview is always offline: it counts eligible works,
// not imagined successes, and never even loads the AI credentials.
func runAIInferWorkAction(result *ScanRuleRunResult, works []Work, items []store.ComicListItem, rule *config.AIInferRule) error {
	updateProgress(func(p *ScanRuleProgress) {
		p.Stage, p.StageLabel = "ai_infer", "AI 作品资料"
		p.Total, p.Current = len(works), 0
	})
	var cfg AIConfig
	if !result.DryRun {
		cfg = LoadAIConfig()
		if !cfg.EnableCloudAI || strings.TrimSpace(cfg.CloudAPIKey) == "" {
			result.Notice = "未配置云端 AI，已跳过作品资料补全"
			result.Skipped += len(works)
			result.record(store.ScanRuleOpLog{Action: "ai_infer", Status: "skipped", Message: result.Notice})
			updateProgress(func(p *ScanRuleProgress) { p.Skipped, p.Current = result.Skipped, p.Total })
			return nil
		}
	}

	var libraries []string
	protected := make(map[string]bool)
	for _, c := range items {
		libraries = append(libraries, c.LibraryID)
		protected[c.ID] = ManualMetadata(c.MetadataSource)
	}
	memberships, err := store.GetWorkMemberships(uniqueNonEmptyStrings(libraries), true)
	if err != nil {
		return err
	}
	for _, work := range works {
		for _, unit := range work.Units {
			if protected[unit.ComicID] || memberships[unit.ComicID] != "" {
				work.ManualMembership = true
				break
			}
		}
		name := path.Base(strings.TrimSuffix(work.RootPath, "/"))
		updateProgress(func(p *ScanRuleProgress) { p.CurrentDir = name })
		entry := store.ScanRuleOpLog{ComicID: work.RepresentativeComicID, Action: "ai_infer", FromValue: work.Title}
		candidate, inferred, err := inferScanRuleWork(cfg, work, name, rule, result.DryRun)
		if candidate {
			result.AICandidates++
		}
		switch {
		case err != nil:
			result.Failed++
			entry.Status, entry.Message = "failed", fmt.Sprintf("%s：%v", name, err)
			result.record(entry)
		case inferred != nil:
			result.Inferred++
			payload, _ := json.Marshal(inferred)
			entry.Status, entry.ToValue, entry.Message = "success", string(payload), "workId="+work.ID
			result.record(entry)
		case !result.DryRun || !candidate:
			result.Skipped++
		}
		result.advance()
	}
	return nil
}

func scanRuleAIAllowed(work Work, logical *store.LogicalWork) bool {
	if work.ManualMembership || isManualWorkID(work.ID) || isDrive115Source(work.RepresentativeComicID, work.LibraryID, work.RootPath) ||
		ManualMetadata(work.MetadataSource) || MetadataWorkProtected(logical) {
		return false
	}
	if logical == nil {
		return true
	}
	source := strings.TrimSpace(logical.MetadataSource)
	return (work.LibraryID == "" || logical.LibraryID == work.LibraryID) &&
		!isDrive115Source(logical.CoverComicID, logical.LibraryID, logical.RootPath) &&
		(source == "" || strings.EqualFold(source, "ai_scan_rules"))
}

func inferScanRuleWork(cfg AIConfig, work Work, name string, rule *config.AIInferRule, dryRun bool) (bool, *InferredTitleStructure, error) {
	logical, err := store.GetLogicalWork(work.ID)
	if err != nil || !scanRuleAIAllowed(work, logical) {
		return false, nil, err
	}
	if logical != nil {
		applyLogicalFields(&work, *logical)
	}
	samples := workInferenceSamples(work)
	if len(samples) == 0 || (!rule.OverwriteTitle && work.Title != "" && work.Author != "" &&
		work.Publisher != "" && work.Language != "" && work.Genre != "" && work.Year != nil) {
		return false, nil, nil
	}
	if dryRun {
		return true, nil, nil
	}
	structured, err := AIInferTitleStructure(cfg, name, samples, work.Title)
	if err != nil || structured == nil || sanitizeTitle(structured.Title) == "" || !meetsConfidence(structured.Confidence, rule.MinConfidence) {
		return true, nil, err
	}
	applied, err := applyInferredToLogicalWork(work, structured, rule.OverwriteTitle, false)
	if err != nil || !applied {
		return true, nil, err
	}
	return true, structured, nil
}

func workInferenceSamples(work Work) []string {
	samples := make([]string, 0, 8)
	seen := make(map[string]struct{})
	for _, unit := range work.Units {
		value := strings.TrimSpace(unit.DisplayLabel)
		if value == "" {
			value = strings.TrimSpace(unit.Title)
		}
		if (value == "" || value == "全文") && unit.RelativePath != "" {
			value = path.Base(strings.TrimSuffix(unit.RelativePath, "/"))
		}
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		samples = append(samples, value)
		if len(samples) == 8 {
			break
		}
	}
	if len(samples) == 0 && strings.TrimSpace(work.Title) != "" {
		samples = append(samples, work.Title)
	}
	return samples
}

func applyInferredToLogicalWork(work Work, structured *InferredTitleStructure, overwriteTitle, dryRun bool) (bool, error) {
	if structured == nil {
		return false, nil
	}
	// Recheck after the potentially slow network request. Never write individual
	// volumes, and never replace a nonempty secondary field or manual source.
	logical, err := store.GetLogicalWork(work.ID)
	if err != nil || !scanRuleAIAllowed(work, logical) {
		return false, err
	}
	missing := logical == nil
	if missing {
		logical = &store.LogicalWork{ID: work.ID, LibraryID: work.LibraryID, Title: work.Title}
	}
	var sets []string
	var args []any
	title := sanitizeTitle(structured.Title)
	if title != "" && title != logical.Title && (logical.Title == "" || overwriteTitle) {
		sets = append(sets, `title=?, sortTitle=?`)
		args = append(args, title, store.BuildTitleSortKey(title))
	}
	fill := func(field, saved, displayed, value string) {
		if saved == "" && displayed == "" && strings.TrimSpace(value) != "" {
			sets = append(sets, field+"=?")
			args = append(args, strings.TrimSpace(value))
		}
	}
	fill("author", logical.Author, work.Author, structured.Author)
	fill("publisher", logical.Publisher, work.Publisher, structured.Publisher)
	fill("language", logical.Language, work.Language, structured.Language)
	fill("genre", logical.Genre, work.Genre, structured.Genre)
	if logical.Year == nil && work.Year == nil && structured.Year != nil {
		sets = append(sets, "year=?")
		args = append(args, *structured.Year)
	}
	if len(sets) == 0 || dryRun {
		return len(sets) != 0, nil
	}
	if missing {
		// Older imports may not yet have a work record. Seed only the selected
		// host, and only after inference produced a writable field.
		if err := store.UpsertDetectedLogicalWorks([]store.LogicalWorkSeed{{
			ID: work.ID, LibraryID: work.LibraryID, RootPath: work.RootPath,
			ContentType: "comic", Title: work.Title, CoverComicID: work.CoverComicID,
		}}); err != nil {
			return false, err
		}
	}
	// The general metadata writer is unconditional. Keep the lock/source and
	// original field checks in the write itself so a concurrent manual edit wins.
	args = append(args, time.Now().UTC(), work.ID, logical.LibraryID, logical.Title,
		logical.Author, logical.Publisher, logical.Language, logical.Genre, logical.Year)
	res, err := store.DB().Exec(`UPDATE LogicalWork SET `+strings.Join(sets, ", ")+`, metadataSource='ai_scan_rules', updatedAt=?
		WHERE id=? AND libraryId=? AND metadataLocked=0 AND missingSince IS NULL
		AND lower(trim(metadataSource)) IN ('','ai_scan_rules') AND title=? AND author=?
		AND publisher=? AND language=? AND genre=? AND year IS ?`, args...)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	var tags []string
	if structured.ScanGroup != "" {
		tags = append(tags, "扫描组:"+structured.ScanGroup)
	}
	if structured.Version != "" {
		tags = append(tags, "版本:"+structured.Version)
	}
	if structured.Status != "" {
		tags = append(tags, "状态:"+structured.Status)
	}
	if len(tags) > 0 {
		if err := store.AddLogicalWorkAndComicTags([]string{work.ID}, nil, tags); err != nil {
			return false, fmt.Errorf("作品资料已更新，但标签写入失败：%w", err)
		}
	}
	return true, nil
}
