package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type aiStubTransport func(*http.Request) (*http.Response, error)

func (f aiStubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func aiStubReply(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestAIProtocolRequests(t *testing.T) {
	for _, tc := range []struct {
		protocol                                 AIProtocol
		vendor, base, path, stream, models       string
		header, key, image, regular, sse, listed string
	}{
		{AIProtocolChatCompletions, "google", "/relay/v1/responses", "/relay/v1/chat/completions", "/relay/v1/chat/completions", "/relay/v1/models",
			"Authorization", "Bearer mock-key", `"image_url"`, `{"choices":[{"message":{"content":"OK"}}]}`,
			"data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\n\ndata: [DONE]\n", `{"data":[{"id":"other"}]}`},
		{AIProtocolResponses, "anthropic", "/relay/v1/chat/completions", "/relay/v1/responses", "/relay/v1/responses", "/relay/v1/models",
			"Authorization", "Bearer mock-key", `"input_image"`, `{"status":"completed","output_text":"OK"}`,
			"data:{\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\ndata: {\"type\":\"response.completed\"}\n", `{"data":["other"]}`},
		{AIProtocolAnthropic, "compatible", "/relay/v1/messages", "/relay/v1/messages", "/relay/v1/messages", "/relay/v1/models",
			"x-api-key", "mock-key", `"type":"base64"`, `{"content":[{"type":"thinking","text":"skip"},{"type":"text","text":"OK"}]}`,
			"data:{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"OK\"}}\n\ndata:{\"type\":\"message_stop\"}\n", `{"data":[{"id":"other","display_name":"Other"}]}`},
		{AIProtocolGemini, "compatible", "/relay/v1beta/models/old:generateContent", "/relay/v1beta/models/chosen:generateContent", "/relay/v1beta/models/chosen:streamGenerateContent", "/relay/v1beta/models",
			"x-goog-api-key", "mock-key", `"inline_data"`, `{"candidates":[{"content":{"parts":[{"thought":true,"text":"skip"},{"text":"OK"}]},"finishReason":"STOP"}]}`,
			`data: {"candidates":[{"content":{"parts":[{"thought":true,"text":"skip"},{"text":"O"},{"text":"K"}]},"finishReason":"STOP"}]}` + "\n", `{"models":[{"name":"models/other","supportedGenerationMethods":["generateContent"]}]}`},
	} {
		t.Run(string(tc.protocol), func(t *testing.T) {
			calls := 0
			cfg := AIConfig{EnableCloudAI: true, CloudProtocol: tc.protocol, CloudProvider: tc.vendor,
				CloudAPIURL: "https://mock.invalid" + tc.base + "?version=one", CloudAPIKey: "mock-key", CloudModel: "chosen"}
			cfg.transport = aiStubTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Header.Get(tc.header) != tc.key || strings.Contains(r.URL.String(), "mock-key") || r.URL.Query().Get("version") != "one" {
					t.Fatal("credential or query mismatch")
				}
				if tc.protocol == AIProtocolAnthropic && r.Header.Get("anthropic-version") == "" {
					t.Fatal("missing Anthropic version")
				}
				if r.Method == http.MethodGet {
					if r.URL.Path != tc.models || r.URL.Query().Has("alt") {
						t.Fatalf("models path %q", r.URL.Path)
					}
					return aiStubReply(200, tc.listed)
				}
				body, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(body), tc.image) {
					t.Fatal("missing image part")
				}
				if r.Header.Get("Accept") == "text/event-stream" {
					if r.URL.Path != tc.stream || (tc.protocol == AIProtocolGemini && r.URL.Query().Get("alt") != "sse") ||
						(tc.protocol != AIProtocolGemini && !strings.Contains(string(body), `"stream":true`)) {
						t.Fatalf("stream path or flags: %s", r.URL.Path)
					}
					return aiStubReply(200, tc.sse)
				}
				if r.URL.Path != tc.path {
					t.Fatalf("generation path %q", r.URL.Path)
				}
				return aiStubReply(200, tc.regular)
			})
			opts := &LLMCallOptions{Images: []ImageContent{{MimeType: "image/png", Base64: "ZGVtbw=="}}}
			if got, err := CallCloudLLM(cfg, "system", "user", opts); err != nil || got != "OK" {
				t.Fatalf("generation = %q, %v", got, err)
			}
			var streamed string
			done := 0
			err := CallCloudLLMStream(cfg, "system", "user", opts, func(chunk StreamChunk) bool {
				streamed += chunk.Content
				if chunk.Done {
					done++
				}
				return true
			})
			if err != nil || streamed != "OK" || done != 1 {
				t.Fatalf("stream = %q, done=%d, err=%v", streamed, done, err)
			}
			models, err := ListAIModels(context.Background(), cfg)
			if err != nil || len(models) != 1 || models[0].ID != "other" || cfg.CloudModel != "chosen" || calls != 3 {
				t.Fatalf("models=%v err=%v calls=%d", models, err, calls)
			}
		})
	}
}

