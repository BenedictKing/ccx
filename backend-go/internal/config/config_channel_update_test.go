package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/utils"
)

type channelUpdateEntry struct {
	protocol string
	update   func(*ConfigManager, int, UpstreamUpdate, ...string) (bool, error)
	prefix   string
}

func allChannelUpdateEntries() []channelUpdateEntry {
	return []channelUpdateEntry{
		{"messages", (*ConfigManager).UpdateUpstream, "[Config-Upstream] 渠道"},
		{"chat", (*ConfigManager).UpdateChatUpstream, "[Config-Upstream] Chat 渠道"},
		{"responses", (*ConfigManager).UpdateResponsesUpstream, "[Config-Upstream] Responses 渠道"},
		{"gemini", (*ConfigManager).UpdateGeminiUpstream, "[Config-Upstream] Gemini 渠道"},
		{"images", (*ConfigManager).UpdateImagesUpstream, "[Config-Upstream] Images 渠道"},
		{"vectors", (*ConfigManager).UpdateVectorsUpstream, "[Config-Upstream] Vectors 渠道"},
	}
}

func newChannelUpdateManager(t *testing.T, kind string, upstream UpstreamConfig) *ConfigManager {
	t.Helper()
	cfg := Config{}
	switch kind {
	case "messages":
		cfg.Upstream = []UpstreamConfig{upstream}
	case "chat":
		cfg.ChatUpstream = []UpstreamConfig{upstream}
	case "responses":
		cfg.ResponsesUpstream = []UpstreamConfig{upstream}
	case "gemini":
		cfg.GeminiUpstream = []UpstreamConfig{upstream}
	case "images":
		cfg.ImagesUpstream = []UpstreamConfig{upstream}
	case "vectors":
		cfg.VectorsUpstream = []UpstreamConfig{upstream}
	default:
		t.Fatalf("unknown protocol %q", kind)
	}
	return &ConfigManager{
		config:     cfg,
		configFile: filepath.Join(t.TempDir(), "config.json"),
	}
}

func channelForUpdateKind(cfg Config, kind string) UpstreamConfig {
	return UpstreamsForProtocol(cfg, kind)[0]
}

// 只捕获本次更新的渠道日志。恢复输出后再读取缓冲区，避免后台日志并发写入。
func (entry channelUpdateEntry) updateWithLogs(cm *ConfigManager, update UpstreamUpdate) (bool, error, []string) {
	var buf bytes.Buffer
	reset, err := func() (bool, error) {
		writer := log.Writer()
		log.SetOutput(&buf)
		defer log.SetOutput(writer)
		return entry.update(cm, 0, update)
	}()
	var lines []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if start := strings.Index(line, "[Config-Upstream]"); start >= 0 {
			lines = append(lines, line[start:])
		}
	}
	return reset, err, lines
}

