package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
)

type AIHandler struct{}

func NewAIHandler() *AIHandler { return &AIHandler{} }

func (h *AIHandler) Status(c *gin.Context) {
	c.JSON(http.StatusOK, service.GetAIStatus())
}

func readAISettings(c *gin.Context) (service.AIConfig, bool) {
	c.Header("Cache-Control", "no-store")
	cfg, err := service.ReadAIConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法读取 AI 设置，请检查配置文件；原设置未更改"})
		return service.AIConfig{}, false
	}
	return cfg, true
}

// GET /api/ai/settings
func (h *AIHandler) GetSettings(c *gin.Context) {
	cfg, ok := readAISettings(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, struct {
		service.AIConfig
		ProviderPresets map[string]service.ProviderPreset `json:"providerPresets"`
		LocalRunning    bool                              `json:"localRunning"`
	}{cfg.MaskedSettings(), service.ProviderPresets, service.LocalAI.IsRunning()})
}

// PUT /api/ai/settings
func (h *AIHandler) UpdateSettings(c *gin.Context) {
	saved, ok := readAISettings(c)
	if !ok {
		return
	}
	// Preserve omitted local and advanced fields. Never decode an untrusted
	// partial body over a stored credential, slice backing array or route map.
	next := saved
	next.CloudAPIKey, next.Profiles, next.FeatureProfiles = "", nil, nil
	if err := c.ShouldBindJSON(&next); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "AI 配置格式无效"})
		return
	}
	cfg, err := service.MergeAISettings(saved, next)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := service.SaveAIConfig(cfg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法保存 AI 设置，请检查数据目录及剩余空间"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": cfg.MaskedSettings()})
}

// These operations accept exactly one profile, not the editor's other keys,
// feature bindings, prompts or local options. GET never accepts a URL key.
func aiDraftFromRequest(c *gin.Context) (service.AIConfig, string, bool) {
	saved, ok := readAISettings(c)
	if !ok {
		return service.AIConfig{}, "", false
	}
	var body struct {
		service.AIProfile
		ProfileID  string `json:"profileId"`
		Capability string `json:"capability"`
	}
	if c.Request.Method == http.MethodGet || c.Request.Body == nil || c.Request.ContentLength == 0 {
		view := saved.MaskedSettings()
		id := c.DefaultQuery("profileId", view.DefaultProfileID)
		for _, p := range view.Profiles {
			if p.ID == id {
				body.AIProfile = p
				break
			}
		}
		if body.ID == "" || c.Query("apiKey") != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请选择已保存的服务，密钥请通过 POST 提交"})
			return service.AIConfig{}, "", false
		}
		if provider := c.Query("provider"); provider != "" && provider != body.CloudProvider {
			body.AIProfile = service.AIProfile{ID: id, CloudProvider: provider}
		}
		body.CloudAPIURL = c.DefaultQuery("apiUrl", body.CloudAPIURL)
		body.CloudProtocol = service.AIProtocol(c.DefaultQuery("protocol", string(body.CloudProtocol)))
	} else if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "AI 配置格式无效"})
		return service.AIConfig{}, "", false
	}
	if body.ProfileID != "" {
		if body.ID != "" && body.ID != body.ProfileID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "AI 服务 ID 不匹配"})
			return service.AIConfig{}, "", false
		}
		body.ID = body.ProfileID
	}
	cfg, err := saved.CloudDraft(body.AIProfile)
	if err != nil {
		writeAIError(c, &service.AIProviderError{Kind: service.AIErrorInvalidConfig, Message: err.Error()})
		return service.AIConfig{}, "", false
	}
	return cfg, body.Capability, true
}

// GET/POST /api/ai/models
func (h *AIHandler) Models(c *gin.Context) {
	cfg, _, ok := aiDraftFromRequest(c)
	if !ok {
		return
	}
	if cfg.CloudAPIKey == "" {
		models := make([]service.AIModelInfo, 0)
		for _, id := range service.ProviderPresets[cfg.CloudProvider].Models {
			models = append(models, service.AIModelInfo{ID: id, Name: id})
		}
		c.JSON(http.StatusOK, gin.H{"models": models, "provider": cfg.CloudProvider, "source": "preset"})
		return
	}
	models, err := service.ListAIModels(c.Request.Context(), cfg)
	if err != nil {
		writeAIError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"models": models, "provider": cfg.CloudProvider, "source": "provider"})
}

func (h *AIHandler) GetUsageStats(c *gin.Context) {
	c.JSON(http.StatusOK, service.GetAIUsageStats())
}

func (h *AIHandler) ResetUsageStats(c *gin.Context) {
	service.ResetAIUsageStats()
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// POST /api/ai/test
func (h *AIHandler) TestConnection(c *gin.Context) {
	cfg, capability, ok := aiDraftFromRequest(c)
	if !ok {
		return
	}
	result, err := service.CheckCloudCapability(c.Request.Context(), cfg, strings.TrimSpace(capability))
	if err != nil {
		writeAIError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func writeAIError(c *gin.Context, err error) {
	status := http.StatusBadGateway
	body := gin.H{"success": false, "error": "AI 服务请求失败"}
	var providerErr *service.AIProviderError
	if errors.As(err, &providerErr) {
		body["error"] = providerErr.Message
		body["errorType"] = providerErr.Kind
		if providerErr.StatusCode >= 300 {
			body["statusCode"] = providerErr.StatusCode
		}
		if providerErr.RequestID != "" {
			body["requestId"] = providerErr.RequestID
		}
		switch providerErr.Kind {
		case service.AIErrorInvalidConfig, service.AIErrorInvalidRequest, service.AIErrorModelUnavailable:
			status = http.StatusBadRequest
		case service.AIErrorAuthentication:
			status = http.StatusUnauthorized
		case service.AIErrorRateLimited:
			status = http.StatusTooManyRequests
		case service.AIErrorTimeout:
			status = http.StatusGatewayTimeout
		default:
			if providerErr.StatusCode >= 500 && providerErr.StatusCode <= 599 {
				status = providerErr.StatusCode
			}
		}
	}
	c.JSON(status, body)
}
