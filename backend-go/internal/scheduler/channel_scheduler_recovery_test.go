package scheduler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
)

func TestScheduledRecoveryPublishesActivationWithKeysBeforeUpdatingMetrics(t *testing.T) {
	now := time.Date(2026, 4, 20, 8, 0, 1, 0, time.UTC)
	channel := config.UpstreamConfig{
		Name: "empty", BaseURL: "https://example.com", ServiceType: "claude", Status: "suspended",
		DisabledAPIKeys:   []config.DisabledKeyInfo{{Key: "ready", Reason: "quota"}},
		DisabledKeyModels: []config.DisabledKeyModelInfo{{Key: "ready", Model: "old", RecoverAt: now.Format(time.RFC3339)}},
	}
	path := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(config.Config{Upstream: []config.UpstreamConfig{channel}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	cm, err := config.NewConfigManager(path, "")
	if err != nil {
		t.Fatal(err)
	}
	// 本用例控制写盘目标，关闭 watcher 避免把故障注入当成外部热重载。
	if err := cm.Close(); err != nil {
		t.Fatal(err)
	}
	manager := metrics.NewMetricsManager()
	defer manager.Stop()
	// 被拉黑期间该 Key 已熔断 open：定时恢复只应把 open 的 Key 转 half-open。
	for i := 0; i < 5; i++ {
		manager.RecordFailure(channel.BaseURL, "ready", "claude")
	}
	if got := manager.GetKeyCircuitState(channel.BaseURL, "ready", "claude"); got != metrics.CircuitStateOpen {
		t.Fatalf("precondition circuit state = %v, want open", got)
	}
	s := &ChannelScheduler{configManager: cm, messagesMetricsManager: manager}
	var outcomes []string
	cm.SetKeyOperationObserver(func(event config.KeyOperationEvent) {
		outcomes = append(outcomes, event.Outcome)
		if event.Outcome == "success" {
			data, err := os.ReadFile(path)
			var persisted config.Config
			if err != nil || json.Unmarshal(data, &persisted) != nil || len(persisted.Upstream) != 1 {
				t.Fatal("successful restore must have a readable configuration")
			}
			got := persisted.Upstream[0]
			if got.Status != "active" || !slices.Equal(got.APIKeys, []string{"ready"}) || len(got.DisabledKeyModels) != 0 {
				t.Errorf("first persisted recovery lacks activation, restored key or model cleanup: %+v", got)
			}
		}
		if got := manager.GetKeyCircuitState(channel.BaseURL, "ready", "claude"); got != metrics.CircuitStateOpen {
			t.Errorf("circuit state before recovery returned = %v", got)
		}
	})

	// 用目录阻止配置替换，验证失败和同一槽位重试，无需依赖用户权限。
	saved := path + ".original"
	if err := os.Rename(path, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if result, err := s.RunScheduledRecoveries(now); err == nil || len(result) != 0 {
		t.Fatalf("failed save returned %+v, %v", result, err)
	}
	old := cm.GetConfig().Upstream[0]
	if old.Status != "suspended" || len(old.APIKeys) != 0 || len(old.DisabledAPIKeys) != 1 || len(old.DisabledKeyModels) != 1 {
		t.Fatalf("failed save published partial recovery: %+v", old)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, path); err != nil {
		t.Fatal(err)
	}
	result, err := s.RunScheduledRecoveries(now)
	if err != nil || len(result) != 1 || !result[0].ActivatedChannel || !slices.Equal(result[0].RestoredKeys, []string{"ready"}) || len(result[0].RestoredKeyModels) != 1 {
		t.Fatalf("retry = %+v, %v", result, err)
	}
	if got := manager.GetKeyCircuitState(channel.BaseURL, "ready", "claude"); got != metrics.CircuitStateHalfOpen {
		t.Fatalf("committed key circuit state = %v", got)
	}
	if result, err := s.RunScheduledRecoveries(now); err != nil || len(result) != 0 || !slices.Equal(outcomes, []string{"failed", "success"}) {
		t.Fatalf("repeat = %+v, %v; observer outcomes = %v", result, err, outcomes)
	}
}

func TestScheduledRecoveryRespectsPausedAndDisabledChannels(t *testing.T) {
	paused := false
	for _, tc := range []struct {
		name, status             string
		keys                     []string
		saved                    *config.APIKeyConfig
		wantRestored, wantActive bool
	}{
		{"suspended with a key", "suspended", []string{"existing"}, nil, true, false},
		{"legacy zero-key suspension", "suspended", nil, nil, true, true},
		{"restored key retains its own pause", "suspended", nil, &config.APIKeyConfig{Enabled: &paused}, true, true},
		{"disabled channel", "disabled", nil, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := config.UpstreamConfig{Name: "channel", Status: tc.status, BaseURL: "https://example.com", ServiceType: "claude", APIKeys: tc.keys,
				DisabledAPIKeys: []config.DisabledKeyInfo{{Key: "ready", Reason: "quota", Config: tc.saved}, {Key: "invalid", Reason: "authentication_error"}}}
			s, done := createTestScheduler(t, config.Config{Upstream: []config.UpstreamConfig{ch}})
			defer done()
			results, err := s.RunScheduledRecoveries(time.Now())
			if err != nil || (len(results) == 1) != tc.wantRestored || (len(results) > 0 && results[0].ActivatedChannel != tc.wantActive) {
				t.Fatalf("recovery = %+v, %v", results, err)
			}
			got := s.configManager.GetConfig().Upstream[0]
			wantStatus := tc.status
			if tc.wantActive {
				wantStatus = "active"
			}
			if got.Status != wantStatus || slices.Contains(got.APIKeys, "ready") != tc.wantRestored || slices.Contains(got.APIKeys, "invalid") {
				t.Fatalf("unexpected channel after recovery: %+v", got)
			}
			if tc.saved != nil && got.IsAPIKeyEnabled("ready") {
				t.Fatal("restoring the channel cleared the key's manual pause")
			}
		})
	}
}

func TestNextScheduledRecoveryTimeUTC(t *testing.T) {
	tests := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{
			name: "before midnight slot",
			now:  time.Date(2026, 4, 19, 23, 59, 59, 0, time.UTC),
			want: time.Date(2026, 4, 20, 0, 0, 1, 0, time.UTC),
		},
		{
			name: "between midnight and eight",
			now:  time.Date(2026, 4, 20, 0, 0, 2, 0, time.UTC),
			want: time.Date(2026, 4, 20, 8, 0, 1, 0, time.UTC),
		},
		{
			name: "between eight and sixteen",
			now:  time.Date(2026, 4, 20, 8, 0, 2, 0, time.UTC),
			want: time.Date(2026, 4, 20, 16, 0, 1, 0, time.UTC),
		},
		{
			name: "after sixteen",
			now:  time.Date(2026, 4, 20, 16, 0, 2, 0, time.UTC),
			want: time.Date(2026, 4, 21, 0, 0, 1, 0, time.UTC),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NextScheduledRecoveryTimeUTC(tt.now); !got.Equal(tt.want) {
				t.Fatalf("NextScheduledRecoveryTimeUTC() = %s, want %s", got.Format(time.RFC3339), tt.want.Format(time.RFC3339))
			}
		})
	}
}

