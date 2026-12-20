package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/config"
)

type CloudProvider = string

type ProviderPreset struct {
	Name         string   `json:"name"`
	APIURL       string   `json:"apiUrl"`
	DefaultModel string   `json:"defaultModel"`
	Models       []string `json:"models"`
	Region       string   `json:"region"`
	// Legacy cover handler checks whether the adapter can submit an image.
	// This is NOT evidence about a model and must not be advertised as such.
	SupportsVision bool `json:"-"`
}

func aiPreset(region, name, base, model string, models ...string) ProviderPreset {
	return ProviderPreset{Name: name, APIURL: base, DefaultModel: model, Models: models, Region: region, SupportsVision: true}
}

// Presets are suggestions only. Keep the web form and server on the same list.
var ProviderPresets = map[string]ProviderPreset{
	"openai":     aiPreset("international", "OpenAI", "https://api.openai.com/v1", "gpt-4o-mini", "gpt-4o", "gpt-4o-mini", "gpt-4.5-preview", "o1", "o1-mini", "o3-mini"),
	"anthropic":  aiPreset("international", "Anthropic (Claude)", "https://api.anthropic.com", "claude-sonnet-4-20250514", "claude-sonnet-4-20250514", "claude-3-5-haiku-20241022", "claude-3-5-sonnet-20241022"),
	"google":     aiPreset("international", "Google Gemini", "https://generativelanguage.googleapis.com/v1beta", "gemini-2.0-flash", "gemini-2.0-flash", "gemini-2.0-flash-lite", "gemini-1.5-pro", "gemini-1.5-flash"),
	"groq":       aiPreset("international", "Groq", "https://api.groq.com/openai/v1", "llama-3.3-70b-versatile", "llama-3.3-70b-versatile", "llama-3.1-8b-instant", "mixtral-8x7b-32768", "gemma2-9b-it"),
	"mistral":    aiPreset("international", "Mistral AI", "https://api.mistral.ai/v1", "mistral-small-latest", "mistral-large-latest", "mistral-small-latest", "pixtral-large-latest", "codestral-latest"),
	"cohere":     aiPreset("international", "Cohere", "https://api.cohere.ai/compatibility/v1", "command-r-plus", "command-r-plus", "command-r", "command-light"),
	"deepseek":   aiPreset("china", "DeepSeek (深度求索)", "https://api.deepseek.com", "deepseek-chat", "deepseek-chat", "deepseek-reasoner"),
	"zhipu":      aiPreset("china", "Zhipu AI (智谱清言)", "https://open.bigmodel.cn/api/paas/v4", "glm-4v-flash", "glm-4v-flash", "glm-4-flash", "glm-4-plus", "glm-4-long", "glm-4v-plus"),
	"qwen":       aiPreset("china", "Alibaba Qwen (通义千问)", "https://dashscope.aliyuncs.com/compatible-mode/v1", "qwen-vl-plus", "qwen-turbo", "qwen-plus", "qwen-max", "qwen-vl-plus", "qwen-vl-max"),
	"doubao":     aiPreset("china", "Doubao (豆包/字节跳动)", "https://ark.cn-beijing.volces.com/api/v3", "doubao-1.5-pro-32k", "doubao-1.5-pro-32k", "doubao-1.5-lite-32k", "doubao-1.5-vision-pro-32k"),
	"moonshot":   aiPreset("china", "Moonshot AI (月之暗面)", "https://api.moonshot.cn/v1", "moonshot-v1-8k", "moonshot-v1-8k", "moonshot-v1-32k", "moonshot-v1-128k"),
	"baichuan":   aiPreset("china", "Baichuan (百川智能)", "https://api.baichuan-ai.com/v1", "Baichuan4", "Baichuan4", "Baichuan3-Turbo", "Baichuan3-Turbo-128k"),
	"minimax":    aiPreset("china", "MiniMax", "https://api.minimax.chat/v1", "MiniMax-Text-01", "MiniMax-Text-01", "abab6.5s-chat"),
	"stepfun":    aiPreset("china", "StepFun (阶跃星辰)", "https://api.stepfun.com/v1", "step-1v-8k", "step-2-16k", "step-1-8k", "step-1v-8k", "step-1v-32k"),
	"yi":         aiPreset("china", "Yi (零一万物)", "https://api.lingyiwanwu.com/v1", "yi-vision", "yi-large", "yi-medium", "yi-vision", "yi-large-turbo"),
	"compatible": aiPreset("international", "Custom", "", ""),
}

