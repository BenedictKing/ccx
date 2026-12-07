package config

import (
	"path/filepath"
	"testing"
	"time"
)

func newUsageLimitTestManager(t *testing.T, upstream UpstreamConfig) *ConfigManager {
	t.Helper()
	return &ConfigManager{
		configFile:      filepath.Join(t.TempDir(), "config.json"),
		config:          Config{Upstream: []UpstreamConfig{upstream}},
		failedKeysCache: make(map[string]*FailedKey),
	}
}

func TestBlacklistKeyUntilRecoverAt(t *testing.T) {
	future := time.Now().Add(3 * time.Hour).Truncate(time.Second)
	for _, tc := range []struct {
		name, reason, upstreamRecoverAt string
		want                            func(string) bool
	}{
		{"usage limit keeps upstream reset", DisabledReasonUsageLimit, future.Format(time.RFC3339), func(got string) bool {
			return got == future.Format(time.RFC3339)
		}},
		{"usage limit without reset waits for slot", DisabledReasonUsageLimit, "", func(got string) bool { return got == "" }},
		{"usage limit rejects past reset", DisabledReasonUsageLimit, time.Now().Add(-time.Minute).Format(time.RFC3339), func(got string) bool { return got == "" }},
		{"usage limit rejects implausible reset", DisabledReasonUsageLimit, time.Now().Add(40 * 24 * time.Hour).Format(time.RFC3339), func(got string) bool { return got == "" }},
		{"balance falls back to one hour", "insufficient_balance", "", func(got string) bool {
			at, err := time.Parse(time.RFC3339, got)
			return err == nil && at.Sub(time.Now()) > 50*time.Minute && at.Sub(time.Now()) <= time.Hour
		}},
		{"authentication never auto recovers", "authentication_error", future.Format(time.RFC3339), func(got string) bool { return got == "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cm := newUsageLimitTestManager(t, UpstreamConfig{Name: "glm", APIKeys: []string{"sk-a", "sk-b"}, Status: "active"})
			if err := cm.BlacklistKeyUntil("Messages", 0, "sk-a", tc.reason, "msg", tc.upstreamRecoverAt); err != nil {
				t.Fatal(err)
			}
			up := cm.GetConfig().Upstream[0]
			if len(up.DisabledAPIKeys) != 1 || up.DisabledAPIKeys[0].Reason != tc.reason {
				t.Fatalf("disabled = %+v", up.DisabledAPIKeys)
			}
			if got := up.DisabledAPIKeys[0].RecoverAt; !tc.want(got) {
				t.Fatalf("recoverAt = %q", got)
			}
		})
	}
}

func TestRestoreDueUsageLimitKeysOnlyRestoresUpstreamReset(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	past := now.Add(-time.Minute).Format(time.RFC3339)
	longAgo := now.Add(-2 * time.Hour).Format(time.RFC3339)
	cm := newUsageLimitTestManager(t, UpstreamConfig{
		ChannelUID: "uid", Name: "glm", Status: "active", APIKeys: []string{"sk-live"},
		DisabledAPIKeys: []DisabledKeyInfo{
			{Key: "sk-due", Reason: DisabledReasonUsageLimit, DisabledAt: longAgo, RecoverAt: past},
			{Key: "sk-future", Reason: DisabledReasonUsageLimit, DisabledAt: longAgo, RecoverAt: now.Add(time.Hour).Format(time.RFC3339)},
			{Key: "sk-no-reset", Reason: DisabledReasonUsageLimit, DisabledAt: longAgo},
			{Key: "sk-balance", Reason: "insufficient_balance", DisabledAt: longAgo, RecoverAt: past},
		},
		DisabledKeyModels: []DisabledKeyModelInfo{{Key: "sk-live", Model: "glm-5", RecoverAt: past}},
	})
	observed := cm.GetConfig().Upstream[0]
	got, err := cm.RestoreDueUsageLimitKeys("Messages", 0, observed, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.RestoredKeys) != 1 || got.RestoredKeys[0] != "sk-due" || len(got.RestoredKeyModels) != 0 {
		t.Fatalf("restored = %+v", got)
	}
	up := cm.GetConfig().Upstream[0]
	if len(up.DisabledAPIKeys) != 3 || len(up.DisabledKeyModels) != 1 {
		t.Fatalf("remaining disabled = %+v, key models = %+v", up.DisabledAPIKeys, up.DisabledKeyModels)
	}
	// UTC 槽位仍按原规则处理：无 recoverAt 的 usage_limit 满 1 小时可恢复。
	slot, err := cm.RestoreScheduledChannelKeys("Messages", 0, cm.GetConfig().Upstream[0], now)
	if err != nil {
		t.Fatal(err)
	}
	restored := map[string]bool{}
	for _, key := range slot.RestoredKeys {
		restored[key] = true
	}
	if !restored["sk-no-reset"] || !restored["sk-balance"] || restored["sk-future"] {
		t.Fatalf("slot restored = %v", slot.RestoredKeys)
	}
}

