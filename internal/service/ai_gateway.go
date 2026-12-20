package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type AIProtocol string

const (
	AIProtocolAuto            AIProtocol = "auto"
	AIProtocolChatCompletions AIProtocol = "chat_completions"
	AIProtocolResponses       AIProtocol = "responses"
	AIProtocolAnthropic       AIProtocol = "anthropic"
	AIProtocolGemini          AIProtocol = "gemini"
)

const (
	AIErrorInvalidConfig     = "invalid_config"
	AIErrorInvalidRequest    = "invalid_request"
	AIErrorAuthentication    = "authentication"
	AIErrorEndpointNotFound  = "endpoint_not_found"
	AIErrorModelUnavailable  = "model_unavailable"
	AIErrorRateLimited       = "rate_limited"
	AIErrorTimeout           = "timeout"
	AIErrorProvider          = "provider_error"
	AIErrorInvalidResponse   = "invalid_response"
	AIErrorTruncated         = "truncated"
	AIErrorUnsupportedStream = "unsupported_stream_protocol"
)

type ResolvedAIEndpoint struct {
	URL       string
	ModelsURL string
	Protocol  AIProtocol
}

type AIModelInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status,omitempty"`
}

type AIProviderError struct {
	Kind       string
	StatusCode int
	Message    string
	RequestID  string
	Retryable  bool
	RetryAfter time.Duration
}

func (e *AIProviderError) Error() string {
	if e == nil {
		return ""
	}
	message := firstNonEmptyAI(e.Message, "AI provider request failed")
	if e.StatusCode > 0 {
		message = fmt.Sprintf("%s (HTTP %d)", message, e.StatusCode)
	}
	if e.RequestID != "" {
		message = fmt.Sprintf("%s [request_id: %s]", message, e.RequestID)
	}
	return message
}

func invalidAIConfig(message string) error {
	return &AIProviderError{Kind: AIErrorInvalidConfig, Message: message}
}

// Credentials belong in headers, never a returned address or a request URL.
func publicAIURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User, u.Fragment = nil, ""
	query := u.Query()
	for k := range query {
		switch strings.ToLower(k) {
		case "key", "api_key", "api-key", "apikey", "x-goog-api-key", "access_token", "token", "authorization":
			query.Del(k)
			u.RawQuery = query.Encode()
		}
	}
	return u.String()
}

// ResolveAIEndpoint derives both URLs from the same versioned base. An explicit
// protocol overrides a pasted endpoint suffix; auto prefers suffix over vendor.
func ResolveAIEndpoint(cfg AIConfig, stream bool) (ResolvedAIEndpoint, error) {
	raw := firstNonEmptyAI(cfg.CloudAPIURL, ProviderPresets[cfg.CloudProvider].APIURL)
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ResolvedAIEndpoint{}, invalidAIConfig("请填写完整的 http:// 或 https:// 服务地址，密钥请单独填写")
	}
	u, _ = url.Parse(publicAIURL(raw))
	path := strings.TrimRight(u.Path, "/")
	lower := strings.ToLower(path)
	var detected AIProtocol
	auto := cfg.CloudProtocol == "" || cfg.CloudProtocol == AIProtocolAuto
	geminiPath := strings.HasSuffix(lower, ":generatecontent") || strings.HasSuffix(lower, ":streamgeneratecontent") ||
		cfg.CloudProtocol == AIProtocolGemini || (auto && cfg.CloudProvider == "google")
	switch {
	case strings.HasSuffix(lower, "/chat/completions"):
		path, detected = path[:len(path)-len("/chat/completions")], AIProtocolChatCompletions
	case strings.HasSuffix(lower, "/responses"):
		path, detected = path[:len(path)-len("/responses")], AIProtocolResponses
	case strings.HasSuffix(lower, "/messages"):
		path, detected = path[:len(path)-len("/messages")], AIProtocolAnthropic
	case geminiPath && strings.Contains(path, "/models/"):
		path, detected = path[:strings.LastIndex(path, "/models/")], AIProtocolGemini
	case strings.HasSuffix(lower, "/models"):
		path = path[:len(path)-len("/models")]
	}
	protocol := cfg.CloudProtocol
	if auto {
		switch {
		case detected != "":
			protocol = detected
		case cfg.CloudProvider == "anthropic" || strings.EqualFold(u.Hostname(), "api.anthropic.com"):
			protocol = AIProtocolAnthropic
		case cfg.CloudProvider == "google" || strings.EqualFold(u.Hostname(), "generativelanguage.googleapis.com"):
			protocol = AIProtocolGemini
		default:
			protocol = AIProtocolChatCompletions
		}
	}
	var suffix string
	switch protocol {
	case AIProtocolChatCompletions, AIProtocolResponses:
		if path == "" && strings.EqualFold(u.Hostname(), "api.openai.com") {
			path = "/v1"
		}
		suffix = "/chat/completions"
		if protocol == AIProtocolResponses {
			suffix = "/responses"
		}
	case AIProtocolAnthropic:
		if !strings.HasSuffix(path, "/v1") && detected != AIProtocolAnthropic && !strings.HasSuffix(lower, "/models") {
			path += "/v1"
		}
		suffix = "/messages"
	case AIProtocolGemini:
		if path == "" && detected != AIProtocolGemini && !strings.HasSuffix(lower, "/models") {
			path = "/v1beta"
		}
		model := strings.TrimPrefix(strings.TrimSpace(cfg.CloudModel), "models/")
		if strings.ContainsAny(model, "/\\?#:") || model == ".." || model == "." {
			return ResolvedAIEndpoint{}, invalidAIConfig("Gemini 模型请填写模型 ID，而非完整地址")
		}
		suffix = "/models/" + model + ":generateContent"
		q := u.Query()
		q.Del("alt")
		u.RawQuery = q.Encode()
		if stream {
			suffix = "/models/" + model + ":streamGenerateContent"
		}
	default:
		return ResolvedAIEndpoint{}, invalidAIConfig("未知 AI 接口协议")
	}
	u.Path, u.RawPath = path+"/models", ""
	modelsURL := u.String()
	u.Path = path + suffix
	if protocol == AIProtocolGemini && stream {
		q := u.Query()
		q.Set("alt", "sse")
		u.RawQuery = q.Encode()
	}
	return ResolvedAIEndpoint{URL: u.String(), ModelsURL: modelsURL, Protocol: protocol}, nil
}

