package config

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestDueForScheduledRecoveryLegacyTimestamps(t *testing.T) {
	now := time.Date(2026, 4, 20, 8, 0, 1, 0, time.UTC)
	recent := now.Add(-time.Hour + time.Second).Format(time.RFC3339)
	atHour := now.Add(-time.Hour).Format(time.RFC3339)
	future := now.Add(time.Hour).Format(time.RFC3339)
	for _, tc := range []struct {
		name, disabledAt, recoverAt string
		want                        bool
	}{
		{"both missing", "", "", true},
		{"invalid disabledAt", "bad", "", true},
		{"invalid recoverAt", "", "bad", true},
		{"both invalid", "bad", "bad", true},
		{"explicit future with invalid disabledAt", "bad", future, false},
		{"explicit future with expired disabledAt", atHour, future, false},
		{"explicit due despite recent disabledAt", recent, now.Format(time.RFC3339), true},
		{"invalid recoverAt falls back to recent disabledAt", recent, "bad", false},
		{"invalid recoverAt falls back to one hour", atHour, "bad", true},
		{"no recoverAt before one hour", recent, "", false},
		{"no recoverAt at one hour with offset", "2026-04-20T15:00:01+08:00", "", true},
		{"future disabledAt", future, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dk := DisabledKeyInfo{Reason: "insufficient_balance", DisabledAt: tc.disabledAt, RecoverAt: tc.recoverAt}
			if got := dk.dueForScheduledRecovery(now); got != tc.want {
				t.Errorf("due = %t, want %t", got, tc.want)
			}
			dk.Reason = "authentication_error"
			if dk.dueForScheduledRecovery(now) {
				t.Error("timestamps overrode a nonrecoverable reason")
			}
		})
	}
}

func TestScheduledKeyRecoveryChecksCurrentChannel(t *testing.T) {
	now := time.Now().UTC()
	cm := &ConfigManager{configFile: filepath.Join(t.TempDir(), "config.json"), config: Config{Upstream: []UpstreamConfig{{
		ChannelUID: "replacement", Status: "suspended",
		DisabledAPIKeys: []DisabledKeyInfo{{Key: "ready", Reason: "quota"}},
	}}}}
	observed := cm.GetConfig().Upstream[0]
	removed := observed
	removed.ChannelUID = "removed"
	if _, err := cm.RestoreScheduledChannelKeys("Messages", 0, removed, now); !errors.Is(err, ErrChannelUIDConflict) {
		t.Fatalf("stale channel identity returned %v", err)
	}
	if _, err := cm.RestoreScheduledChannelKeys("Messages", 1, observed, now); err == nil {
		t.Fatal("accepted a missing channel index")
	}
	channel := &cm.config.Upstream[0]
	channel.Status = "disabled"
	if got, err := cm.RestoreScheduledChannelKeys("Messages", 0, observed, now); err != nil || got.ActivatedChannel || len(got.RestoredKeys) != 0 {
		t.Fatalf("disabled channel = %+v, %v", got, err)
	}
	channel.Status = "suspended"
	channel.DisabledAPIKeys[0].RecoverAt = now.Add(time.Hour).Format(time.RFC3339)
	if got, err := cm.RestoreScheduledChannelKeys("Messages", 0, observed, now); err != nil || got.ActivatedChannel || len(got.RestoredKeys) != 0 {
		t.Fatalf("postponed recovery = %+v, %v", got, err)
	}
	// 扫描时处于 active，提交前被人工暂停。只恢复到期的 Key。
	observed.Status = "active"
	channel.DisabledAPIKeys[0].RecoverAt = now.Format(time.RFC3339)
	got, err := cm.RestoreScheduledChannelKeys("Messages", 0, observed, now)
	if err != nil || len(got.RestoredKeys) != 1 || got.ActivatedChannel || cm.GetConfig().Upstream[0].Status != "suspended" {
		t.Fatalf("pause after scan = %+v, %v", got, err)
	}
}

func TestScheduledKeyRecoveryPreservesPersistedManualPause(t *testing.T) {
	now := time.Now()
	manager := newChannelUpdateManager(t, "messages", UpstreamConfig{
		ChannelUID: "manual", Name: "channel", ServiceType: "claude", BaseURL: "https://fixture.invalid",
		Status: "active", APIKeys: []string{"fixture-key"},
	})
	if err := manager.SetChannelStatus(0, "suspended", "manual"); err != nil {
		t.Fatal(err)
	}
	if err := manager.BlacklistKeyUntil("Messages", 0, "fixture-key", "usage_limit", "", now.Add(time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewConfigManager(manager.configFile, "")
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	observed := restarted.GetConfig().Upstream[0]
	result, err := restarted.RestoreDueUsageLimitKeys("Messages", 0, observed, now.Add(2*time.Hour))
	current := restarted.GetConfig().Upstream[0]
	if err != nil || len(result.RestoredKeys) != 1 || result.ActivatedChannel || current.Status != "suspended" || !current.ManuallySuspended {
		t.Fatalf("recovery = %+v, %v; status=%s manual=%t", result, err, current.Status, current.ManuallySuspended)
	}
}