func TestLastScheduledRecoveryTimeUTC(t *testing.T) {
	tests := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{
			name: "at midnight slot",
			now:  time.Date(2026, 4, 20, 0, 0, 1, 0, time.UTC),
			want: time.Date(2026, 4, 20, 0, 0, 1, 0, time.UTC),
		},
		{
			name: "before first slot of day",
			now:  time.Date(2026, 4, 20, 0, 0, 0, 0, time.UTC),
			want: time.Date(2026, 4, 19, 16, 0, 1, 0, time.UTC),
		},
		{
			name: "after eight slot",
			now:  time.Date(2026, 4, 20, 8, 30, 0, 0, time.UTC),
			want: time.Date(2026, 4, 20, 8, 0, 1, 0, time.UTC),
		},
		{
			name: "after sixteen slot",
			now:  time.Date(2026, 4, 20, 23, 0, 0, 0, time.UTC),
			want: time.Date(2026, 4, 20, 16, 0, 1, 0, time.UTC),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LastScheduledRecoveryTimeUTC(tt.now); !got.Equal(tt.want) {
				t.Fatalf("LastScheduledRecoveryTimeUTC() = %s, want %s", got.Format(time.RFC3339), tt.want.Format(time.RFC3339))
			}
		})
	}
}

func TestMissedScheduledRecoveryTimeUTC(t *testing.T) {
	tests := []struct {
		name        string
		lastChecked time.Time
		now         time.Time
		want        time.Time
		wantOK      bool
	}{
		{
			name:        "no slot crossed",
			lastChecked: time.Date(2026, 4, 20, 7, 0, 0, 0, time.UTC),
			now:         time.Date(2026, 4, 20, 7, 59, 59, 0, time.UTC),
			wantOK:      false,
		},
		{
			name:        "crossed eight slot",
			lastChecked: time.Date(2026, 4, 20, 7, 59, 59, 0, time.UTC),
			now:         time.Date(2026, 4, 20, 8, 19, 0, 0, time.UTC),
			want:        time.Date(2026, 4, 20, 8, 0, 1, 0, time.UTC),
			wantOK:      true,
		},
		{
			name:        "crossed multiple slots returns latest one",
			lastChecked: time.Date(2026, 4, 20, 7, 59, 59, 0, time.UTC),
			now:         time.Date(2026, 4, 20, 16, 30, 0, 0, time.UTC),
			want:        time.Date(2026, 4, 20, 16, 0, 1, 0, time.UTC),
			wantOK:      true,
		},
		{
			name:        "now not after lastChecked",
			lastChecked: time.Date(2026, 4, 20, 8, 0, 2, 0, time.UTC),
			now:         time.Date(2026, 4, 20, 8, 0, 2, 0, time.UTC),
			wantOK:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := MissedScheduledRecoveryTimeUTC(tt.lastChecked, tt.now)
			if ok != tt.wantOK {
				t.Fatalf("MissedScheduledRecoveryTimeUTC() ok = %v, want %v", ok, tt.wantOK)
			}
			if tt.wantOK && !got.Equal(tt.want) {
				t.Fatalf("MissedScheduledRecoveryTimeUTC() = %s, want %s", got.Format(time.RFC3339), tt.want.Format(time.RFC3339))
			}
		})
	}
}