func resolveOpenAIEndpoint(raw string) (ResolvedAIEndpoint, error) {
	return ResolveAIEndpoint(AIConfig{CloudAPIURL: raw}, false)
}

func ResolveAIProtocol(raw string) (AIProtocol, error) {
	e, err := resolveOpenAIEndpoint(raw)
	return e.Protocol, err
}

func resolveOpenAIModelsEndpoint(raw string) (string, error) {
	e, err := resolveOpenAIEndpoint(raw)
	return e.ModelsURL, err
}

func anthropicMessagesURL(raw string) string {
	e, _ := ResolveAIEndpoint(AIConfig{CloudProvider: "anthropic", CloudAPIURL: raw}, false)
	return e.URL
}

func geminiModelURL(raw, model, method string) string {
	e, _ := ResolveAIEndpoint(AIConfig{CloudProvider: "google", CloudAPIURL: raw, CloudModel: model}, method == "streamGenerateContent")
	return strings.Split(e.URL, "?")[0]
}

func aiClient(cfg AIConfig, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		Transport:     cfg.transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func aiRequest(ctx context.Context, cfg AIConfig, protocol AIProtocol, endpoint string, body io.Reader, stream bool) (*http.Response, error) {
	method, timeout := http.MethodGet, 30*time.Second
	if body != nil {
		method, timeout = http.MethodPost, 120*time.Second
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, invalidAIConfig("无法构造 AI 请求，请检查服务地址")
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if stream {
		timeout = 300 * time.Second
		req.Header.Set("Accept", "text/event-stream")
	}
	switch protocol {
	case AIProtocolGemini:
		req.Header.Set("x-goog-api-key", cfg.CloudAPIKey)
	case AIProtocolAnthropic:
		req.Header.Set("x-api-key", cfg.CloudAPIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	default:
		if cfg.CloudAPIKey != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.CloudAPIKey)
		}
	}
	resp, err := aiClient(cfg, timeout).Do(req)
	if err != nil {
		message := "无法连接 AI 服务，请检查地址、网络和证书"
		if aiErrorKind(err) == AIErrorTimeout {
			message = "AI 服务请求超时"
		}
		return nil, &AIProviderError{Kind: aiErrorKind(err), Message: message, Retryable: shouldRetryAIError(err)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, safeAIError(parseAIProviderError(resp, data), cfg.CloudAPIKey)
	}
	return resp, nil
}

func safeAIText(text, key string) string {
	if key != "" {
		text = strings.ReplaceAll(text, key, "****")
	}
	return text
}

func safeAIError(e *AIProviderError, key string) *AIProviderError {
	e.Message = safeAIText(e.Message, key)
	e.RequestID = safeAIText(e.RequestID, key)
	if len(e.Message) > 1024 {
		e.Message = e.Message[:1024]
	}
	return e
}

type providerErrorEnvelope struct {
	Error struct {
		Type      string `json:"type"`
		Code      string `json:"code"`
		Message   string `json:"message"`
		MessageZH string `json:"message_zh"`
		RequestID string `json:"request_id"`
	} `json:"error"`
	Message   string `json:"message"`
	MessageZH string `json:"message_zh"`
	RequestID string `json:"request_id"`
}

func parseAIProviderError(resp *http.Response, body []byte) *AIProviderError {
	statusCode := 0
	if resp != nil {
		statusCode = resp.StatusCode
	}
	var envelope providerErrorEnvelope
	_ = json.Unmarshal(body, &envelope)
	message := firstNonEmptyAI(envelope.Error.MessageZH, envelope.MessageZH, envelope.Error.Message,
		envelope.Message, strings.TrimSpace(string(body)), http.StatusText(statusCode))
	requestID := providerRequestID(resp, envelope)
	kind := AIErrorProvider
	retryable := false
	switch statusCode {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		kind = AIErrorInvalidRequest
	case http.StatusUnauthorized, http.StatusForbidden:
		kind = AIErrorAuthentication
	case http.StatusNotFound:
		kind = AIErrorEndpointNotFound
	case http.StatusRequestTimeout, http.StatusConflict, http.StatusTooEarly:
		retryable = true
	case http.StatusTooManyRequests:
		kind = AIErrorRateLimited
		retryable = true
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		retryable = true
	}
	if looksLikeModelUnavailable(message, envelope.Error.Code) {
		kind = AIErrorModelUnavailable
		retryable = false
	}
	return &AIProviderError{
		Kind: kind, StatusCode: statusCode, Message: message, RequestID: requestID,
		Retryable: retryable, RetryAfter: parseRetryAfter(resp),
	}
}

func providerRequestID(resp *http.Response, envelope providerErrorEnvelope) string {
	if resp != nil {
		for _, header := range []string{"X-Request-ID", "Request-ID", "X-Request-Id", "X-Amzn-RequestId"} {
			if value := strings.TrimSpace(resp.Header.Get(header)); value != "" {
				return value
			}
		}
	}
	return firstNonEmptyAI(envelope.Error.RequestID, envelope.RequestID)
}

func parseRetryAfter(resp *http.Response) time.Duration {
	if resp == nil {
		return 0
	}
	value := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if value == "" {
		return 0
	}
	if seconds, err := time.ParseDuration(value + "s"); err == nil {
		return seconds
	}
	if retryAt, err := http.ParseTime(value); err == nil {
		wait := time.Until(retryAt)
		if wait > 0 {
			return wait
		}
	}
	return 0
}

func looksLikeModelUnavailable(message, code string) bool {
	lower := strings.ToLower(message + " " + code)
	return strings.Contains(lower, "model or service id") ||
		strings.Contains(lower, "model does not exist") ||
		strings.Contains(lower, "model not found") || strings.Contains(lower, "model_not_found") ||
		strings.Contains(message, "模型或服务 ID") ||
		strings.Contains(message, "模型不存在") ||
		strings.Contains(message, "服务 ID 不存在")
}

func shouldRetryAIError(err error) bool {
	if err == nil {
		return false
	}
	var providerErr *AIProviderError
	if errors.As(err, &providerErr) {
		return providerErr.Retryable
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return netErr.Timeout() || netErr.Temporary()
	}
	return false
}

func aiErrorKind(err error) string {
	if err == nil {
		return ""
	}
	var providerErr *AIProviderError
	if errors.As(err, &providerErr) {
		return providerErr.Kind
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return AIErrorTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return AIErrorTimeout
	}
	return AIErrorProvider
}

func normalizeAIRetryCount(retries int) int {
	return min(2, max(0, retries))
}

func aiRetryDelay(err error, retryNumber int) time.Duration {
	var providerErr *AIProviderError
	if errors.As(err, &providerErr) && providerErr.RetryAfter > 0 {
		return min(providerErr.RetryAfter, 10*time.Second)
	}
	if retryNumber <= 0 {
		retryNumber = 1
	}
	return min(250*time.Millisecond*time.Duration(1<<(retryNumber-1)), 2*time.Second)
}

func firstNonEmptyAI(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