func TestAIProtocolAutoAndOverrides(t *testing.T) {
	for _, tc := range []struct {
		provider string
		protocol AIProtocol
		base     string
		want     string
	}{
		{"cohere", AIProtocolAuto, "", "https://api.cohere.ai/compatibility/v1/chat/completions"},
		{"compatible", AIProtocolAuto, "https://proxy.invalid/v1/messages", "https://proxy.invalid/v1/messages"},
		{"compatible", AIProtocolAnthropic, "https://proxy.invalid/claude", "https://proxy.invalid/claude/v1/messages"},
		{"compatible", AIProtocolResponses, "https://proxy.invalid/v1/", "https://proxy.invalid/v1/responses"},
		{"compatible", AIProtocolGemini, "https://proxy.invalid/v1beta/models", "https://proxy.invalid/v1beta/models/new:generateContent"},
		{"compatible", AIProtocolAuto, "https://proxy.invalid/v1/models/old:streamGenerateContent?key=bad&alt=sse", "https://proxy.invalid/v1/models/new:generateContent"},
	} {
		e, err := ResolveAIEndpoint(AIConfig{CloudProvider: tc.provider, CloudProtocol: tc.protocol, CloudAPIURL: tc.base, CloudModel: "new"}, false)
		if err != nil || e.URL != tc.want {
			t.Fatalf("endpoint = %s, want %s, err=%v", e.URL, tc.want, err)
		}
	}
}

func TestAIModelSpecificParameters(t *testing.T) {
	for _, tc := range []struct {
		model, url, limit string
		sampling          bool
	}{
		{"o3-mini", "https://api.openai.com/v1", "max_completion_tokens", false},
		{"o1-preview", "https://proxy.invalid/v1", "max_completion_tokens", false},
		{"gpt-5.1", "https://proxy.invalid/v1/responses", "max_output_tokens", false},
		{"o4-mini", "https://api.openai.com/v1/responses", "max_output_tokens", false},
		{"gpt-4o-mini", "https://api.openai.com/v1", "max_completion_tokens", true},
		{"ordinary", "https://proxy.invalid/v1", "max_tokens", true},
	} {
		cfg := AIConfig{CloudProvider: "compatible", CloudAPIURL: tc.url, CloudModel: tc.model}
		e, err := ResolveAIEndpoint(cfg, false)
		if err != nil {
			t.Fatal(err)
		}
		body, err := aiPayload(cfg, e, "system", "user", &LLMCallOptions{MaxTokens: 50})
		_, hasTemp := body["temperature"]
		if err != nil || body[tc.limit] != 50 || hasTemp != tc.sampling || (tc.limit != "max_tokens" && body["max_tokens"] != nil) {
			t.Fatalf("invalid parameters for %s: %v", tc.model, body)
		}
	}
}

