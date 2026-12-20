package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
)

// In-memory Gin requests only. No HTTP listener or provider connection.
func aiSettingsRequest(t *testing.T, method, path string, payload any, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
	}
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	ctx.Request = httptest.NewRequest(method, path, bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	handler(ctx)
	if strings.Contains(w.Body.String(), "private-") {
		t.Fatal("credential exposed to client")
	}
	return w
}

func TestAISettingsPreserveScopedKeys(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	h := NewAIHandler()
	legacy := service.AIConfig{CloudProvider: "compatible", CloudAPIURL: "https://a.invalid/v1", CloudAPIKey: "private-primary",
		EnableCloudAI: true, CloudModel: "manual", LocalEngine: "custom", LocalModelPath: "/example/sample.gguf", Threads: 7, MaxTokens: 1212}
	if err := service.SaveAIConfig(legacy); err != nil {
		t.Fatal(err)
	}
	w := aiSettingsRequest(t, http.MethodGet, "/api/ai/settings", nil, h.GetSettings)
	var view service.AIConfig
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || w.Code != 200 || view.CloudAPIKey != "****" || len(view.Profiles) != 1 || view.Profiles[0].CloudAPIKey != "****" {
		t.Fatal("legacy credentials were not masked")
	}
	if len(service.LoadAIConfig().Profiles) != 0 {
		t.Fatal("GET rewrote legacy settings")
	}
	second := service.AIProfile{ID: "second", Name: "Other", CloudProvider: "compatible", CloudAPIURL: legacy.CloudAPIURL,
		CloudAPIKey: "private-secondary", CloudModel: "other", CloudProtocol: service.AIProtocolResponses}
	first := view.Profiles[0]
	first.CloudAPIKey = "" // an empty replacement field also preserves the scoped key
	payload := gin.H{"defaultProfileId": second.ID, "profiles": []service.AIProfile{second, first}, "featureProfiles": gin.H{"image": first.ID}}
	w = aiSettingsRequest(t, http.MethodPut, "/api/ai/settings", payload, h.UpdateSettings)
	if w.Code != 200 {
		t.Fatalf("save returned %d", w.Code)
	}
	w = aiSettingsRequest(t, http.MethodPut, "/api/ai/settings", gin.H{"maxRetries": 1}, h.UpdateSettings)
	got := service.LoadAIConfig()
	if w.Code != 200 || len(got.Profiles) != 2 || got.CloudAPIKey != second.CloudAPIKey || got.Profiles[1].CloudAPIKey != legacy.CloudAPIKey ||
		got.LocalModelPath != legacy.LocalModelPath || got.Threads != 7 || got.LocalEngine != "custom" || got.FeatureProfiles["image"] != first.ID || got.MaxTokens != 1212 || got.MaxRetries != 1 {
		t.Fatal("partial update lost settings or swapped keys")
	}
	for _, p := range got.MaskedSettings().Profiles {
		draft, err := got.CloudDraft(p)
		if err != nil || draft.CloudAPIKey == "" || draft.CloudAPIKey == "****" || (draft.CloudAPIKey == second.CloudAPIKey) != (p.ID == second.ID) {
			t.Fatal("draft picked up a different profile's key")
		}
	}
}

func TestAISettingsRejectMismatchedService(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	h := NewAIHandler()
	saved := service.AIConfig{CloudProvider: "compatible", CloudAPIURL: "https://mock.invalid/path/v1", CloudAPIKey: "private-original", CloudModel: "one"}
	if err := service.SaveAIConfig(saved); err != nil {
		t.Fatal(err)
	}
	old := saved.MaskedSettings().Profiles[0]
	for _, change := range []func(*service.AIProfile){
		func(p *service.AIProfile) { p.ID = "missing" },
		func(p *service.AIProfile) { p.CloudAPIURL = "https://mock.invalid/path/other" },
		func(p *service.AIProfile) { p.CloudProvider = "google" },
	} {
		p := old
		change(&p)
		if _, err := saved.CloudDraft(p); err == nil {
			t.Fatal("masked draft accepted for different service")
		}
		w := aiSettingsRequest(t, http.MethodPut, "/api/ai/settings", gin.H{"profiles": []service.AIProfile{p}, "defaultProfileId": p.ID}, h.UpdateSettings)
		if w.Code != 400 || service.LoadAIConfig().CloudAPIKey != saved.CloudAPIKey {
			t.Fatal("mismatched key was saved")
		}
	}
	w := aiSettingsRequest(t, http.MethodPut, "/api/ai/settings", gin.H{"featureProfiles": gin.H{"text": "missing"}}, h.UpdateSettings)
	if w.Code != 400 {
		t.Fatal("dangling profile reference accepted")
	}
}
