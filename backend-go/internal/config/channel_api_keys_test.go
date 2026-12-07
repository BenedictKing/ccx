package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type manualKeyMethod func(*ConfigManager, int, string, ...string) error

var manualKeyEntries = []struct {
	apiType                  string
	add, remove, top, bottom manualKeyMethod
}{
	{"Messages", (*ConfigManager).AddAPIKey, (*ConfigManager).RemoveAPIKey, (*ConfigManager).MoveAPIKeyToTop, (*ConfigManager).MoveAPIKeyToBottom},
	{"Chat", (*ConfigManager).AddChatAPIKey, (*ConfigManager).RemoveChatAPIKey, (*ConfigManager).MoveChatAPIKeyToTop, (*ConfigManager).MoveChatAPIKeyToBottom},
	{"Responses", (*ConfigManager).AddResponsesAPIKey, (*ConfigManager).RemoveResponsesAPIKey, (*ConfigManager).MoveResponsesAPIKeyToTop, (*ConfigManager).MoveResponsesAPIKeyToBottom},
	{"Gemini", (*ConfigManager).AddGeminiAPIKey, (*ConfigManager).RemoveGeminiAPIKey, (*ConfigManager).MoveGeminiAPIKeyToTop, (*ConfigManager).MoveGeminiAPIKeyToBottom},
	{"Images", (*ConfigManager).AddImagesAPIKey, (*ConfigManager).RemoveImagesAPIKey, (*ConfigManager).MoveImagesAPIKeyToTop, (*ConfigManager).MoveImagesAPIKeyToBottom},
	{"Vectors", (*ConfigManager).AddVectorsAPIKey, (*ConfigManager).RemoveVectorsAPIKey, (*ConfigManager).MoveVectorsAPIKeyToTop, (*ConfigManager).MoveVectorsAPIKeyToBottom},
}

