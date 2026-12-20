package service

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
	"time"
)

type StreamChunk struct {
	Content string `json:"content"`
	Done    bool   `json:"done"`
	Error   string `json:"error,omitempty"`
}

// StreamCallback returns false to stop reading without emitting a done event.
type StreamCallback func(chunk StreamChunk) bool

// Streaming remains cloud-only. Never replay a partial stream on another service.
func CallCloudLLMStream(cfg AIConfig, system, user string, opts *LLMCallOptions, callback StreamCallback) error {
	if opts == nil {
		opts = &LLMCallOptions{}
	}
	cfg, err := cfg.forCall(opts)
	if err != nil {
		return err
	}
	if err := validateCloudCall(cfg); err != nil {
		return err
	}
	start := time.Now()
	resp, protocol, err := generateAI(cfg, system, user, opts, true)
	if err == nil {
		defer resp.Body.Close()
		err = readAIStream(resp.Body, protocol, cfg.CloudAPIKey, callback)
	}
	recordAICall(cfg, opts, start, tokenUsage{Protocol: string(protocol)}, err)
	return err
}

func readAIStream(r io.Reader, protocol AIProtocol, key string, callback StreamCallback) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	hasText := false
	for scanner.Scan() {
		line, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok || strings.TrimSpace(line) == "" {
			continue
		}
		text, done, err := aiStreamEvent(protocol, strings.TrimSpace(line))
		if err != nil {
			return safeAIError(err, key)
		}
		if text != "" {
			hasText = hasText || strings.TrimSpace(text) != ""
			if !callback(StreamChunk{Content: safeAIText(text, key)}) {
				return nil
			}
		}
		if done {
			if !hasText {
				return &AIProviderError{Kind: AIErrorInvalidResponse, Message: "流式响应未返回有效正文"}
			}
			callback(StreamChunk{Done: true})
			return nil
		}
	}
	if scanner.Err() != nil {
		return &AIProviderError{Kind: AIErrorInvalidResponse, Message: "读取 AI 流失败"}
	}
	return &AIProviderError{Kind: AIErrorInvalidResponse, Message: "未收到流式完成事件，请检查协议与模型"}
}

func aiStreamEvent(protocol AIProtocol, line string) (string, bool, *AIProviderError) {
	if line == "[DONE]" && (protocol == AIProtocolChatCompletions || protocol == AIProtocolResponses) {
		return "", true, nil
	}
	var event struct {
		Type    string          `json:"type"`
		Delta   json.RawMessage `json:"delta"`
		Error   json.RawMessage `json:"error"`
		Message json.RawMessage `json:"message"`
		Choices []struct {
			Delta struct {
				Content string `json:"content"`
			} `json:"delta"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Candidates []geminiCandidate `json:"candidates"`
		Response   struct {
			Status            string `json:"status"`
			IncompleteDetails struct {
				Reason string `json:"reason"`
			} `json:"incomplete_details"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"response"`
	}
	invalid := &AIProviderError{Kind: AIErrorInvalidResponse, Message: "无法解析流式响应，请检查协议"}
	if json.Unmarshal([]byte(line), &event) != nil {
		return "", false, invalid
	}
	if event.Type == "error" || event.Type == "response.failed" || event.Response.Status == "failed" || (len(event.Error) > 0 && string(event.Error) != "null") {
		var detail struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(event.Error, &detail)
		if event.Response.Error != nil {
			detail.Message = event.Response.Error.Message
		}
		var message string
		_ = json.Unmarshal(event.Message, &message)
		return "", false, &AIProviderError{Kind: AIErrorProvider, Message: firstNonEmptyAI(detail.Message, message, "AI 流式请求失败")}
	}
	switch protocol {
	case AIProtocolChatCompletions:
		if len(event.Choices) > 0 {
			choice := event.Choices[0]
			return choice.Delta.Content, false, aiFinishError(choice.FinishReason)
		}
	case AIProtocolResponses:
		switch event.Type {
		case "response.output_text.delta":
			var text string
			if json.Unmarshal(event.Delta, &text) != nil {
				return "", false, invalid
			}
			return text, false, nil
		case "response.completed":
			if event.Response.Status != "" && event.Response.Status != "completed" {
				return "", false, invalid
			}
			return "", true, nil
		case "response.incomplete":
			if strings.Contains(event.Response.IncompleteDetails.Reason, "max") {
				return "", false, aiFinishError("length")
			}
			return "", false, invalid
		}
	case AIProtocolAnthropic:
		switch event.Type {
		case "content_block_delta", "message_delta":
			var delta struct {
				Type       string `json:"type"`
				Text       string `json:"text"`
				StopReason string `json:"stop_reason"`
			}
			if json.Unmarshal(event.Delta, &delta) != nil {
				return "", false, invalid
			}
			if delta.Type == "text_delta" || delta.Type == "" {
				return delta.Text, false, aiFinishError(delta.StopReason)
			}
		case "message_stop":
			return "", true, nil
		}
	case AIProtocolGemini:
		if len(event.Candidates) > 0 {
			c := event.Candidates[0]
			var text strings.Builder
			for _, part := range c.Content.Parts {
				if !part.Thought && (part.Type == "" || part.Type == "text") {
					text.WriteString(part.Text)
				}
			}
			return text.String(), c.FinishReason == "STOP", aiFinishError(c.FinishReason)
		}
	}
	return "", false, nil
}
