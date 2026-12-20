package service

import (
	"errors"
	"strings"
)

// A profile owns its credential; a route contains only the profile ID. The
// default is mirrored to the old flat fields, not inferred from array order.
type AIProfile struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	CloudProvider string     `json:"cloudProvider"`
	CloudAPIURL   string     `json:"cloudApiUrl"`
	CloudAPIKey   string     `json:"cloudApiKey"`
	CloudProtocol AIProtocol `json:"cloudProtocol,omitempty"`
	CloudModel    string     `json:"cloudModel"`
	IncludeCovers bool       `json:"includeCovers"`
	ClearAPIKey   bool       `json:"clearApiKey,omitempty"`
}

func (cfg AIConfig) profile(id string) (AIProfile, bool) {
	for _, p := range cfg.Profiles {
		if p.ID == id {
			return p, true
		}
	}
	return AIProfile{}, false
}

func (cfg *AIConfig) useProfile(p AIProfile) {
	cfg.CloudProvider, cfg.CloudProtocol = p.CloudProvider, p.CloudProtocol
	cfg.CloudAPIURL, cfg.CloudAPIKey, cfg.CloudModel = p.CloudAPIURL, p.CloudAPIKey, p.CloudModel
}

func (cfg AIConfig) flatProfile() AIProfile {
	return AIProfile{
		ID: cfg.DefaultProfileID, CloudProvider: cfg.CloudProvider, CloudProtocol: cfg.CloudProtocol,
		CloudAPIURL: cfg.CloudAPIURL, CloudAPIKey: cfg.CloudAPIKey, CloudModel: cfg.CloudModel,
	}
}

// The legacy attachment policy is preserved for existing installations only.
// It is a choice to include optional covers, not a vision capability result.
func (cfg AIConfig) legacyCovers() bool {
	if !cfg.EnableCloudAI || cfg.CloudAPIKey == "" {
		return false
	}
	switch cfg.CloudProvider {
	case "openai", "anthropic", "google", "mistral", "zhipu", "qwen", "doubao", "stepfun", "yi", "compatible":
		return true
	}
	return false
}

func (cfg AIConfig) withProfiles() AIConfig {
	if len(cfg.Profiles) == 0 {
		cfg.DefaultProfileID = "default"
		p := cfg.flatProfile()
		p.Name = firstNonEmptyAI(ProviderPresets[p.CloudProvider].Name, p.CloudProvider, "Default")
		p.IncludeCovers = cfg.legacyCovers()
		cfg.Profiles = []AIProfile{p}
	}
	return cfg
}

func (cfg AIConfig) MaskedSettings() AIConfig {
	cfg = cfg.withProfiles()
	cfg.Profiles = append([]AIProfile(nil), cfg.Profiles...)
	for i := range cfg.Profiles {
		p := &cfg.Profiles[i]
		if p.CloudAPIKey != "" {
			p.CloudAPIKey = "****"
		}
		p.CloudAPIURL = publicAIURL(p.CloudAPIURL)
		if p.ID == cfg.DefaultProfileID {
			cfg.useProfile(*p)
		}
	}
	return cfg
}

func (p *AIProfile) resolveKey(saved AIConfig) error {
	p.ID = strings.TrimSpace(p.ID)
	p.Name = strings.TrimSpace(p.Name)
	p.CloudProvider = strings.TrimSpace(p.CloudProvider)
	p.CloudAPIURL = strings.TrimSpace(p.CloudAPIURL)
	p.CloudModel = strings.TrimSpace(p.CloudModel)
	p.CloudAPIKey = strings.TrimSpace(p.CloudAPIKey)
	if p.ClearAPIKey {
		p.CloudAPIKey, p.ClearAPIKey = "", false
		return nil
	}
	if p.CloudAPIKey != "" && !strings.Contains(p.CloudAPIKey, "****") {
		return nil
	}
	old, ok := saved.profile(p.ID)
	if ok && old.CloudProvider == p.CloudProvider && publicAIURL(old.CloudAPIURL) == p.CloudAPIURL {
		p.CloudAPIKey = old.CloudAPIKey
		return nil
	}
	if p.CloudAPIKey != "" || old.CloudAPIKey != "" {
		return errors.New("服务或地址已更改，请重新填写该服务的 API Key")
	}
	return nil
}

