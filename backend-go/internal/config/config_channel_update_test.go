package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestChannelUpdateAtomic(t *testing.T) {
	fixture, err := os.ReadFile("testdata/v2_9_37_config.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		protocol string
		update   func(*ConfigManager, int, UpstreamUpdate) (bool, error)
	}{
		{"messages", (*ConfigManager).UpdateUpstream},
		{"chat", (*ConfigManager).UpdateChatUpstream},
		{"responses", (*ConfigManager).UpdateResponsesUpstream},
		{"gemini", (*ConfigManager).UpdateGeminiUpstream},
		{"images", (*ConfigManager).UpdateImagesUpstream},
		{"vectors", (*ConfigManager).UpdateVectorsUpstream},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			deadline := time.Now().Add(time.Hour)
			// 从未补 UID 的旧配置开始，保留 JSON 快照无法还原的空切片和单调时钟。
			initial := func(t *testing.T) Config {
				t.Helper()
				var cfg Config
				if err := json.Unmarshal(fixture, &cfg); err != nil {
					t.Fatal(err)
				}
				cfg.CurrentUpstream = 1
				cfg.CurrentResponsesUpstream = 2
				channel := &UpstreamsForProtocol(cfg, tc.protocol)[0]
				channel.Status = "suspended"
				channel.HistoricalAPIKeys = []string{"historical", "spare"}[:1]
				channel.DefaultCapability.Sources = []string{}
				channel.PromotionUntil = &deadline
				return cfg
			}

			for _, failure := range []string{"validation", "write", "snapshot"} {
				t.Run(failure, func(t *testing.T) {
					path := filepath.Join(t.TempDir(), "config.json")
					if err := os.WriteFile(path, fixture, 0600); err != nil {
						t.Fatal(err)
					}
					cm := &ConfigManager{config: initial(t), configFile: path}
					want := initial(t)
					update := UpstreamUpdate{Name: strPtr("renamed"), APIKeys: []string{"replacement"}}
					switch failure {
					case "validation":
						negative := -1
						update.RateLimitMaxConcurrent = &negative
					case "write":
						// 父路径是普通文件，任何权限下都无法在其下创建配置。
						cm.configFile = filepath.Join(path, "child")
					case "snapshot":
						infinite := math.Inf(1)
						cm.config.CircuitBreaker = &CircuitBreakerConfig{FailureThreshold: &infinite}
						want.CircuitBreaker = cm.config.CircuitBreaker
					}
					history := UpstreamsForProtocol(cm.config, tc.protocol)[0].HistoricalAPIKeys
					reset, err := tc.update(cm, 0, update)
					if err == nil || reset {
						t.Fatalf("更新失败应返回错误且不重置指标: reset=%v err=%v", reset, err)
					}
					var pathErr *os.PathError
					var valueErr *json.UnsupportedValueError
					if failure == "validation" && !strings.Contains(err.Error(), "rateLimitMaxConcurrent") ||
						failure == "write" && !errors.As(err, &pathErr) ||
						failure == "snapshot" && !errors.As(err, &valueErr) {
						t.Fatalf("未命中预期失败路径 %s: %v", failure, err)
					}
					if !reflect.DeepEqual(cm.config, want) || cm.selfWriteSum != "" {
						t.Error("失败更新改变了已发布配置或写入摘要")
					}
					if history[:2][1] != "spare" {
						t.Error("失败更新覆盖了原历史 Key 切片的备用容量")
					}
					if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, fixture) {
						t.Fatalf("原配置文件发生变化: %v", err)
					}
					if failure == "write" {
						cm.configFile = path
						if reset, err := tc.update(cm, 0, update); err != nil || !reset {
							t.Fatalf("恢复写盘后重试换 Key: reset=%v err=%v", reset, err)
						}
					}
				})
			}

			t.Run("save_and_repeat", func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "config.json")
				cm := &ConfigManager{config: initial(t), configFile: path}
				// nil 与空 map 按 omitempty 得到相同 JSON，即使旧配置缺 UID 也不应保存。
				reset, err := tc.update(cm, 0, UpstreamUpdate{ReasoningMapping: map[string]string{}})
				if err != nil || reset {
					t.Fatalf("等价更新: reset=%v err=%v", reset, err)
				}
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("等价更新触发了写盘: %v", err)
				}
				old := UpstreamsForProtocol(cm.config, tc.protocol)[0]
				update := UpstreamUpdate{APIKeys: []string{"replacement"}, ExpectedSiteSnapshot: &old}
				reset, err = tc.update(cm, 0, update)
				if err != nil || !reset {
					t.Fatalf("首次换单 Key: reset=%v err=%v", reset, err)
				}
				channel := UpstreamsForProtocol(cm.config, tc.protocol)[0]
				if channel.Status != "active" || !slices.Equal(channel.APIKeys, update.APIKeys) ||
					!slices.Equal(channel.HistoricalAPIKeys, []string{"historical", old.APIKeys[0]}) {
					t.Fatal("成功换 Key 后的状态、现用 Key 或历史 Key 不符合预期")
				}
				if channel.DefaultCapability.Sources == nil || channel.PromotionUntil == nil || *channel.PromotionUntil != deadline {
					t.Error("成功更新丢失了未修改字段的内存表示")
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var saved Config
				if err := json.Unmarshal(data, &saved); err != nil {
					t.Fatal(err)
				}
				for _, protocol := range []string{"messages", "chat", "responses", "gemini", "images", "vectors"} {
					uid := UpstreamsForProtocol(cm.config, protocol)[0].ChannelUID
					if uid == "" || UpstreamsForProtocol(saved, protocol)[0].ChannelUID != uid {
						t.Errorf("%s 的旧渠道 UID 未同步保存", protocol)
					}
				}
				if stored := UpstreamsForProtocol(saved, tc.protocol)[0]; !slices.Equal(stored.APIKeys, channel.APIKeys) ||
					stored.Status != channel.Status || !slices.Equal(stored.HistoricalAPIKeys, channel.HistoricalAPIKeys) ||
					saved.CurrentUpstream != 0 || saved.CurrentResponsesUpstream != 0 {
					t.Error("写盘结果不符合换 Key 或旧索引清理合同")
				}
				// 写盘后旧快照应冲突，去掉快照重试同一换 Key 请求则应跳过保存。
				reset, err = tc.update(cm, 0, update)
				if err == nil || reset {
					t.Fatalf("过期渠道快照: reset=%v err=%v", reset, err)
				}
				update.ExpectedSiteSnapshot = nil
				cm.configFile = filepath.Join(path, "child")
				reset, err = tc.update(cm, 0, update)
				if err != nil || reset {
					t.Fatalf("重复换 Key: reset=%v err=%v", reset, err)
				}
			})
		})
	}
}
