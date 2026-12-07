package scheduler

import (
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/keypool"
	"github.com/BenedictKing/ccx/internal/metrics"
)

func TestKeyRuntimeStatesReportsCooldownAndCircuit(t *testing.T) {
	upstream := config.UpstreamConfig{
		ChannelUID: "uid-glm", Name: "glm", BaseURL: "https://glm.example", ServiceType: "claude", Status: "active",
		APIKeys: []string{"sk-cool", "sk-group", "sk-open", "sk-ok"},
		APIKeyConfigs: []config.APIKeyConfig{
			{Key: "sk-cool"},
			{Key: "sk-group", QuotaGroup: "shared"},
			{Key: "sk-open"},
			{Key: "sk-ok"},
		},
	}
	sch, cleanup := createTestScheduler(t, config.Config{Upstream: []config.UpstreamConfig{upstream}})
	defer cleanup()
	upstream = sch.configManager.GetConfig().Upstream[0]

	now := time.Now()
	keyUntil := now.Add(20 * time.Minute)
	groupUntil := now.Add(40 * time.Minute)
	sch.rateLimitManager.SetCooldownScoped("Messages", upstream.ChannelUID, keypool.LimiterScope("sk-cool", ""), time.Until(keyUntil), now)
	sch.rateLimitManager.SetCooldownScoped("Messages", upstream.ChannelUID, keypool.LimiterScope("sk-group", "shared"), time.Until(groupUntil), now)
	serviceType := NormalizedMetricsServiceType(ChannelKindMessages, upstream.ServiceType)
	sch.messagesMetricsManager.RecordFailureWithClass(upstream.BaseURL, "sk-open", serviceType, metrics.FailureClassOverloaded)

	states := sch.KeyRuntimeStates(ChannelKindMessages, upstream, now)
	if len(states) != 4 {
		t.Fatalf("states = %+v", states)
	}
	if states[0].CooldownUntil == "" || states[0].CircuitState != "" {
		t.Errorf("sk-cool = %+v, want cooldown only", states[0])
	}
	if got, _ := time.Parse(time.RFC3339, states[1].CooldownUntil); got.Before(groupUntil.Add(-time.Second)) {
		t.Errorf("sk-group cooldown = %q, want quota group cooldown %v", states[1].CooldownUntil, groupUntil)
	}
	if states[2].CircuitState != "open" || states[2].CooldownUntil != "" {
		t.Errorf("sk-open = %+v, want open circuit", states[2])
	}
	if states[3] != (KeyRuntimeState{}) {
		t.Errorf("sk-ok = %+v, want empty", states[3])
	}

	upstream.CircuitBreakerDisabled = true
	if got := sch.KeyRuntimeStates(ChannelKindMessages, upstream, now)[2]; got.CircuitState != "" {
		t.Errorf("circuit breaker disabled still reports %+v", got)
	}
	if _, cooling := sch.ChannelCooldownUntil(ChannelKindMessages, upstream.ChannelUID, now); cooling {
		t.Error("channel cooldown reported without channel-level hint")
	}
}

func TestRunDueUsageLimitRecoveries(t *testing.T) {
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	sch, cleanup := createTestScheduler(t, config.Config{Upstream: []config.UpstreamConfig{{
		Name: "glm", BaseURL: "https://glm.example", ServiceType: "claude", Status: "active",
		APIKeys: []string{"sk-live"},
		DisabledAPIKeys: []config.DisabledKeyInfo{
			{Key: "sk-due", Reason: config.DisabledReasonUsageLimit, RecoverAt: past},
			{Key: "sk-later", Reason: config.DisabledReasonUsageLimit, RecoverAt: future},
			{Key: "sk-balance", Reason: "insufficient_balance", RecoverAt: past},
		},
	}}})
	defer cleanup()

	results, err := sch.RunDueUsageLimitRecoveries(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || len(results[0].RestoredKeys) != 1 || results[0].RestoredKeys[0] != "sk-due" {
		t.Fatalf("results = %+v", results)
	}
	up := sch.configManager.GetConfig().Upstream[0]
	if len(up.APIKeys) != 2 || len(up.DisabledAPIKeys) != 2 {
		t.Fatalf("apiKeys = %v, disabled = %+v", up.APIKeys, up.DisabledAPIKeys)
	}
	if again, err := sch.RunDueUsageLimitRecoveries(time.Now()); err != nil || len(again) != 0 {
		t.Fatalf("second run = %+v, %v", again, err)
	}
}
