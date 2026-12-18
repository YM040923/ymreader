package service

import (
	"fmt"
	"slices"
	"strconv"
)

type DataQAFixPlan struct {
	IssueID     string `json:"issueId"`
	IssueType   string `json:"issueType"`
	EntityType  string `json:"entityType"`
	EntityID    string `json:"entityId"`
	Action      string `json:"action"`
	Safe        bool   `json:"safe"`
	CurrentVal  string `json:"currentVal,omitempty"`
	ExpectedVal string `json:"expectedVal,omitempty"`
	Message     string `json:"message"`

	issue DataQAIssue
}

type DataQASkip struct {
	IssueID string `json:"issueId"`
	Reason  string `json:"reason"`
}

type DataQAFixPreviewResult struct {
	DryRun       bool                  `json:"dryRun"`
	TotalPlanned int                   `json:"totalPlanned"`
	Plans        []DataQAFixPlan       `json:"plans"`
	Skipped      []DataQASkip          `json:"skipped"`
	Errors       []DataQAFixResultItem `json:"errors"`
}

var qaActions = map[string]string{
	"TOTAL_TIME_ZERO":       "RECALCULATE_TOTAL_READ_TIME",
	"UCS_TOTAL_TIME_ZERO":   "RECALCULATE_UCS_TOTAL_READ_TIME",
	"ORPHAN_TAG":            "DELETE_ORPHAN_TAG",
	"ORPHAN_CATEGORY":       "DELETE_ORPHAN_CATEGORY",
	"SESSION_ORPHAN":        "CLOSE_ORPHAN_SESSION",
	"SESSION_ZERO_DURATION": "RECALCULATE_ZERO_DURATION_SESSION",
	"PAGE_COUNT_ZERO":       "RESCAN_LOCAL_PAGE_COUNT",
	"PAGE_COUNT_NEGATIVE":   "RESCAN_LOCAL_PAGE_COUNT",
}

// BuildFixPreview 与执行共用筛选和验证；显式过滤器始终取交集，空选择不等于全部。
func BuildFixPreview(issueTypes, issueIDs []string, fixAll bool) (*DataQAFixPreviewResult, error) {
	result := &DataQAFixPreviewResult{DryRun: true, Plans: []DataQAFixPlan{}, Skipped: []DataQASkip{}, Errors: []DataQAFixResultItem{}}
	if !fixAll && len(issueTypes) == 0 && len(issueIDs) == 0 {
		return result, nil
	}
	// 兼容显式请求补算整个类型的旧客户端；普通巡检和按 ID 修复不含正常短读。
	validateBounds := len(issueIDs) == 0 && slices.Contains(issueTypes, "SESSION_ZERO_DURATION")
	issues, err := scanDataIssues(validateBounds)
	if err != nil {
		return nil, fmt.Errorf("scan failed: %w", err)
	}
	seen := make(map[string]bool)
	pageBudget := qaPageLimit
	for _, i := range issues {
		if len(issueIDs) > 0 && !slices.Contains(issueIDs, i.ID) {
			continue
		}
		seen[i.ID] = true
		if len(issueTypes) > 0 && !slices.Contains(issueTypes, i.IssueType) {
			continue
		}
		if validateBounds && i.boundsError {
			result.Errors = append(result.Errors, DataQAFixResultItem{
				IssueID: i.ID, IssueType: i.IssueType, EntityType: i.EntityType, EntityID: i.EntityID,
				Action: qaActions[i.IssueType], Before: i.CurrentVal, Reason: i.Message,
			})
			continue
		}
		if !i.AutoFixable || qaActions[i.IssueType] == "" {
			result.Skipped = append(result.Skipped, DataQASkip{i.ID, i.Message})
			continue
		}
		if i.page != nil {
			if pageBudget == 0 {
				result.Skipped = append(result.Skipped, DataQASkip{i.ID, "已达本次本地重扫上限"})
				continue
			}
			pageBudget--
			count, err := i.page.count()
			if err != nil {
				result.Skipped = append(result.Skipped, DataQASkip{i.ID, err.Error()})
				continue
			}
			i.ExpectedVal = strconv.Itoa(count)
		}
		result.Plans = append(result.Plans, DataQAFixPlan{
			IssueID: i.ID, IssueType: i.IssueType, EntityType: i.EntityType, EntityID: i.EntityID,
			Action: qaActions[i.IssueType], Safe: true, CurrentVal: i.CurrentVal,
			ExpectedVal: i.ExpectedVal, Message: i.Message, issue: i,
		})
	}
	for _, id := range issueIDs {
		if !seen[id] {
			result.Skipped = append(result.Skipped, DataQASkip{id, "记录已变更或不再符合巡检条件，请刷新。"})
			seen[id] = true
		}
	}
	result.TotalPlanned = len(result.Plans)
	return result, nil
}
