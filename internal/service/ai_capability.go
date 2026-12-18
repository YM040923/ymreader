package service

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"unicode"
)

type AICapabilityResult struct {
	Success     bool              `json:"success"`
	Capability  string            `json:"capability"`
	Protocol    AIProtocol        `json:"protocol"`
	Provider    string            `json:"provider"`
	Model       string            `json:"model"`
	Reply       string            `json:"reply,omitempty"`
	Translation map[string]string `json:"translation,omitempty"`
}

// CheckCloudCapability sends one explicit probe to one draft. No library data,
// model discovery, other profiles, local fallback, retries or settings writes.
func CheckCloudCapability(ctx context.Context, cfg AIConfig, capability string) (AICapabilityResult, error) {
	cfg.EnableLocalAI, cfg.MaxRetries = false, 0
	cfg.Profiles, cfg.FeatureProfiles, cfg.DefaultProfileID = nil, nil, ""
	if err := validateCloudCall(cfg); err != nil {
		return AICapabilityResult{}, err
	}
	e, err := ResolveAIEndpoint(cfg, false)
	if err != nil {
		return AICapabilityResult{}, err
	}
	if capability == "" {
		capability = "translation" // original /test contract
	}
	result := AICapabilityResult{Capability: capability, Protocol: e.Protocol, Provider: cfg.CloudProvider, Model: cfg.CloudModel}
	opts := &LLMCallOptions{Context: ctx, Scenario: "test_" + capability, MaxTokens: 512, DisableThinking: true}
	const system = "This is a connection check. Follow the request exactly, with no explanation."
	const prompt = "Reply with the single word OK."
	switch capability {
	case "text":
		result.Reply, err = CallCloudLLM(cfg, system, prompt, opts)
	case "stream":
		var text strings.Builder
		err = CallCloudLLMStream(cfg, system, prompt, opts, func(chunk StreamChunk) bool {
			text.WriteString(chunk.Content)
			return true
		})
		result.Reply = finalModelText(text.String())
	case "translation":
		result.Translation, err = translateMetadataFields(ctx, cfg, map[string]string{
			"title": "The Apothecary Diaries", "description": "A palace mystery story.",
		}, "zh-CN", 1)
		if err == nil {
			for _, field := range []string{"title", "description"} {
				if !strings.ContainsFunc(result.Translation[field], func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
					return result, &AIProviderError{Kind: AIErrorInvalidResponse, Message: "未收到包含中文标题和简介的完整翻译 JSON"}
				}
			}
			result.Reply = result.Translation["title"]
		}
	case "image":
		demo, imageErr := aiProbeImage()
		if imageErr != nil {
			return result, imageErr
		}
		opts.Images = []ImageContent{demo}
		result.Reply, err = CallCloudLLM(cfg, system, "Name the two solid colors from left to right. Reply with only two English color names separated by a space.", opts)
		answer := strings.ToLower(strings.Trim(result.Reply, " \n\t.\"`"))
		if err == nil && strings.Join(strings.Fields(strings.ReplaceAll(answer, ",", " ")), " ") != "blue yellow" {
			return result, &AIProviderError{Kind: AIErrorInvalidResponse, Message: "未正确识别示例图的两种颜色，图片能力尚未验证"}
		}
	default:
		return result, invalidAIConfig("未知测试类型")
	}
	if err != nil {
		return result, err
	}
	if strings.TrimSpace(result.Reply) == "" {
		return result, &AIProviderError{Kind: AIErrorInvalidResponse, Message: "测试未收到有效正文"}
	}
	if capability == "text" || capability == "stream" {
		// A plain refusal or an unrelated response is not a successful test.
		if !strings.EqualFold(strings.Trim(result.Reply, " \t\r\n.。!！\"`"), "OK") {
			return result, &AIProviderError{Kind: AIErrorInvalidResponse, Message: "模型未按示例要求回复 OK，能力尚未验证"}
		}
	}
	result.Success = true
	return result, nil
}

func aiProbeImage() (ImageContent, error) {
	img := image.NewRGBA(image.Rect(0, 0, 96, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 48; x++ {
			img.SetRGBA(x, y, color.RGBA{B: 255, A: 255})
			img.SetRGBA(x+48, y, color.RGBA{R: 255, G: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return ImageContent{}, err
	}
	return ImageContent{MimeType: "image/png", Base64: encodeBase64(buf.Bytes())}, nil
}
