package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

type LLMCallOptions struct {
	Scenario        string
	MaxTokens       int
	Temperature     *float64
	Images          []ImageContent
	JSONMode        bool
	DisableThinking bool
	Context         context.Context
}

type tokenUsage struct {
	PromptTokens    int
	OutputTokens    int
	ReasoningTokens int
	TotalTokens     int
	Protocol        string
}

// CallCloudLLM retains the existing local-first policy for ordinary calls.
// An explicitly selected cloud profile replaces the default, not the local model.
func CallCloudLLM(cfg AIConfig, systemPrompt, userPrompt string, opts *LLMCallOptions) (string, error) {
	if opts == nil {
		opts = &LLMCallOptions{}
	}
	if cfg.EnableLocalAI && LocalAI.IsRunning() {
		// Never forward a cloud model, protocol or credential to llama.cpp.
		local := AIConfig{
			CloudProvider: "local", CloudProtocol: AIProtocolChatCompletions,
			CloudModel: filepath.Base(cfg.LocalModelPath), CloudAPIURL: LocalAI.GetAPIURL(),
			MaxTokens: cfg.MaxTokens, transport: cfg.transport,
		}
		result, err := runAIOnce(local, systemPrompt, userPrompt, opts)
		if err == nil || !cfg.EnableCloudAI {
			return result, err
		}
	}
	cfg, err := cfg.forCall(opts)
	if err != nil {
		return "", err
	}
	if err := validateCloudCall(cfg); err != nil {
		return "", err
	}
	maxRetries := normalizeAIRetryCount(cfg.MaxRetries)
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(aiRetryDelay(err, attempt))
		}
		var result string
		result, err = runAIOnce(cfg, systemPrompt, userPrompt, opts)
		if err == nil || !shouldRetryAIError(err) {
			return result, err
		}
	}
	return "", fmt.Errorf("AI 请求在 %d 次尝试后仍失败: %w", maxRetries+1, err)
}

func validateCloudCall(cfg AIConfig) error {
	if !cfg.EnableCloudAI || strings.TrimSpace(cfg.CloudAPIKey) == "" || strings.Contains(cfg.CloudAPIKey, "****") {
		return invalidAIConfig("请启用云端 AI 并填写当前服务的 API Key")
	}
	if strings.TrimSpace(cfg.CloudModel) == "" {
		return invalidAIConfig("请先选择或填写模型 ID")
	}
	return nil
}

func runAIOnce(cfg AIConfig, system, user string, opts *LLMCallOptions) (string, error) {
	start := time.Now()
	text, usage, err := callCloudLLMOnce(cfg, system, user, opts)
	recordAICall(cfg, opts, start, usage, err)
	return text, err
}

func recordAICall(cfg AIConfig, opts *LLMCallOptions, start time.Time, usage tokenUsage, err error) {
	recordUsage(AIUsageRecord{
		Timestamp: time.Now(), Provider: cfg.CloudProvider, Model: cfg.CloudModel, Protocol: usage.Protocol,
		PromptTokens: usage.PromptTokens, OutputTokens: usage.OutputTokens, ReasoningTokens: usage.ReasoningTokens,
		TotalTokens: usage.TotalTokens, Scenario: opts.Scenario, Success: err == nil,
		DurationMs: time.Since(start).Milliseconds(), ErrorType: aiErrorKind(err),
	})
}

func callOpenAICompatible(cfg AIConfig, apiURL, system, user string, maxTokens int, temperature float64, images []ImageContent) (string, tokenUsage, error) {
	return callOpenAICompatibleWithOptions(cfg, apiURL, system, user, maxTokens, temperature, images, nil)
}

func callOpenAICompatibleWithOptions(cfg AIConfig, apiURL, system, user string, maxTokens int, temperature float64, images []ImageContent, opts *LLMCallOptions) (string, tokenUsage, error) {
	var options LLMCallOptions
	if opts != nil {
		options = *opts
	}
	options.MaxTokens, options.Temperature, options.Images = maxTokens, &temperature, images
	cfg.CloudAPIURL = apiURL
	return callCloudLLMOnce(cfg, system, user, &options)
}

// One builder for generation and streaming. Only the transport's streaming flag
// (or Gemini operation) changes, including for multimodal requests and probes.
func generateAI(cfg AIConfig, system, user string, opts *LLMCallOptions, stream bool) (*http.Response, AIProtocol, error) {
	e, err := ResolveAIEndpoint(cfg, stream)
	if err != nil {
		return nil, "", err
	}
	payload, err := aiPayload(cfg, e, system, user, opts)
	if err != nil {
		return nil, e.Protocol, err
	}
	if stream && e.Protocol != AIProtocolGemini {
		payload["stream"] = true
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, e.Protocol, &AIProviderError{Kind: AIErrorInvalidRequest, Message: "无法构造 AI 请求"}
	}
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := aiRequest(ctx, cfg, e.Protocol, e.URL, bytes.NewReader(body), stream)
	return resp, e.Protocol, err
}