func TestChannelUpdateKeyMigrationContract(t *testing.T) {
	const removedKey = "old-secret-001"
	const restoredKey = "new-secret-002"
	for _, entry := range allChannelUpdateEntries() {
		t.Run(entry.protocol, func(t *testing.T) {
			cm := newChannelUpdateManager(t, entry.protocol, UpstreamConfig{
				Name:              "contract-" + entry.protocol,
				BaseURL:           "https://example.com",
				APIKeys:           []string{removedKey, removedKey, "active-b", "legacy"},
				HistoricalAPIKeys: []string{"legacy", restoredKey, "legacy", restoredKey},
			})

			reset, err, logs := entry.updateWithLogs(cm, UpstreamUpdate{
				APIKeys: []string{"replacement", restoredKey, "active-b", "replacement"},
			})
			if err != nil || reset {
				t.Fatalf("批量 Key 更新: reset=%v err=%v", reset, err)
			}
			got := channelForUpdateKind(cm.GetConfig(), entry.protocol)
			if !slices.Equal(got.APIKeys, []string{"replacement", restoredKey, "active-b"}) {
				t.Fatalf("APIKeys = %v", got.APIKeys)
			}
			if !slices.Equal(got.HistoricalAPIKeys, []string{"legacy", "legacy", removedKey}) {
				t.Fatalf("HistoricalAPIKeys = %v", got.HistoricalAPIKeys)
			}
			prefix := entry.prefix + " [0] contract-" + entry.protocol
			moved := prefix + ": Key old-se***001 已移入历史列表"
			restored := prefix + ": Key new-se***002 已从历史列表恢复"
			want := []string{moved, restored, restored}
			if len(logs) != len(want)+1 || !slices.Equal(logs[:len(want)], want) ||
				!strings.HasPrefix(logs[len(want)], "[Config-Upstream] 已更新") {
				t.Fatalf("Key 迁移与保存日志顺序不符: %q", logs)
			}

			// nil 不触发迁移，空切片则按现有 Update 语义移入全部现用 Key。
			before := got
			reset, err = entry.update(cm, 0, UpstreamUpdate{})
			if err != nil || reset {
				t.Fatalf("nil APIKeys 更新: reset=%v err=%v", reset, err)
			}
			if got = channelForUpdateKind(cm.GetConfig(), entry.protocol); !reflect.DeepEqual(got, before) {
				t.Fatalf("nil APIKeys 改变了配置: got=%+v before=%+v", got, before)
			}
			reset, err = entry.update(cm, 0, UpstreamUpdate{APIKeys: []string{}})
			if err != nil || reset {
				t.Fatalf("空 APIKeys 更新: reset=%v err=%v", reset, err)
			}
			got = channelForUpdateKind(cm.GetConfig(), entry.protocol)
			if got.APIKeys == nil || len(got.APIKeys) != 0 ||
				!slices.Equal(got.HistoricalAPIKeys, []string{"legacy", "legacy", removedKey, "replacement", restoredKey, "active-b"}) {
				t.Fatalf("空 APIKeys 迁移结果 = active:%v historical:%v", got.APIKeys, got.HistoricalAPIKeys)
			}
		})
	}
}

