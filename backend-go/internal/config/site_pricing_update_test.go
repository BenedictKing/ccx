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
	if err := cm.AddChatUpstream(UpstreamConfig{Name: "site", BaseURL: "https://relay.invalid", APIKeys: []string{"sk-a"}, ServiceType: "openai", SiteAccountUID: "account", SiteGroup: "default", SitePricing: snapshot}); err != nil {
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
	if _, err := cm.UpdateChatUpstream(0, UpstreamUpdate{SitePricing: &snapshot}); err != nil {
		t.Fatalf("refresh snapshot: %v", err)
	}
	group := "vip"
	if _, err := cm.UpdateChatUpstream(0, UpstreamUpdate{SiteGroup: &group}); err != nil {
		t.Fatalf("change group: %v", err)
	}
	if got := cm.GetConfig().ChatUpstream[0]; got.SiteGroup != group || len(got.SitePricing) != 0 {
		t.Fatalf("changed group retained old pricing: %+v", got.SitePricing)
	}
}

func TestRechargeRateValidationAndUpdate(t *testing.T) {
	cm, err := NewConfigManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatalf("NewConfigManager: %v", err)
	}
	t.Cleanup(func() { _ = cm.Close() })
	zero := 0.0
	if err := cm.AddChatUpstream(UpstreamConfig{Name: "bad", BaseURL: "https://relay.invalid", APIKeys: []string{"sk-a"}, ServiceType: "openai", RechargeRate: &zero}); err == nil {
		t.Fatalf("zero recharge rate must be rejected")
	}
	if err := cm.AddChatUpstream(UpstreamConfig{Name: "ok", BaseURL: "https://relay.invalid", APIKeys: []string{"sk-a"}, ServiceType: "openai"}); err != nil {
		t.Fatalf("AddChatUpstream: %v", err)
	}
	for _, tc := range []struct {
		body    string
		wantErr bool
		want    float64
	}{
		{`{"rechargeRate":1.2}`, false, 1.2},
		{`{"rechargeRate":-1}`, true, 1.2},
		{`{"name":"ok"}`, false, 1.2},
		{`{"rechargeRate":null}`, false, DefaultUSDToCNYRate},
	} {
		var updates UpstreamUpdate
		if err := json.Unmarshal([]byte(tc.body), &updates); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.body, err)
		}
		_, err := cm.UpdateChatUpstream(0, updates)
		if (err != nil) != tc.wantErr {
			t.Fatalf("%s: err = %v, wantErr %v", tc.body, err, tc.wantErr)
		}
		channel := cm.GetConfig().ChatUpstream[0]
		if got := channel.EffectiveRechargeRate(); got != tc.want {
			t.Fatalf("%s: effective rate = %v, want %v", tc.body, got, tc.want)
		}
	}
}