type AIConfig struct {
	EnableCloudAI bool       `json:"enableCloudAI"`
	CloudProvider string     `json:"cloudProvider"`
	CloudAPIKey   string     `json:"cloudApiKey"`
	CloudAPIURL   string     `json:"cloudApiUrl"`
	CloudModel    string     `json:"cloudModel"`
	CloudProtocol AIProtocol `json:"cloudProtocol,omitempty"`
	MaxTokens     int        `json:"maxTokens"`
	MaxRetries    int        `json:"maxRetries"`

	Profiles         []AIProfile       `json:"profiles,omitempty"`
	DefaultProfileID string            `json:"defaultProfileId,omitempty"`
	FeatureProfiles  map[string]string `json:"featureProfiles,omitempty"`

	EnableLocalAI   bool   `json:"enableLocalAI"`
	LocalEngine     string `json:"localEngine"`
	LocalBinaryPath string `json:"localBinaryPath"`
	LocalModelPath  string `json:"localModelPath"`
	LocalHost       string `json:"localHost"`
	LocalPort       int    `json:"localPort"`
	ContextSize     int    `json:"contextSize"`
	Threads         int    `json:"threads"`
	GPULayers       string `json:"gpuLayers"`

	transport http.RoundTripper // per-call test seam; never loaded from settings
}

var defaultAIConfig = AIConfig{
	CloudProvider: "openai",
	CloudAPIURL:   "https://api.openai.com/v1",
	CloudModel:    "gpt-4o-mini",
	MaxTokens:     2000,
	MaxRetries:    2,
	LocalEngine:   "llama.cpp",
	LocalHost:     "127.0.0.1",
	LocalPort:     11435,
	ContextSize:   8192,
	GPULayers:     "auto",
}

func aiConfigPath() string {
	return filepath.Join(config.DataDir(), "ai-config.json")
}

func LoadAIConfig() AIConfig {
	cfg, err := ReadAIConfig()
	if err != nil {
		return defaultAIConfig
	}
	return cfg
}

// ReadAIConfig lets the editor distinguish a new installation from an unreadable
// file. Opening settings never writes, migrates, tests or refreshes a model.
func ReadAIConfig() (AIConfig, error) {
	cfg := defaultAIConfig
	data, err := os.ReadFile(aiConfigPath())
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return AIConfig{}, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return AIConfig{}, err
	}
	if err := cfg.normalize(); err != nil {
		return AIConfig{}, err
	}
	return cfg, nil
}

func (cfg *AIConfig) normalize() error {
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = defaultAIConfig.MaxTokens
	}
	cfg.MaxRetries = normalizeAIRetryCount(cfg.MaxRetries)
	cfg.CloudProvider = strings.TrimSpace(cfg.CloudProvider)
	cfg.CloudAPIURL = strings.TrimSpace(cfg.CloudAPIURL)
	cfg.CloudModel = strings.TrimSpace(cfg.CloudModel)
	cfg.CloudAPIKey = strings.TrimSpace(cfg.CloudAPIKey)
	if len(cfg.Profiles) != 0 {
		p, ok := cfg.profile(cfg.DefaultProfileID)
		if !ok {
			return errors.New("找不到默认 AI 服务")
		}
		// Keep the flat contract used by existing feature guards and clients.
		cfg.useProfile(p)
	}
	return nil
}

func SaveAIConfig(cfg AIConfig) error {
	if err := cfg.normalize(); err != nil {
		return err
	}
	path := aiConfigPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	// A short write or full disk must not destroy the last working credentials.
	f, err := os.CreateTemp(dir, ".ai-config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