func TestChannelUpdateKeyConfigReplay(t *testing.T) {
	update := UpstreamUpdate{
		APIKeys: []string{"live-b", "live-a", "live-b"},
		APIKeyConfigs: []APIKeyConfig{
			{Key: " retired-z ", Weight: 5},
			{Key: " live-a", Weight: 7},
			{Key: "retired-a", Name: "kept"},
			{Key: "  ", Name: "ignored"},
			{Key: "retired-m", RateLimitRPM: 10},
			{Key: "retired-z", Name: " last ", QuotaGroup: " group "},
			{Key: "live-a ", RateLimitRPM: 30},
		},
	}
	want := []APIKeyConfig{
		{Key: "live-b"}, {Key: "live-a", RateLimitRPM: 30},
		{Key: "retired-z", Name: "last", QuotaGroup: "group"},
		{Key: "retired-a", Name: "kept"}, {Key: "retired-m", RateLimitRPM: 10},
	}
	for _, entry := range allChannelUpdateEntries() {
		t.Run(entry.protocol, func(t *testing.T) {
			cm := newChannelUpdateManager(t, entry.protocol, UpstreamConfig{Name: "replay", APIKeys: []string{"live-a"}})
			readFile := func(path string) []byte {
				t.Helper()
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			if err := cm.SaveConfig(); err != nil {
				t.Fatal(err)
			}
			original := readFile(cm.configFile)
			if reset, err := entry.update(cm, 0, update); err != nil || reset {
				t.Fatalf("首次更新: reset=%v err=%v", reset, err)
			}
			saved := readFile(cm.configFile)
			var stored Config
			if err := json.Unmarshal(saved, &stored); err != nil {
				t.Fatal(err)
			}
			if got := channelForUpdateKind(stored, entry.protocol).APIKeyConfigs; !reflect.DeepEqual(got, want) {
				t.Errorf("保存的 Key 配置 = %+v，期望 %+v", got, want)
			}

			// 即使误写入相同字节，也能通过固定修改时间检测到。
			stamp := time.Unix(1000000000, 0)
			if err := os.Chtimes(cm.configFile, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			for _, replay := range []UpstreamUpdate{update, {APIKeys: update.APIKeys}, {APIKeyConfigs: update.APIKeyConfigs}} {
				if reset, err := entry.update(cm, 0, replay); err != nil || reset {
					t.Fatalf("重放更新: reset=%v err=%v", reset, err)
				}
			}
			info, err := os.Stat(cm.configFile)
			if err != nil {
				t.Fatal(err)
			}
			if !info.ModTime().Equal(stamp) || !bytes.Equal(readFile(cm.configFile), saved) {
				t.Error("等价重放重新写入了配置文件")
			}
			if got := channelForUpdateKind(cm.GetConfig(), entry.protocol).APIKeyConfigs; !reflect.DeepEqual(got, want) {
				t.Errorf("重放后的 Key 配置 = %+v，期望 %+v", got, want)
			}
			dir := filepath.Join(filepath.Dir(cm.configFile), "backups")
			backups, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(backups) != 1 || !bytes.Equal(readFile(filepath.Join(dir, backups[0].Name())), original) {
				t.Errorf("应仅保留首次更新前的配置备份，实际备份数 %d", len(backups))
			}
		})
	}
}

func TestChannelUpdateSingleKeyResetContract(t *testing.T) {
	for _, entry := range allChannelUpdateEntries() {
		for _, tc := range []struct {
			name, initialStatus string
			old, next           []string
			status              *string
			wantReset           bool
			wantStatus          string
		}{
			{"replace", "suspended", []string{"old"}, []string{"new"}, nil, true, "active"},
			{"already_active", "active", []string{"old"}, []string{"new"}, nil, true, "active"},
			{"explicit_status", "suspended", []string{"old"}, []string{"new"}, strPtr("suspended"), true, "suspended"},
			{"same", "suspended", []string{"old"}, []string{"old"}, nil, false, "suspended"},
			{"duplicate_old", "suspended", []string{"old", "old"}, []string{"new"}, nil, false, "suspended"},
			{"duplicate_new", "suspended", []string{"old"}, []string{"new", "new"}, nil, false, "suspended"},
		} {
			t.Run(entry.protocol+"/"+tc.name, func(t *testing.T) {
				cm := newChannelUpdateManager(t, entry.protocol, UpstreamConfig{Name: "reset", APIKeys: tc.old, Status: tc.initialStatus})
				reset, err, logs := entry.updateWithLogs(cm, UpstreamUpdate{APIKeys: tc.next, Status: tc.status})
				got := channelForUpdateKind(cm.GetConfig(), entry.protocol)
				if err != nil || reset != tc.wantReset || got.Status != tc.wantStatus || !slices.Equal(got.APIKeys, tc.next[:1]) {
					t.Fatalf("单 Key 更新: reset=%v status=%s keys=%v err=%v", reset, got.Status, got.APIKeys, err)
				}
				wantActivation := tc.initialStatus == "suspended" && tc.wantReset
				if slices.Contains(logs, entry.prefix+" [0] reset 已从暂停状态自动激活（单 key 更换）") != wantActivation {
					t.Fatalf("单 Key 激活日志: %q", logs)
				}
			})
		}
	}
}

func TestChannelUpdateTimeoutAndRateLimitContract(t *testing.T) {
	for _, entry := range allChannelUpdateEntries() {
		t.Run(entry.protocol, func(t *testing.T) {
			cm := newChannelUpdateManager(t, entry.protocol, UpstreamConfig{
				Name: "limits-" + entry.protocol,

				BaseURL: "https://example.com",
				APIKeys: []string{"key"},
			})
			request, response, first, inactivity, idle := 2000, 3000, 5000, 1000, 30000
			rpm, window, burst, concurrent := 60, 120, 10, 3
			auto := true
			valid := UpstreamUpdate{
				RequestTimeoutMs: &request, ResponseHeaderTimeoutMs: &response,
				StreamFirstContentTimeoutMs: &first, StreamInactivityTimeoutMs: &inactivity,
				StreamToolCallIdleTimeoutMs: &idle, RateLimitRPM: &rpm,
				RateLimitWindowMinutes: &window, RateLimitBurst: &burst,
				RateLimitMaxConcurrent: &concurrent, RateLimitAutoFromHeaders: &auto,
			}
			if reset, err := entry.update(cm, 0, valid); err != nil || reset {
				t.Fatalf("有效超时/限速更新: reset=%v err=%v", reset, err)
			}
			got := channelForUpdateKind(cm.GetConfig(), entry.protocol)
			if got.RequestTimeoutMs != request || got.ResponseHeaderTimeoutMs != response ||
				got.StreamFirstContentTimeoutMs != first || got.StreamInactivityTimeoutMs != inactivity ||
				got.StreamToolCallIdleTimeoutMs != idle || got.RateLimitRPM != rpm ||
				got.RateLimitWindowMinutes != window || got.RateLimitBurst != burst ||
				got.RateLimitMaxConcurrent != concurrent || got.RateLimitAutoFromHeaders == nil ||
				!*got.RateLimitAutoFromHeaders {
				t.Fatalf("超时/限速字段未完整更新: %+v", got)
			}

			// 同时传入两个相邻的非法字段，首个错误能锁定整条校验链的顺序。
			invalid := -1
			for _, tc := range []struct {
				firstError string
				update     UpstreamUpdate
			}{
				{"请求超时时间", UpstreamUpdate{RequestTimeoutMs: &invalid, ResponseHeaderTimeoutMs: &invalid}},
				{"响应头等待超时", UpstreamUpdate{ResponseHeaderTimeoutMs: &invalid, StreamFirstContentTimeoutMs: &invalid}},
				{"流式首字等待超时", UpstreamUpdate{StreamFirstContentTimeoutMs: &invalid, StreamInactivityTimeoutMs: &invalid}},
				{"流式断流超时", UpstreamUpdate{StreamInactivityTimeoutMs: &invalid, StreamToolCallIdleTimeoutMs: &invalid}},
				{"工具调用空闲超时", UpstreamUpdate{StreamToolCallIdleTimeoutMs: &invalid, RateLimitRPM: &invalid}},
				{"rateLimitRpm 不能为负数", UpstreamUpdate{RateLimitRPM: &invalid, RateLimitWindowMinutes: &invalid}},
				{"rateLimitWindowMinutes 不能为负数", UpstreamUpdate{RateLimitWindowMinutes: &invalid, RateLimitBurst: &invalid}},
				{"rateLimitBurst 不能为负数", UpstreamUpdate{RateLimitBurst: &invalid, RateLimitMaxConcurrent: &invalid}},
				{"rateLimitMaxConcurrent 不能为负数", UpstreamUpdate{RateLimitMaxConcurrent: &invalid}},
			} {
				reset, err := entry.update(cm, 0, tc.update)
				if reset || err == nil || !strings.HasPrefix(err.Error(), tc.firstError) {
					t.Fatalf("预期首个错误为 %q: reset=%v err=%v", tc.firstError, reset, err)
				}
			}
			zero := 0
			falseValue := false
			if reset, err := entry.update(cm, 0, UpstreamUpdate{
				RequestTimeoutMs: &zero, ResponseHeaderTimeoutMs: &zero,
				StreamFirstContentTimeoutMs: &zero, StreamInactivityTimeoutMs: &zero,
				StreamToolCallIdleTimeoutMs: &zero, RateLimitRPM: &zero,
				RateLimitWindowMinutes: &zero, RateLimitBurst: &zero,
				RateLimitMaxConcurrent: &zero, RateLimitAutoFromHeaders: &falseValue,
			}); err != nil || reset {
				t.Fatalf("清零超时/限速字段: reset=%v err=%v", reset, err)
			}
			got = channelForUpdateKind(cm.GetConfig(), entry.protocol)
			if got.RequestTimeoutMs != 0 || got.ResponseHeaderTimeoutMs != 0 ||
				got.StreamFirstContentTimeoutMs != 0 || got.StreamInactivityTimeoutMs != 0 ||
				got.StreamToolCallIdleTimeoutMs != 0 || got.RateLimitRPM != 0 ||
				got.RateLimitWindowMinutes != 0 || got.RateLimitBurst != 0 ||
				got.RateLimitMaxConcurrent != 0 || got.RateLimitAutoFromHeaders == nil ||
				*got.RateLimitAutoFromHeaders {
				t.Fatalf("清零后的超时/限速字段: %+v", got)
			}
		})
	}
}

func TestChannelUpdateAtomic(t *testing.T) {
	fixture, err := os.ReadFile("testdata/v2_9_37_config.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range allChannelUpdateEntries() {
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
					update := UpstreamUpdate{Name: strPtr("renamed"), APIKeys: []string{"historical"}}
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
					channel := UpstreamsForProtocol(cm.config, tc.protocol)[0]
					history := channel.HistoricalAPIKeys
					reset, err, logs := tc.updateWithLogs(cm, update)
					// 基线在校验和保存前记录候选配置的迁移；失败时没有更新成功日志。
					prefix := tc.prefix + " [0] renamed"
					wantLogs := []string{
						prefix + ": Key " + utils.MaskAPIKey(channel.APIKeys[0]) + " 已移入历史列表",
						prefix + ": Key his***cal 已从历史列表恢复",
						prefix + " 已从暂停状态自动激活（单 key 更换）",
					}
					if !slices.Equal(logs, wantLogs) {
						t.Fatalf("失败更新的日志顺序或内容改变: %q", logs)
					}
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

// TestChannelUpdateAPIKeysMergeKeepsDisabled 覆盖编辑表单 Key 列表的三方合并：
// 打开时基线 vs 提交值 vs 当前值，编辑期间被拉黑的 Key 不得因保存旧快照而重新参与调度。
func TestChannelUpdateAPIKeysMergeKeepsDisabled(t *testing.T) {
	disabled := func(keys ...string) []DisabledKeyInfo {
		var out []DisabledKeyInfo
		for _, key := range keys {
			out = append(out, DisabledKeyInfo{Key: key, Reason: "insufficient_balance"})
		}
		return out
	}
	disabledKeys := func(items []DisabledKeyInfo) []string {
		var out []string
		for _, dk := range items {
			out = append(out, dk.Key)
		}
		return out
	}
	for _, tc := range []struct {
		name         string
		active       []string
		disabled     []DisabledKeyInfo
		base         []string
		submitted    []string
		wantActive   []string
		wantDisabled []string
	}{
		{
			name:   "编辑期间被拉黑的 Key 留在禁用列表",
			active: []string{"a", "c"}, disabled: disabled("b"),
			base: []string{"a", "b", "c"}, submitted: []string{"a", "b", "c"},
			wantActive: []string{"a", "c"}, wantDisabled: []string{"b"},
		},
		{
			name:   "用户新增和删除 Key，其余沿用当前状态",
			active: []string{"a", "c"}, disabled: disabled("b"),
			base: []string{"a", "b", "c"}, submitted: []string{"b", "c", "new"},
			wantActive: []string{"c", "new"}, wantDisabled: []string{"b"},
		},
		{
			name:   "编辑期间恢复到可用列表的 Key 保留",
			active: []string{"a", "recovered"}, disabled: nil,
			base: []string{"a"}, submitted: []string{"a"},
			wantActive: []string{"a", "recovered"},
		},
		{
			name:   "用户显式添加禁用中的 Key 视为恢复",
			active: []string{"a"}, disabled: disabled("old"),
			base: []string{"a"}, submitted: []string{"a", "old"},
			wantActive: []string{"a", "old"},
		},
		{
			name:   "不带基线的整表提交沿用旧行为，提交的禁用 Key 视为显式恢复",
			active: []string{"a", "c"}, disabled: disabled("b"),
			submitted:  []string{"a", "b", "c", "new"},
			wantActive: []string{"a", "b", "c", "new"},
		},
		{
			name:       "不带基线的整表提交仍按提交值删除可用 Key",
			active:     []string{"a", "c"},
			submitted:  []string{"c"},
			wantActive: []string{"c"},
		},
	} {
		for _, entry := range allChannelUpdateEntries() {
			t.Run(entry.protocol+"/"+tc.name, func(t *testing.T) {
				cm := newChannelUpdateManager(t, entry.protocol, UpstreamConfig{
					Name: "merge", BaseURL: "https://example.com", Status: "active",
					APIKeys: slices.Clone(tc.active), DisabledAPIKeys: slices.Clone(tc.disabled),
				})
				if _, err := entry.update(cm, 0, UpstreamUpdate{APIKeys: tc.submitted, BaseAPIKeys: tc.base}); err != nil {
					t.Fatalf("更新失败: %v", err)
				}
				got := channelForUpdateKind(cm.GetConfig(), entry.protocol)
				if !slices.Equal(got.APIKeys, tc.wantActive) {
					t.Errorf("APIKeys = %v，期望 %v", got.APIKeys, tc.wantActive)
				}
				if gotDisabled := disabledKeys(got.DisabledAPIKeys); !slices.Equal(gotDisabled, tc.wantDisabled) {
					t.Errorf("DisabledAPIKeys = %v，期望 %v", gotDisabled, tc.wantDisabled)
				}
				for _, key := range got.APIKeys {
					if slices.Contains(disabledKeys(got.DisabledAPIKeys), key) {
						t.Errorf("Key %s 同时出现在可用和禁用列表", key)
					}
				}
			})
		}
	}
}