// CloudDraft is used only by explicit admin tests/discovery. Never inherit
// local execution, routes, other submitted profiles or automatic retries.
func (saved AIConfig) CloudDraft(p AIProfile) (AIConfig, error) {
	saved = saved.withProfiles()
	if p.ID == "" {
		if len(saved.Profiles) > 1 && (strings.TrimSpace(p.CloudAPIKey) == "" || strings.Contains(p.CloudAPIKey, "****")) {
			return AIConfig{}, errors.New("请选择要使用已保存密钥的 AI 服务")
		}
		p.ID = saved.DefaultProfileID // legacy single-service clients
	}
	if err := p.resolveKey(saved); err != nil {
		return AIConfig{}, err
	}
	cfg := AIConfig{EnableCloudAI: true, MaxTokens: saved.MaxTokens, transport: saved.transport}
	cfg.useProfile(p)
	return cfg, nil
}

// MergeAISettings accepts either the profile editor or an old flat PUT. The
// handler overlays scalar fields on the saved config but decodes collections
// into fresh slices/maps so JSON cannot inherit secrets by position.
func MergeAISettings(saved, next AIConfig) (AIConfig, error) {
	saved = saved.withProfiles()
	if next.FeatureProfiles == nil {
		next.FeatureProfiles = saved.FeatureProfiles
	}
	if next.Profiles == nil {
		next.Profiles = append([]AIProfile(nil), saved.Profiles...)
		for i, old := range saved.Profiles {
			if old.ID == saved.DefaultProfileID {
				p := next.flatProfile()
				p.ID, p.Name, p.IncludeCovers = old.ID, old.Name, old.IncludeCovers
				next.Profiles[i] = p
			}
		}
	}
	if next.DefaultProfileID == "" {
		next.DefaultProfileID = saved.DefaultProfileID
	}
	seen := make(map[string]bool)
	for i := range next.Profiles {
		p := &next.Profiles[i]
		if err := p.resolveKey(saved); err != nil {
			return AIConfig{}, err
		}
		if p.ID == "" || seen[p.ID] || p.Name == "" || p.CloudProvider == "" {
			return AIConfig{}, errors.New("请填写服务名称和服务商，服务 ID 不可为空或重复")
		}
		seen[p.ID] = true
		if p.CloudAPIURL != publicAIURL(p.CloudAPIURL) {
			return AIConfig{}, errors.New("请将密钥单独填入 API Key，不要写入地址")
		}
		if p.CloudAPIURL != "" || p.CloudAPIKey != "" {
			check := AIConfig{}
			check.useProfile(*p)
			if _, err := ResolveAIEndpoint(check, false); err != nil {
				return AIConfig{}, err
			}
		}
	}
	if !seen[next.DefaultProfileID] {
		return AIConfig{}, errors.New("请选择默认 AI 服务")
	}
	selected := []string{next.DefaultProfileID}
	for _, id := range next.FeatureProfiles {
		if id != "" {
			selected = append(selected, id)
		}
	}
	for _, id := range selected {
		p, ok := next.profile(id)
		if !ok {
			return AIConfig{}, errors.New("功能引用的服务不存在，请重新选择或继承默认服务")
		}
		if next.EnableCloudAI && (p.CloudModel == "" || p.CloudAPIKey == "") {
			return AIConfig{}, errors.New("请为默认及所选功能的服务填写模型和 API Key")
		}
	}
	err := next.normalize()
	return next, err
}

func aiFeature(opts *LLMCallOptions) string {
	if len(opts.Images) != 0 {
		return "image"
	}
	switch opts.Scenario {
	case "recognize_content", "cover_analysis", "page_translate":
		return "image"
	case "translate":
		return "translation"
	case "recommend_reason", "ai_recommend_goal":
		return "recommendation"
	case "chat", "scraper_chat":
		return "chat"
	case "summary", "chapter_summary", "chapter_recap", "reading_insight":
		return "summary"
	case "semantic_search":
		return "search"
	case "audiobook":
		return "audiobook"
	default:
		return "text"
	}
}

func (cfg AIConfig) forCall(opts *LLMCallOptions) (AIConfig, error) {
	id := cfg.FeatureProfiles[aiFeature(opts)]
	if id == "" {
		id = cfg.DefaultProfileID
	}
	if id != "" {
		p, ok := cfg.profile(id)
		if !ok {
			return AIConfig{}, &AIProviderError{Kind: AIErrorInvalidConfig, Message: "所选功能的 AI 服务不存在"}
		}
		cfg.useProfile(p)
	}
	return cfg, nil
}

func (cfg AIConfig) includeOptionalCovers() bool {
	if len(cfg.Profiles) == 0 {
		return cfg.legacyCovers()
	}
	p, ok := cfg.profile(firstNonEmptyAI(cfg.FeatureProfiles["image"], cfg.DefaultProfileID))
	return ok && p.IncludeCovers
}
