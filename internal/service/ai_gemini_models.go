package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// ListGeminiModels retains the native-only fallback contract for legacy callers.
// The profile editor uses ListAIModels and shows errors instead of treating a
// fallback list as a successful refresh.
func ListGeminiModels(ctx context.Context, cfg AIConfig) ([]AIModelInfo, string) {
	return listGeminiModels(ctx, cfg, http.DefaultTransport)
}

func listGeminiModels(ctx context.Context, cfg AIConfig, transport http.RoundTripper) ([]AIModelInfo, string) {
	preset := ProviderPresets["google"]
	cfg.transport = transport
	if cfg.CloudProvider == "google" && geminiListEndpoint(firstNonEmptyAI(cfg.CloudAPIURL, preset.APIURL)) != "" {
		if models, err := ListAIModels(ctx, cfg); err == nil && len(models) != 0 {
			return models, "provider"
		}
	}
	models := make([]AIModelInfo, 0, len(preset.Models))
	for _, id := range preset.Models {
		models = append(models, AIModelInfo{ID: id, Name: id})
	}
	return models, "preset"
}

func geminiListEndpoint(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || !strings.EqualFold(u.Host, "generativelanguage.googleapis.com") {
		return ""
	}
	base, _, _ := strings.Cut(strings.TrimRight(u.Path, "/"), "/models/")
	base = strings.TrimSuffix(base, "/models")
	if base != "/v1beta" && base != "/v1" {
		return ""
	}
	return "https://" + u.Host + base + "/models"
}

type geminiListedModel struct {
	Name                       string   `json:"name"`
	DisplayName                string   `json:"displayName"`
	SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
	OutputModalities           []string `json:"outputModalities"`
	SupportedOutputModalities  []string `json:"supportedOutputModalities"`
}

func (m geminiListedModel) textModelID() string {
	id := strings.TrimPrefix(m.Name, "models/")
	if id == "" || strings.ContainsAny(id, "/\\?#:") || !slices.Contains(m.SupportedGenerationMethods, "generateContent") {
		return ""
	}
	for _, modes := range [][]string{m.OutputModalities, m.SupportedOutputModalities} {
		if len(modes) != 0 && !slices.Contains(modes, "TEXT") {
			return ""
		}
	}
	for _, marker := range []string{"image", "tts", "audio", "live", "embedding", "video", "music"} {
		if strings.Contains(strings.ToLower(id), marker) {
			return ""
		}
	}
	return id
}

func ListOpenAICompatibleModels(cfg AIConfig) ([]AIModelInfo, error) {
	return ListAIModels(context.Background(), cfg)
}

func ListAIModels(ctx context.Context, cfg AIConfig) ([]AIModelInfo, error) {
	if strings.TrimSpace(cfg.CloudAPIKey) == "" || strings.Contains(cfg.CloudAPIKey, "****") {
		return nil, invalidAIConfig("请填写当前服务的 API Key")
	}
	// A stale or unfinished model ID should not block discovery.
	cfg.CloudModel = ""
	e, err := ResolveAIEndpoint(cfg, false)
	if err != nil {
		return nil, err
	}
	u, _ := url.Parse(e.ModelsURL)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	seenTokens, seenIDs := map[string]bool{}, map[string]bool{}
	models := make([]AIModelInfo, 0)
	params := u.Query()
	if e.Protocol == AIProtocolGemini {
		params.Set("pageSize", "100")
		params.Del("pageToken")
	}
	for page := 0; page < 20; page++ {
		u.RawQuery = params.Encode()
		resp, err := aiRequest(ctx, cfg, e.Protocol, u.String(), nil, false)
		if err != nil {
			return nil, err
		}
		const maxPageBytes = 2 << 20
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
		resp.Body.Close()
		var payload struct {
			Data          []json.RawMessage `json:"data"`
			Models        []json.RawMessage `json:"models"`
			NextPageToken string            `json:"nextPageToken"`
			HasMore       bool              `json:"has_more"`
			LastID        string            `json:"last_id"`
		}
		if err != nil || len(body) > maxPageBytes || json.Unmarshal(body, &payload) != nil || (payload.Models == nil && payload.Data == nil) {
			return nil, &AIProviderError{Kind: AIErrorInvalidResponse, Message: "无法读取模型列表，请检查协议或手动填写模型 ID"}
		}
		entries := payload.Data
		if len(entries) == 0 {
			entries = payload.Models
		}
		for _, raw := range entries {
			model := listedAIModel(raw, e.Protocol)
			if model.ID == "" || seenIDs[model.ID] {
				continue
			}
			seenIDs[model.ID] = true
			model.ID = safeAIText(model.ID, cfg.CloudAPIKey)
			model.Name = safeAIText(model.Name, cfg.CloudAPIKey)
			model.Status = safeAIText(model.Status, cfg.CloudAPIKey)
			models = append(models, model)
		}
		var token string
		switch {
		case e.Protocol == AIProtocolGemini && payload.NextPageToken != "":
			token = payload.NextPageToken
			params.Set("pageToken", token)
		case e.Protocol == AIProtocolAnthropic && payload.HasMore:
			token = payload.LastID
			params.Set("after_id", token)
		default:
			return models, nil
		}
		if token == "" || seenTokens[token] || strings.Contains(token, cfg.CloudAPIKey) {
			break
		}
		seenTokens[token] = true
	}
	return nil, &AIProviderError{Kind: AIErrorInvalidResponse, Message: "模型列表分页不完整，请手动填写模型 ID"}
}

func listedAIModel(raw json.RawMessage, protocol AIProtocol) AIModelInfo {
	if protocol == AIProtocolGemini {
		var m geminiListedModel
		if json.Unmarshal(raw, &m) == nil {
			id := m.textModelID()
			return AIModelInfo{ID: id, Name: firstNonEmptyAI(m.DisplayName, id)}
		}
		return AIModelInfo{}
	}
	var m struct {
		AIModelInfo
		DisplayName string `json:"display_name"`
	}
	if json.Unmarshal(raw, &m) != nil {
		var id string
		_ = json.Unmarshal(raw, &id)
		m.ID = id
	}
	return AIModelInfo{ID: strings.TrimSpace(m.ID), Name: firstNonEmptyAI(m.Name, m.DisplayName), Status: strings.TrimSpace(m.Status)}
}
