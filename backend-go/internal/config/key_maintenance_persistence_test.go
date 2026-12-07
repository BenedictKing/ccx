package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/utils"
)

func TestKeyMaintenanceSaveFailureAndRetry(t *testing.T) {
	type result struct {
		group string
		count int
		keys  []string
	}
	type operation func(*ConfigManager, string) (result, error)
	one := func(f func(*ConfigManager, string) error) operation {
		return func(cm *ConfigManager, kind string) (result, error) { return result{}, f(cm, kind) }
	}
	cases := []struct {
		name     string
		run      operation
		want     result
		observed []string
		clear    []string
	}{
		{"pause", one(func(c *ConfigManager, k string) error { return c.SuspendKey(k, 0, "a") }), result{}, []string{"a"}, nil},
		{"resume", one(func(c *ConfigManager, k string) error { return c.ResumeKey(k, 0, "p") }), result{}, []string{"p"}, nil},
		{"blacklist", one(func(c *ConfigManager, k string) error { return c.BlacklistKey(k, 0, "a", "unauthorized", "body") }), result{}, []string{"a"}, nil},
		{"restore", one(func(c *ConfigManager, k string) error { return c.RestoreKey(k, 0, "d") }), result{}, []string{"d"}, []string{"d"}},
		// 渠道恢复只恢复余额类拉黑的 d；无原因拉黑的 e 与手动暂停的 p 保持不变。
		{"resume-channel", func(c *ConfigManager, k string) (result, error) {
			n, err := c.ResumeChannelKeys(k, 0)
			return result{count: n}, err
		}, result{count: 1}, []string{"d"}, []string{"d"}},
		{"restore-selected", func(c *ConfigManager, k string) (result, error) {
			keys, err := c.RestoreDisabledKeys(k, 0, []string{"d", "d"})
			return result{keys: keys}, err
		}, result{keys: []string{"d"}}, []string{"d"}, []string{"d"}},
		{"restrict-model", one(func(c *ConfigManager, k string) error {
			return c.DisableKeyModel(k, 0, "a", "new", "unavailable", "", "")
		}), result{}, nil, nil},
		{"refresh-model", one(func(c *ConfigManager, k string) error {
			return c.DisableKeyModel(k, 0, "a", "OLD", "unavailable", "", "")
		}), result{}, nil, nil},
		{"restore-model", one(func(c *ConfigManager, k string) error { return c.RestoreKeyModel(k, 0, "a", "OLD") }), result{}, nil, nil},
		{"expire-model", func(c *ConfigManager, k string) (result, error) {
			keys, err := c.RestoreExpiredKeyModels(k, 0, time.Now())
			return result{keys: keys}, err
		}, result{keys: []string{utils.MaskAPIKey("a") + "|old"}}, nil, nil},
		{"restrict-group", func(c *ConfigManager, k string) (result, error) {
			g, n, err := c.DisableGroupModel(k, 0, "a", "new")
			return result{group: g, count: n}, err
		}, result{group: "team", count: 2}, nil, nil},
		{"restore-group", func(c *ConfigManager, k string) (result, error) {
			g, n, err := c.RestoreGroupModel(k, 0, "", "team", "OLD")
			return result{group: g, count: n}, err
		}, result{group: "team", count: 2}, nil, nil},
	}
	for _, kind := range []string{"Messages", "Chat", "Responses", "Gemini", "Images", "Vectors"} {
		for _, tc := range cases {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "config.json")
				cm := &ConfigManager{configFile: path, failedKeysCache: make(map[string]*FailedKey), keyRecoveryTime: time.Hour}
				other := "Messages"
				if kind == other {
					other = "Chat"
				}
				*cm.getUpstreamSliceLocked(other) = []UpstreamConfig{{Name: "legacy-other"}}
				paused := false
				*cm.getUpstreamSliceLocked(kind) = []UpstreamConfig{{
					Name: "legacy-target", APIKeys: []string{"a", "p"},
					APIKeyConfigs:       []APIKeyConfig{{Key: "a", QuotaGroup: "team"}, {Key: "p", QuotaGroup: "team", Enabled: &paused}},
					DisabledAPIKeys:     []DisabledKeyInfo{{Key: "d", Reason: "insufficient_balance", Config: &APIKeyConfig{Name: "saved", QuotaGroup: "old-group"}}, {Key: "e"}},
					HistoricalAPIKeys:   []string{"d", "e"},
					DisabledKeyModels:   []DisabledKeyModelInfo{{Key: "a", Model: "old", RecoverAt: "2000-01-01T00:00:00Z"}},
					DisabledGroupModels: []DisabledGroupModelInfo{{QuotaGroup: "team", Model: "old"}},
				}}
				keys := []string{"a", "p", "d", "e"}
				for _, key := range keys {
					cm.MarkKeyAsFailed(key, kind)
					cm.MarkKeyAsFailed(key, other)
				}
				before := cm.GetConfig()
				original, err := json.Marshal(before)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, original, 0600); err != nil {
					t.Fatal(err)
				}
				var events []KeyOperationEvent
				cm.SetKeyOperationObserver(func(e KeyOperationEvent) { events = append(events, e) })
				checkEvents := func(outcome string, current Config) {
					t.Helper()
					if len(events) != len(tc.observed) {
						t.Fatalf("events = %v, want %d", events, len(tc.observed))
					}
					prior := UpstreamsForProtocol(before, strings.ToLower(kind))[0]
					after := UpstreamsForProtocol(current, strings.ToLower(kind))[0]
					for _, key := range tc.observed {
						i := slices.IndexFunc(events, func(e KeyOperationEvent) bool { return e.KeyID == utils.APIKeyID(key) })
						if i < 0 {
							t.Fatalf("missing event for %s", key)
						}
						e := events[i]
						if e.Outcome != outcome || e.From != KeyState(&prior, key) || e.To != KeyState(&after, key) || e.ChannelUID != after.ChannelUID || e.APIType != strings.ToLower(kind) {
							t.Errorf("unexpected event: %+v", e)
						}
					}
				}
				// 配置目标为目录，强制真实写盘失败；重试时只恢复可写路径。
				cm.configFile = t.TempDir()
				got, err := tc.run(cm, kind)
				var pathErr *os.PathError
				if !errors.As(err, &pathErr) {
					t.Fatalf("expected write failure, got %v", err)
				}
				if !reflect.DeepEqual(got, result{}) {
					t.Errorf("failure result = %+v", got)
				}
				if !reflect.DeepEqual(cm.GetConfig(), before) {
					t.Error("failed save changed published config")
				}
				for _, key := range keys {
					if !cm.IsKeyFailed(key, kind) {
						t.Errorf("failed save cleared cooldown for %s", key)
					}
				}
				checkEvents("failed", before)
				if data, err := os.ReadFile(path); err != nil || string(data) != string(original) {
					t.Fatal("original configuration file changed during failed save")
				}
				events = nil
				cm.configFile = path
				got, err = tc.run(cm, kind)
				if err != nil || !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("retry = %+v, %v, want %+v", got, err, tc.want)
				}
				after := cm.GetConfig()
				checkEvents("success", after)
				for _, key := range keys {
					if cm.IsKeyFailed(key, kind) == slices.Contains(tc.clear, key) || !cm.IsKeyFailed(key, other) {
						t.Errorf("incorrect cooldown after retry for %s", key)
					}
				}
				channel := UpstreamsForProtocol(after, strings.ToLower(kind))[0]
				if channel.ChannelUID == "" || UpstreamsForProtocol(after, strings.ToLower(other))[0].ChannelUID == "" {
					t.Fatal("successful save missed legacy UID migration")
				}
				if slices.Contains(tc.clear, "d") && !slices.ContainsFunc(channel.APIKeyConfigs, func(c APIKeyConfig) bool { return c.Key == "d" && c.QuotaGroup == "old-group" && c.Name == "saved" }) {
					t.Error("lost saved key config")
				}
				data, err := os.ReadFile(cm.configFile)
				if err != nil {
					t.Fatal(err)
				}
				var saved Config
				if err := json.Unmarshal(data, &saved); err != nil {
					t.Fatal(err)
				}
				want, err := json.Marshal(after)
				if err != nil {
					t.Fatal(err)
				}
				actual, err := json.Marshal(saved)
				if err != nil || string(actual) != string(want) {
					t.Fatal("disk and published config differ")
				}
			})
		}
	}
}