func TestManualAPIKeyWriteFailureAndRetry(t *testing.T) {
	active := []string{"a", "b", "a", "c"}
	history := []string{"restore", "history", "restore"}
	disabled := []DisabledKeyInfo{
		{Key: "restore"}, {Key: "blocked", Reason: "first"}, {Key: "b"}, {Key: "other"},
		{Key: "restore"}, {Key: "blocked", Reason: "last"},
	}
	for _, e := range manualKeyEntries {
		for _, tc := range []struct {
			name, key                   string
			run                         manualKeyMethod
			wantKeys, wantHistory       []string
			wantDisabled                []DisabledKeyInfo
			removeLimits, clearCooldown bool
		}{
			{"add-back", "restore", e.add, []string{"a", "b", "a", "c", "restore"}, []string{"history"}, []DisabledKeyInfo{disabled[1], disabled[2], disabled[3], disabled[5]}, true, false},
			{"remove-active", "a", e.remove, []string{"b", "a", "c"}, []string{"restore", "history", "restore", "a"}, disabled, false, false},
			{"remove-disabled", "blocked", e.remove, active, []string{"restore", "history", "restore", "blocked"}, []DisabledKeyInfo{disabled[0], disabled[2], disabled[3], disabled[4], disabled[5]}, true, true},
			{"remove-in-both", "b", e.remove, []string{"a", "a", "c"}, []string{"restore", "history", "restore", "b"}, []DisabledKeyInfo{disabled[0], disabled[1], disabled[3], disabled[4], disabled[5]}, true, true},
			{"remove-already-historical", "restore", e.remove, active, history, []DisabledKeyInfo{disabled[1], disabled[2], disabled[3], disabled[4], disabled[5]}, true, true},
			{"move-top", "b", e.top, []string{"b", "a", "a", "c"}, history, disabled, false, false},
			{"move-bottom", "a", e.bottom, []string{"b", "a", "c", "a"}, history, disabled, false, false},
		} {
			t.Run(e.apiType+"/"+tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "config.json")
				cm := &ConfigManager{configFile: path, selfWriteSum: "old", failedKeysCache: map[string]*FailedKey{}}
				for _, entry := range manualKeyEntries {
					list := cm.getUpstreamSliceLocked(entry.apiType)
					*list = []UpstreamConfig{{Name: entry.apiType}, {Name: "legacy-" + entry.apiType}}
					cm.failedKeysCache[failedKeyCacheKey(entry.apiType, tc.key)] = &FailedKey{FailureCount: 3}
				}
				source := &(*cm.getUpstreamSliceLocked(e.apiType))[1]
				source.APIKeys = append(slices.Clone(active), "spare-a")[:len(active)]
				source.HistoricalAPIKeys = append(slices.Clone(history), "spare-h")[:len(history)]
				source.DisabledAPIKeys = slices.Clone(disabled)
				source.DisabledKeyModels = []DisabledKeyModelInfo{{Key: tc.key, Model: "m1"}, {Key: "other", Model: "m2"}}
				source.DisabledGroupModels = []DisabledGroupModelInfo{{Key: tc.key, Model: "m1"}, {QuotaGroup: "group", Key: tc.key, Model: "m1"}}
				source.APIKeyConfigs = []APIKeyConfig{{Key: tc.key, QuotaGroup: "kept"}}
				source.Status = "suspended"
				cm.failedKeysCache[failedKeyCacheKey(e.apiType, "unrelated")] = &FailedKey{}
				old := cm.GetConfig()
				oldCache := maps.Clone(cm.failedKeysCache)
				oldBytes, err := json.Marshal(old)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, oldBytes, 0600); err != nil {
					t.Fatal(err)
				}

				// 普通文件不能作为父目录。用真实写入错误验证原快照及备用容量未被改写。
				cm.configFile = filepath.Join(path, "child")
				var pathErr *os.PathError
				if err := tc.run(cm, 1, tc.key); !errors.As(err, &pathErr) {
					t.Fatalf("保存错误 = %v", err)
				}
				if !reflect.DeepEqual(cm.config, old) || cm.selfWriteSum != "old" || !maps.Equal(cm.failedKeysCache, oldCache) {
					t.Fatal("保存失败修改了已发布配置、写入摘要或冷却缓存")
				}
				if source.APIKeys[:len(active)+1][len(active)] != "spare-a" || source.HistoricalAPIKeys[:len(history)+1][len(history)] != "spare-h" {
					t.Fatal("修改了原切片的备用容量")
				}
				if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, oldBytes) {
					t.Fatalf("原配置文件变化: %v", err)
				}

				cm.configFile = path
				if err := tc.run(cm, 1, tc.key); err != nil {
					t.Fatalf("重试: %v", err)
				}
				if tc.clearCooldown {
					delete(oldCache, failedKeyCacheKey(e.apiType, tc.key))
				}
				if !maps.Equal(cm.failedKeysCache, oldCache) {
					t.Fatal("重试后的协议冷却清理不符")
				}

				want := &UpstreamsForProtocol(old, strings.ToLower(e.apiType))[1]
				want.APIKeys, want.HistoricalAPIKeys, want.DisabledAPIKeys = tc.wantKeys, tc.wantHistory, tc.wantDisabled
				if tc.removeLimits {
					want.DisabledKeyModels = want.DisabledKeyModels[1:]
					want.DisabledGroupModels = want.DisabledGroupModels[1:]
				}
				for _, entry := range manualKeyEntries {
					protocol := strings.ToLower(entry.apiType)
					channels := UpstreamsForProtocol(old, protocol)
					for i, ch := range UpstreamsForProtocol(cm.config, protocol) {
						if ch.ChannelUID == "" {
							t.Fatalf("重试未补齐 %s[%d] 的旧 UID", protocol, i)
						}
						channels[i].ChannelUID = ch.ChannelUID
					}
				}
				if !reflect.DeepEqual(cm.config, old) {
					t.Fatal("重试后的完整配置与预期不符")
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				expected, err := json.MarshalIndent(old, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256(data)
				if !bytes.Equal(expected, data) || cm.selfWriteSum != string(sum[:]) {
					t.Fatal("持久配置或自身写入摘要与内存不符")
				}
			})
		}
	}
}

func TestManualAPIKeyErrorsAndNoOp(t *testing.T) {
	for _, e := range manualKeyEntries {
		t.Run(e.apiType, func(t *testing.T) {
			cm := newChannelUpdateManager(t, strings.ToLower(e.apiType), UpstreamConfig{APIKeys: []string{"first", "last"}})
			cm.configFile = filepath.Join(cm.configFile, "missing-dir", "config.json")
			old := cm.GetConfig()
			for _, run := range []manualKeyMethod{e.add, e.remove, e.top, e.bottom} {
				for _, index := range []int{-1, 1} {
					if err := run(cm, index, "absent"); err == nil || err.Error() != fmt.Sprintf("无效的上游索引: %d", index) {
						t.Fatalf("索引错误 = %v", err)
					}
				}
			}
			if err := e.add(cm, 0, "first"); err == nil || err.Error() != "API密钥已存在" {
				t.Fatalf("重复添加错误 = %v", err)
			}
			if err := e.remove(cm, 0, "absent"); err == nil || err.Error() != "API密钥不存在" {
				t.Fatalf("删除不存在 Key 的错误 = %v", err)
			}
			for _, move := range []struct {
				run manualKeyMethod
				key string
			}{{e.top, "first"}, {e.bottom, "last"}, {e.top, "absent"}, {e.bottom, "absent"}} {
				if err := move.run(cm, 0, move.key); err != nil {
					t.Fatalf("无需移动时尝试了保存: %v", err)
				}
			}
			if !reflect.DeepEqual(cm.config, old) || cm.selfWriteSum != "" {
				t.Fatal("校验或空操作发布了配置")
			}
		})
	}
}