func aiPayload(cfg AIConfig, e ResolvedAIEndpoint, system, user string, opts *LLMCallOptions) (map[string]any, error) {
	limit := cfg.MaxTokens
	if opts.MaxTokens > 0 {
		limit = opts.MaxTokens
	}
	if limit <= 0 {
		limit = defaultAIConfig.MaxTokens
	}
	temp := 0.3
	if opts.Temperature != nil {
		temp = *opts.Temperature
	}
	model := strings.ToLower(strings.TrimPrefix(cfg.CloudModel, "openai/"))
	legacyO1 := strings.HasPrefix(model, "o1-mini") || strings.HasPrefix(model, "o1-preview")
	reasoning := (len(model) > 1 && model[0] == 'o' && model[1] >= '1' && model[1] <= '9' && (len(model) == 2 || model[2] == '-')) || strings.HasPrefix(model, "gpt-5")
	jsonMode := opts.JSONMode && !legacyO1 && (cfg.CloudProvider == "openai" || cfg.CloudProvider == "zhipu" || cfg.CloudProvider == "deepseek")
	body := map[string]any{"model": cfg.CloudModel}
	switch e.Protocol {
	case AIProtocolAnthropic:
		parts, err := aiParts(e.Protocol, user, opts.Images)
		if err != nil {
			return nil, err
		}
		body["system"], body["max_tokens"] = system, limit
		body["messages"] = []any{map[string]any{"role": "user", "content": parts}}
		// Leave sampling to the model; some Messages models reject it outright.
	case AIProtocolGemini:
		parts, err := aiParts(e.Protocol, system+"\n\n"+user, opts.Images)
		if err != nil {
			return nil, err
		}
		generation := map[string]any{"maxOutputTokens": limit}
		if temp >= 0 && !strings.HasPrefix(model, "gemini-3") {
			generation["temperature"] = temp
		}
		return map[string]any{"contents": []any{map[string]any{"parts": parts}}, "generationConfig": generation}, nil
	case AIProtocolResponses, AIProtocolChatCompletions:
		if temp >= 0 && !reasoning && !strings.Contains(model, "deepseek-reasoner") {
			body["temperature"] = temp
		}
		var messages []any
		if e.Protocol == AIProtocolChatCompletions && system != "" {
			if legacyO1 {
				user = system + "\n\n" + user
			} else {
				role := "system"
				if reasoning {
					role = "developer"
				}
				messages = append(messages, map[string]string{"role": role, "content": system})
			}
		}
		var content any = user
		if len(opts.Images) > 0 {
			parts, err := aiParts(e.Protocol, user, opts.Images)
			if err != nil {
				return nil, err
			}
			content = parts
		}
		messages = append(messages, map[string]any{"role": "user", "content": content})
		format := map[string]string{"type": "json_object"}
		if e.Protocol == AIProtocolResponses {
			body["instructions"], body["input"], body["max_output_tokens"] = system, user, limit
			if len(opts.Images) != 0 {
				body["input"] = messages
			}
			if jsonMode {
				body["text"] = map[string]any{"format": format}
			}
			return body, nil
		}
		body["messages"] = messages
		u, _ := url.Parse(e.URL)
		if reasoning || strings.EqualFold(u.Hostname(), "api.openai.com") {
			body["max_completion_tokens"] = limit
		} else {
			body["max_tokens"] = limit
		}
		if jsonMode {
			body["response_format"] = format
		}
		if opts.DisableThinking && cfg.CloudProvider == "zhipu" {
			body["thinking"] = map[string]string{"type": "disabled"}
		}
	}
	return body, nil
}

func aiParts(protocol AIProtocol, user string, images []ImageContent) ([]any, error) {
	text := map[string]string{"text": user}
	switch protocol {
	case AIProtocolResponses:
		text["type"] = "input_text"
	case AIProtocolChatCompletions, AIProtocolAnthropic:
		text["type"] = "text"
	}
	parts := []any{text}
	for _, img := range images {
		mime := firstNonEmptyAI(img.MimeType, "image/jpeg")
		uri := img.URL
		if img.Base64 != "" {
			uri = "data:" + mime + ";base64," + img.Base64
		}
		if uri == "" || (protocol == AIProtocolGemini && img.Base64 == "") {
			return nil, &AIProviderError{Kind: AIErrorInvalidRequest, Message: "请提供有效的内嵌图片"}
		}
		switch protocol {
		case AIProtocolAnthropic:
			source := map[string]string{"type": "url", "url": img.URL}
			if img.Base64 != "" {
				source = map[string]string{"type": "base64", "media_type": mime, "data": img.Base64}
			}
			parts = append(parts, map[string]any{"type": "image", "source": source})
		case AIProtocolGemini:
			parts = append(parts, map[string]any{"inline_data": map[string]string{"mime_type": mime, "data": img.Base64}})
		case AIProtocolResponses:
			parts = append(parts, map[string]string{"type": "input_image", "image_url": uri})
		case AIProtocolChatCompletions:
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": uri}})
		}
	}
	return parts, nil
}