func TestRemoteTokenDeletionCancelsUsageLimitRecovery(t *testing.T) {
	reset := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	cm := newUsageLimitTestManager(t, UpstreamConfig{
		ChannelUID: "uid", Name: "site", Status: "active", APIKeys: []string{"sk-a"},
		APIKeyConfigs: []APIKeyConfig{{Key: "sk-a", SourceAccountUID: "account"}},
	})
	if err := cm.BlacklistKeyUntil("Messages", 0, "sk-a", DisabledReasonUsageLimit, "usage limit", reset.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	observed := cm.GetConfig().Upstream[0]
	if len(observed.DisabledAPIKeys) != 1 {
		t.Fatalf("disabled Keys = %d, want 1", len(observed.DisabledAPIKeys))
	}
	before := observed.DisabledAPIKeys[0]
	if before.RecoverAt != reset.Format(time.RFC3339) {
		t.Fatalf("recoverAt = %q, want %s", before.RecoverAt, reset)
	}
	if found, err := cm.MarkRemoteTokenDeletedKey("Messages", "uid", "sk-a", func(UpstreamConfig) bool { return true }); err != nil || !found {
		t.Fatalf("mark remote deletion: found=%v err=%v", found, err)
	}
	// 恢复循环可能持有对账前的渠道快照。
	recovered, err := cm.RestoreDueUsageLimitKeys("Messages", 0, observed, reset)
	if err != nil || len(recovered.RestoredKeys) != 0 {
		t.Fatalf("restored a remotely removed Key: %+v, err=%v", recovered, err)
	}
	upstream := cm.GetConfig().Upstream[0]
	if len(upstream.DisabledAPIKeys) != 1 || len(upstream.APIKeys) != 0 {
		t.Fatalf("unexpected Key state: %d disabled, %d active", len(upstream.DisabledAPIKeys), len(upstream.APIKeys))
	}
	after := upstream.DisabledAPIKeys[0]
	if after.Reason != "remote_token_deleted" || after.RecoverAt != "" || after.DisabledAt != before.DisabledAt ||
		after.Config == nil || after.Config.SourceAccountUID != "account" {
		t.Fatalf("wrong disabled reason, recovery deadline, or config snapshot: %+v", after)
	}
}

func TestDueForUsageLimitRecovery(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		dk   DisabledKeyInfo
		want bool
	}{
		{"due", DisabledKeyInfo{Reason: DisabledReasonUsageLimit, RecoverAt: now.Format(time.RFC3339)}, true},
		{"future", DisabledKeyInfo{Reason: DisabledReasonUsageLimit, RecoverAt: now.Add(time.Minute).Format(time.RFC3339)}, false},
		{"missing", DisabledKeyInfo{Reason: DisabledReasonUsageLimit}, false},
		{"invalid", DisabledKeyInfo{Reason: DisabledReasonUsageLimit, RecoverAt: "bad"}, false},
		{"balance", DisabledKeyInfo{Reason: "insufficient_balance", RecoverAt: now.Add(-time.Hour).Format(time.RFC3339)}, false},
	} {
		if got := tc.dk.DueForUsageLimitRecovery(now); got != tc.want {
			t.Errorf("%s: due = %v, want %v", tc.name, got, tc.want)
		}
	}
	if !IsAutoRecoverableDisabledReason(DisabledReasonUsageLimit) {
		t.Fatal("usage_limit should be auto recoverable")
	}
}
