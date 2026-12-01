package config

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestChannelUpdateFromAPIKeepsSitePricing(t *testing.T) {
	cm, err := NewConfigManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatalf("NewConfigManager: %v", err)
	}
	t.Cleanup(func() { _ = cm.Close() })
	snapshot := map[string]SiteModelPrice{"gpt-4o": {Input: 2.5, Output: 10, CacheRead: 1.25, CacheWrite: 3.125}}
	if err := cm.AddChatUpstream(UpstreamConfig{Name: "site", BaseURL: "https://relay.invalid", APIKeys: []string{"sk-a"}, ServiceType: "openai", SitePricing: snapshot}); err != nil {
		t.Fatalf("AddChatUpstream: %v", err)
	}

	var updates UpstreamUpdate
	if err := json.Unmarshal([]byte(`{"name":"renamed","sitePricing":{"gpt-4o":{"input":99}}}`), &updates); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, err := cm.UpdateChatUpstream(0, updates); err != nil {
		t.Fatalf("UpdateChatUpstream: %v", err)
	}
	got := cm.GetConfig().ChatUpstream[0]
	if got.Name != "renamed" || got.SitePricing["gpt-4o"] != snapshot["gpt-4o"] {
		t.Fatalf("API update must not write or clear sitePricing, got name=%q pricing=%+v", got.Name, got.SitePricing)
	}

	cleared := map[string]SiteModelPrice{}
	if _, err := cm.UpdateChatUpstream(0, UpstreamUpdate{SitePricing: &cleared}); err != nil {
		t.Fatalf("internal sitePricing update: %v", err)
	}
	if len(cm.GetConfig().ChatUpstream[0].SitePricing) != 0 {
		t.Fatalf("internal sync should replace snapshot")
	}
}
