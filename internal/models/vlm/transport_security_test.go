package vlm

import (
	"testing"

	secutils "github.com/Tencent/WeKnora/internal/utils"
)

func withVLMSSRFWhitelist(t *testing.T, raw string) {
	t.Helper()
	t.Setenv("SSRF_WHITELIST", raw)
	secutils.ResetSSRFWhitelistForTest()
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)
}

func TestRemoteAPIVLMRejectsInternalBaseURL(t *testing.T) {
	withVLMSSRFWhitelist(t, "")

	_, err := NewRemoteAPIVLM(&Config{
		BaseURL:   "http://169.254.169.254/latest/meta-data/",
		ModelName: "vlm-test",
	})
	if err == nil {
		t.Fatalf("NewRemoteAPIVLM returned nil error for blocked internal BaseURL")
	}
}

func TestRemoteAPIVLMLocalRelay(t *testing.T) {
	t.Setenv("LOCAL_CHAT_RELAY_ORIGIN", "192.0.2.2:8686")
	withVLMSSRFWhitelist(t, "model-relay")
	cfg := &Config{BaseURL: "http://192.0.2.2:8686/v1", ModelName: "vision", Provider: "generic"}
	if _, err := NewRemoteAPIVLM(cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "http://192.0.2.2:8686/v1" {
		t.Fatal("stored URL changed")
	}
	cfg.BaseURL = "http://192.0.2.2:8687/v1"
	if _, err := NewRemoteAPIVLM(cfg); err == nil {
		t.Fatal("unconfigured port accepted")
	}
}
