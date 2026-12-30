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
	sch.rateLimitManager.SetCooldownScoped("", "", keypool.CredentialScope("sk-cool"), time.Until(keyUntil), now)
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

func TestResetChannelRateLimitStateClearsResumeCooldowns(t *testing.T) {
	upstream := config.UpstreamConfig{
		ChannelUID: "uid-resume", Name: "resume", BaseURL: "https://resume.example", ServiceType: "claude", Status: "active",
		APIKeys:       []string{"sk-key", "sk-group"},
		APIKeyConfigs: []config.APIKeyConfig{{Key: "sk-key"}, {Key: "sk-group", QuotaGroup: "shared"}},
	}
	sch, cleanup := createTestScheduler(t, config.Config{Upstream: []config.UpstreamConfig{upstream}})
	defer cleanup()
	now := time.Now()
	manager := sch.GetRateLimitManager()
	manager.SetCooldownScoped("Messages", upstream.ChannelUID, "", time.Minute, now)
	manager.SetCooldownScoped("Messages", upstream.ChannelUID, keypool.LimiterScope("sk-group", "shared"), time.Minute, now)
	manager.SetCooldownScoped("", "", keypool.CredentialScope("sk-key"), time.Minute, now)
	manager.SetCooldownScoped("", "", keypool.CredentialScope("sk-group"), time.Minute, now)

	sch.ResetChannelRateLimitState(0, ChannelKindMessages)

	if _, cooling := sch.ChannelCooldownUntil(ChannelKindMessages, upstream.ChannelUID, now); cooling {
		t.Fatal("channel cooldown was not cleared")
	}
	for i, state := range sch.KeyRuntimeStates(ChannelKindMessages, sch.ConfigSnapshot().Upstream[0], now) {
		if state.CooldownUntil != "" {
			t.Fatalf("key %d still has cooldown: %+v", i, state)
		}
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

// Key 全局限速跨协议共用：Messages 占满并发或触发冷却后，Responses 渠道选 Key 时同样避开。
func TestCredentialRateLimitLoadSharedAcrossProtocols(t *testing.T) {
	messages := config.UpstreamConfig{
		ChannelUID: "uid-m", Name: "glm-m", BaseURL: "https://glm.example", ServiceType: "claude", Status: "active",
		APIKeys: []string{"sk-shared"},
	}
	responses := config.UpstreamConfig{
		ChannelUID: "uid-r", Name: "glm-r", BaseURL: "https://glm.example", ServiceType: "responses", Status: "active",
		APIKeys: []string{"sk-shared"},
	}
	sch, cleanup := createTestScheduler(t, config.Config{
		Upstream:          []config.UpstreamConfig{messages},
		ResponsesUpstream: []config.UpstreamConfig{responses},
		KeyRateLimits:     map[string]config.KeyRateLimit{config.KeyRateLimitID("sk-shared"): {MaxConcurrent: 1}},
	})
	defer cleanup()
	responses = sch.configManager.GetConfig().ResponsesUpstream[0]
	candidate := keypool.CandidatesForModel(&responses, nil, "")[0]
	now := time.Now()

	if deferred, _, _ := sch.CredentialRateLimitLoad(ChannelKindResponses, &responses, candidate, now); deferred {
		t.Fatal("idle shared key should not be deferred")
	}
	limiter := sch.rateLimitManager.GetCredential(keypool.CredentialScope("sk-shared"))
	release, err := limiter.Acquire(t.Context(), 0, now)
	if err != nil {
		t.Fatal(err)
	}
	if deferred, ratio, cooling := sch.CredentialRateLimitLoad(ChannelKindResponses, &responses, candidate, now); !deferred || ratio < 1 || cooling {
		t.Fatalf("saturated shared key: deferred=%v ratio=%v cooling=%v", deferred, ratio, cooling)
	}
	release()

	sch.rateLimitManager.SetCooldownScoped("", "", keypool.CredentialScope("sk-shared"), time.Minute, now)
	if deferred, _, cooling := sch.CredentialRateLimitLoad(ChannelKindResponses, &responses, candidate, now); !deferred || !cooling {
		t.Fatalf("cooling shared key: deferred=%v cooling=%v", deferred, cooling)
	}
	if states := sch.KeyRuntimeStates(ChannelKindResponses, responses, now); states[0].CooldownUntil == "" {
		t.Fatalf("responses key state = %+v, want shared cooldown", states[0])
	}
}