type geminiCandidate struct {
	Content struct {
		Parts []modelTextPart `json:"parts"`
	} `json:"content"`
	FinishReason string `json:"finishReason"`
}

func callCloudLLMOnce(cfg AIConfig, system, user string, opts *LLMCallOptions) (string, tokenUsage, error) {
	resp, protocol, err := generateAI(cfg, system, user, opts, false)
	usage := tokenUsage{Protocol: string(protocol)}
	if err != nil {
		return "", usage, err
	}
	defer resp.Body.Close()
	fail := func(kind, msg string) (string, tokenUsage, error) {
		return "", usage, safeAIError(&AIProviderError{
			Kind: kind, StatusCode: resp.StatusCode, Message: msg,
			RequestID: providerRequestID(resp, providerErrorEnvelope{}),
		}, cfg.CloudAPIKey)
	}
	// Decode only answer content (not thought/reasoning blocks) and usage.
	var data struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		OutputText string `json:"output_text"`
		Output     []struct {
			Type    string          `json:"type"`
			Content []modelTextPart `json:"content"`
		} `json:"output"`
		Status            string `json:"status"`
		IncompleteDetails struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Content    []modelTextPart   `json:"content"`
		StopReason string            `json:"stop_reason"`
		Candidates []geminiCandidate `json:"candidates"`
		Error      json.RawMessage   `json:"error"`
		Usage      struct {
			PromptTokens           int `json:"prompt_tokens"`
			CompletionTokens       int `json:"completion_tokens"`
			InputTokens            int `json:"input_tokens"`
			OutputTokens           int `json:"output_tokens"`
			TotalTokens            int `json:"total_tokens"`
			CompletionTokenDetails struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
			OutputTokenDetails struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
			ThoughtsTokenCount   int `json:"thoughtsTokenCount"`
			TotalTokenCount      int `json:"totalTokenCount"`
		} `json:"usageMetadata"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil || json.Unmarshal(body, &data) != nil {
		return fail(AIErrorInvalidResponse, "无法解析 AI 响应，请检查接口协议与地址")
	}
	if len(data.Error) != 0 && string(data.Error) != "null" {
		return "", usage, safeAIError(parseAIProviderError(resp, body), cfg.CloudAPIKey)
	}
	var text, finish string
	usage.TotalTokens = data.Usage.TotalTokens
	switch protocol {
	case AIProtocolChatCompletions:
		usage.PromptTokens, usage.OutputTokens = data.Usage.PromptTokens, data.Usage.CompletionTokens
		usage.ReasoningTokens = data.Usage.CompletionTokenDetails.ReasoningTokens
		if len(data.Choices) > 0 {
			finish = data.Choices[0].FinishReason
			text = chatMessageText(data.Choices[0].Message.Content)
		}
	case AIProtocolResponses:
		usage.PromptTokens, usage.OutputTokens = data.Usage.InputTokens, data.Usage.OutputTokens
		usage.ReasoningTokens = data.Usage.OutputTokenDetails.ReasoningTokens
		if data.Status == "incomplete" && strings.Contains(data.IncompleteDetails.Reason, "max") {
			finish = "length"
		} else if data.Status != "" && data.Status != "completed" {
			return fail(AIErrorInvalidResponse, "Responses API 未完成请求")
		}
		text = finalModelText(data.OutputText)
		if text == "" {
			for _, output := range data.Output {
				if output.Type == "message" || output.Type == "" {
					text += joinModelText(output.Content)
				}
			}
		}
	case AIProtocolAnthropic:
		usage.PromptTokens, usage.OutputTokens = data.Usage.InputTokens, data.Usage.OutputTokens
		text, finish = joinModelText(data.Content), data.StopReason
	case AIProtocolGemini:
		meta := data.UsageMetadata
		usage.PromptTokens, usage.OutputTokens = meta.PromptTokenCount, meta.CandidatesTokenCount
		usage.TotalTokens, usage.ReasoningTokens = meta.TotalTokenCount, meta.ThoughtsTokenCount
		if len(data.Candidates) > 0 {
			text, finish = joinModelText(data.Candidates[0].Content.Parts), data.Candidates[0].FinishReason
		}
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.PromptTokens + usage.OutputTokens
	}
	if err := aiFinishError(finish); err != nil {
		return fail(err.Kind, err.Message)
	}
	if text == "" {
		return fail(AIErrorInvalidResponse, "AI 未返回有效正文，请检查模型、协议或输出上限")
	}
	return safeAIText(text, cfg.CloudAPIKey), usage, nil
}

func aiFinishError(reason string) *AIProviderError {
	switch strings.ToLower(reason) {
	case "", "stop", "end_turn", "stop_sequence":
		return nil
	case "length", "max_tokens", "max_output_tokens":
		return &AIProviderError{Kind: AIErrorTruncated, Message: "AI 输出达到 token 上限，响应被截断"}
	default:
		return &AIProviderError{Kind: AIErrorInvalidResponse, Message: "AI 未正常完成输出"}
	}
}
