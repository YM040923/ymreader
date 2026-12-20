package handler

import (
	"net/http"
	"reflect"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// ScanRulesHandler 处理 /api/scan-rules 系列接口。
type ScanRulesHandler struct{}

func NewScanRulesHandler() *ScanRulesHandler {
	return &ScanRulesHandler{}
}

// GET /api/scan-rules — 获取当前扫描规则配置（以默认值填充）。
func (h *ScanRulesHandler) Get(c *gin.Context) {
	cfg := config.GetSiteConfig()
	rules := cfg.ResolvedScanRules()
	c.JSON(http.StatusOK, gin.H{
		"rules":      rules,
		"running":    service.IsScanRulesRunning(),
		"latestScan": service.LatestScanRuleAdditions(),
	})
}

// GET /api/scan-rules/progress — 返回最近一次（或正在执行的）批次进度，供前端轮询。
func (h *ScanRulesHandler) Progress(c *gin.Context) {
	c.JSON(http.StatusOK, service.GetScanRulesProgress())
}

// PUT /api/scan-rules — 保存扫描规则配置。
func (h *ScanRulesHandler) Update(c *gin.Context) {
	var body config.ScanRulesConfig
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	current := config.GetSiteConfig()
	current.ScanRules = &body
	if err := service.ValidateScanRules(current.ResolvedScanRules()); err != nil && body.Enabled {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := config.SaveSiteConfig(&current); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"rules":   current.ResolvedScanRules(),
	})
}

func (h *ScanRulesHandler) Apply(c *gin.Context)   { h.run(c, false) }
func (h *ScanRulesHandler) Preview(c *gin.Context) { h.run(c, true) }

// Both dry-run routes accept an unsaved form. Real execution always uses the
// saved settings; a supplied form is only an optimistic concurrency check.
func (h *ScanRulesHandler) run(c *gin.Context, preview bool) {
	var body struct {
		ComicIDs    []string                `json:"comicIds"`
		DryRun      bool                    `json:"dryRun"`
		Scope       string                  `json:"scope"`
		ScanBatchID string                  `json:"scanBatchId"`
		Rules       *config.ScanRulesConfig `json:"rules"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "扫描规则请求格式错误"})
		return
	}
	preview = preview || body.DryRun
	cfg := config.GetSiteConfig()
	if preview && body.Rules != nil {
		cfg.ScanRules = body.Rules
	}
	rules := cfg.ResolvedScanRules()
	if preview && body.Rules == nil {
		rules.Enabled = true // legacy clients preview saved actions without sending a form
	}
	if !preview && !rules.Enabled {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请先启用并保存入库后操作"})
		return
	}
	if !preview && body.Rules != nil {
		expected := config.SiteConfig{ScanRules: body.Rules}
		if !reflect.DeepEqual(rules, expected.ResolvedScanRules()) {
			c.JSON(http.StatusConflict, gin.H{"error": "表单与已保存的规则不同，请重新加载或保存后再执行"})
			return
		}
	}
	switch body.Scope {
	case "all", "newOnly":
		rules.ApplyOn = body.Scope
	case "":
		if !preview && body.ComicIDs == nil && rules.ApplyOn == "all" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请明确选择全库执行范围"})
			return
		}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "执行范围无效"})
		return
	}
	if err := service.ValidateScanRules(rules); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	result, err := service.RunScanRules(service.ScanRuleRunOptions{
		ComicIDs: body.ComicIDs, ScanBatchID: body.ScanBatchID,
		DryRun: preview, Manual: true, OverrideRules: rules,
	})
	if err != nil {
		status := http.StatusInternalServerError
		if err == service.ErrScanRulesBusy || err == service.ErrScanBatchStale {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// POST /api/scan-rules/restore-titles — 紧急还原：把 Title 字段重置为基于 Filename 的智能派生。
//
//	Body:
//	{
//	  "comicIds": ["..."],         // 可选；为空则全表扫描
//	  "dryRun": true,               // 试运行，强烈建议先 dryRun 看预览（默认 true）
//	  "onlyDuplicates": true        // 只处理"同一标题被多本共用"的污染数据（默认 true，更安全）
//	}
func (h *ScanRulesHandler) RestoreTitles(c *gin.Context) {
	var body struct {
		ComicIDs        []string `json:"comicIds"`
		DryRun          *bool    `json:"dryRun"`
		OnlyDuplicates  *bool    `json:"onlyDuplicates"`
		MetadataSources []string `json:"metadataSources"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "还原请求格式错误"})
		return
	}

	// 默认值：dryRun=true、onlyDuplicates=true，二者都明确避免一键全库覆盖
	dryRun := true
	if body.DryRun != nil {
		dryRun = *body.DryRun
	}
	onlyDup := true
	if body.OnlyDuplicates != nil {
		onlyDup = *body.OnlyDuplicates
	}

	ids, err := service.ScanRuleRestoreTargets(body.ComicIDs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if len(ids) == 0 {
		c.JSON(http.StatusOK, gin.H{"success": true, "result": service.RestoreTitlesResult{DryRun: dryRun}})
		return
	}
	result, err := service.RestoreTitlesFromFilename(service.RestoreTitlesOptions{
		ComicIDs:        ids,
		DryRun:          dryRun,
		OnlyDuplicates:  onlyDup,
		MetadataSources: body.MetadataSources,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"result":  result,
	})
}

// GET /api/scan-rules/logs — 列出规则操作日志。
//
//	Query: batchId, limit
func (h *ScanRulesHandler) Logs(c *gin.Context) {
	batchID := c.Query("batchId")
	limit := 100
	if v := c.Query("limit"); v != "" {
		// 简单解析；非法值用默认
		var n int
		_, _ = fmtSscan(v, &n)
		if n > 0 {
			limit = n
		}
	}
	logs, err := store.ListScanRuleOpLogs(batchID, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if logs == nil {
		logs = []store.ScanRuleOpLog{}
	}
	total, _ := store.CountScanRuleOpLogs()
	c.JSON(http.StatusOK, gin.H{
		"logs":  logs,
		"total": total,
	})
}

// 局部辅助：避免引入额外 strconv 包，但保留可读性
func fmtSscan(s string, p *int) (int, error) {
	n := 0
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			break
		}
		n = n*10 + int(ch-'0')
	}
	*p = n
	return n, nil
}