func TestAICloudProbesRequireEvidence(t *testing.T) {
	for _, tc := range []struct {
		capability, reply string
		ok                bool
	}{
		{"text", "OK", true}, {"text", "", false},
		{"image", "blue yellow", true}, {"image", "OK", false},
		{"translation", `{"title":"书名","description":"简介"}`, true}, {"translation", `{"title":"书名"}`, false},
		{"translation", `not JSON`, false},
		{"stream", "data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\n\ndata: [DONE]\n", true},
		{"stream", "data: [DONE]\n", false}, {"stream", "data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\n", false},
	} {
		calls := 0
		cfg := AIConfig{EnableCloudAI: true, EnableLocalAI: true, CloudProvider: "compatible", CloudAPIURL: "https://mock.invalid/v1",
			CloudAPIKey: "stub-key", CloudModel: "demo", MaxRetries: 2, FeatureProfiles: map[string]string{"translation": "missing", "image": "missing"}}
		cfg.transport = aiStubTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			body, _ := io.ReadAll(r.Body)
			if (tc.capability == "image") != strings.Contains(string(body), "data:image/png;base64,iVBOR") {
				t.Fatalf("wrong image payload on %s", tc.capability)
			}
			if tc.capability == "stream" {
				return aiStubReply(200, tc.reply)
			}
			content, _ := json.Marshal(tc.reply)
			return aiStubReply(200, `{"choices":[{"message":{"content":`+string(content)+`}}]}`)
		})
		result, err := CheckCloudCapability(context.Background(), cfg, tc.capability)
		if result.Success != tc.ok || (err == nil) != tc.ok || calls != 1 {
			t.Fatalf("%s: success=%t calls=%d err=%v", tc.capability, result.Success, calls, err)
		}
	}
}

func TestAIProviderErrorRedactsKeysAndStopsRedirects(t *testing.T) {
	calls := 0
	cfg := AIConfig{EnableCloudAI: true, CloudProtocol: AIProtocolAnthropic, CloudProvider: "compatible",
		CloudAPIURL: "https://one.invalid/v1", CloudAPIKey: "mock-private-key", CloudModel: "chosen"}
	cfg.transport = aiStubTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		resp, _ := aiStubReply(307, `{"error":{"message":"bad mock-private-key"}}`)
		resp.Header.Set("Location", "https://two.invalid/v1/messages")
		resp.Header.Set("X-Request-ID", "mock-private-key")
		return resp, nil
	})
	_, err := CallCloudLLM(cfg, "", "user", nil)
	if err == nil || strings.Contains(err.Error(), cfg.CloudAPIKey) || calls != 1 {
		t.Fatal("service redirect followed or error disclosed key")
	}
}

func TestAIFeatureProfileRouting(t *testing.T) {
	cfg := AIConfig{DefaultProfileID: "main", Profiles: []AIProfile{{ID: "main", CloudModel: "default"}, {ID: "extra", CloudModel: "selected"}},
		FeatureProfiles: map[string]string{"translation": "extra", "recommendation": "extra", "image": "extra", "chat": "extra"}}
	for _, scenario := range []string{"translate", "recommend_reason", "ai_recommend_goal", "recognize_content", "cover_analysis", "page_translate", "scraper_chat"} {
		got, err := cfg.forCall(&LLMCallOptions{Scenario: scenario})
		if err != nil || got.CloudModel != "selected" {
			t.Fatalf("route %s: %s, %v", scenario, got.CloudModel, err)
		}
	}
	if got, _ := cfg.forCall(&LLMCallOptions{Scenario: "summary"}); got.CloudModel != "default" {
		t.Fatal("unbound route did not inherit default")
	}
	if got, _ := cfg.forCall(&LLMCallOptions{Scenario: "ai_metadata_complete", Images: []ImageContent{{Base64: "abc"}}}); got.CloudModel != "selected" {
		t.Fatal("image route lost to text")
	}
	cfg.FeatureProfiles["chat"] = "missing"
	if _, err := cfg.forCall(&LLMCallOptions{Scenario: "chat"}); err == nil {
		t.Fatal("dangling route silently fell back")
	}
}