func TestRunScheduledRecoveries_UsesMissedSlotTimeSemantics(t *testing.T) {
	missedSlot := time.Date(2026, 4, 20, 8, 0, 1, 0, time.UTC)
	resumeAt := time.Date(2026, 4, 20, 9, 30, 0, 0, time.UTC)
	cfg := config.Config{
		Upstream: []config.UpstreamConfig{{
			Name:        "msg-channel",
			BaseURL:     "https://a.example.com",
			Status:      "suspended",
			APIKeys:     nil,
			ServiceType: "claude",
			DisabledAPIKeys: []config.DisabledKeyInfo{
				{Key: "sk-still-cooling", Reason: "insufficient_balance", DisabledAt: time.Date(2026, 4, 20, 7, 45, 0, 0, time.UTC).Format(time.RFC3339)},
				{Key: "sk-ready", Reason: "insufficient_balance", DisabledAt: time.Date(2026, 4, 20, 6, 30, 0, 0, time.UTC).Format(time.RFC3339)},
			},
		}},
	}

	scheduler, cleanup := createTestScheduler(t, cfg)
	defer cleanup()

	results, err := scheduler.RunScheduledRecoveries(missedSlot)
	if err != nil {
		t.Fatalf("RunScheduledRecoveries() error = %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("results len = %d, want 1", len(results))
	}
	if len(results[0].RestoredKeys) != 1 || results[0].RestoredKeys[0] != "sk-ready" {
		t.Fatalf("RestoredKeys at missed slot = %v, want [sk-ready]", results[0].RestoredKeys)
	}

	updatedAtSlot := scheduler.configManager.GetConfig()
	if len(updatedAtSlot.Upstream[0].DisabledAPIKeys) != 1 || updatedAtSlot.Upstream[0].DisabledAPIKeys[0].Key != "sk-still-cooling" {
		t.Fatalf("DisabledAPIKeys at missed slot = %+v, want only sk-still-cooling left", updatedAtSlot.Upstream[0].DisabledAPIKeys)
	}

	results, err = scheduler.RunScheduledRecoveries(resumeAt)
	if err != nil {
		t.Fatalf("RunScheduledRecoveries() at resume time error = %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("results len at resume time = %d, want 1", len(results))
	}
	if len(results[0].RestoredKeys) != 1 || results[0].RestoredKeys[0] != "sk-still-cooling" {
		t.Fatalf("RestoredKeys at resume time = %v, want [sk-still-cooling]", results[0].RestoredKeys)
	}
}

func TestRunScheduledRecoveries_UsesRecoverAtWhenPresent(t *testing.T) {
	now := time.Date(2026, 4, 20, 8, 0, 1, 0, time.UTC)
	cfg := config.Config{
		Upstream: []config.UpstreamConfig{{
			Name:        "msg-channel",
			BaseURL:     "https://a.example.com",
			Status:      "suspended",
			APIKeys:     nil,
			ServiceType: "claude",
			DisabledAPIKeys: []config.DisabledKeyInfo{
				{Key: "sk-ready", Reason: "insufficient_balance", DisabledAt: now.Add(-30 * time.Minute).Format(time.RFC3339), RecoverAt: now.Add(-time.Minute).Format(time.RFC3339)},
				{Key: "sk-wait", Reason: "insufficient_balance", DisabledAt: now.Add(-3 * time.Hour).Format(time.RFC3339), RecoverAt: now.Add(time.Hour).Format(time.RFC3339)},
			},
		}},
	}

	scheduler, cleanup := createTestScheduler(t, cfg)
	defer cleanup()

	results, err := scheduler.RunScheduledRecoveries(now)
	if err != nil {
		t.Fatalf("RunScheduledRecoveries() error = %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("results len = %d, want 1", len(results))
	}
	if len(results[0].RestoredKeys) != 1 || results[0].RestoredKeys[0] != "sk-ready" {
		t.Fatalf("RestoredKeys = %v, want [sk-ready]", results[0].RestoredKeys)
	}

	updated := scheduler.configManager.GetConfig()
	if len(updated.Upstream[0].DisabledAPIKeys) != 1 || updated.Upstream[0].DisabledAPIKeys[0].Key != "sk-wait" {
		t.Fatalf("DisabledAPIKeys = %+v, want only sk-wait left", updated.Upstream[0].DisabledAPIKeys)
	}
	if len(updated.Upstream[0].APIKeys) != 1 || updated.Upstream[0].APIKeys[0] != "sk-ready" {
		t.Fatalf("APIKeys = %v, want [sk-ready]", updated.Upstream[0].APIKeys)
	}
}
