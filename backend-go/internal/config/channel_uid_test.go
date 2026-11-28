package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestChannelUIDSurvivesRenameReorderAndDuplicate(t *testing.T) {
	cfg := Config{Upstream: []UpstreamConfig{{Name: "a"}, {Name: "b"}}}
	if !normalizeChannelUIDs(&cfg) {
		t.Fatal("must initialize")
	}
	first, second := cfg.Upstream[0].ChannelUID, cfg.Upstream[1].ChannelUID
	cfg.Upstream[0], cfg.Upstream[1] = cfg.Upstream[1], cfg.Upstream[0]
	cfg.Upstream[1].Name = "renamed"
	if normalizeChannelUIDs(&cfg) || cfg.Upstream[1].ChannelUID != first || cfg.Upstream[0].ChannelUID != second {
		t.Fatal("identity changed")
	}
	cfg.Upstream = append(cfg.Upstream, cfg.Upstream[0])
	if !normalizeChannelUIDs(&cfg) || cfg.Upstream[2].ChannelUID == second {
		t.Fatal("duplicate must receive new identity")
	}
}

// 持有读锁时，读侧预检能直接返回冲突；正确的删除必须先排队取得写锁。
func TestRemoveChannelChecksUIDUnderWriteLock(t *testing.T) {
	for _, tc := range []struct {
		apiType string
		remove  func(*ConfigManager, int, ...string) (*UpstreamConfig, error)
	}{
		{"Messages", (*ConfigManager).RemoveUpstream},
		{"Responses", (*ConfigManager).RemoveResponsesUpstream},
		{"Chat", (*ConfigManager).RemoveChatUpstream},
		{"Gemini", (*ConfigManager).RemoveGeminiUpstream},
		{"Images", (*ConfigManager).RemoveImagesUpstream},
		{"Vectors", (*ConfigManager).RemoveVectorsUpstream},
	} {
		t.Run(tc.apiType, func(t *testing.T) {
			cm := &ConfigManager{}
			*cm.getUpstreamSliceLocked(tc.apiType) = []UpstreamConfig{{ChannelUID: "successor"}}
			finished := make(chan error, 1)
			cm.mu.RLock()
			go func() {
				_, err := tc.remove(cm, 0, "original")
				finished <- err
			}()
			// 无 watcher 或其他写者。TryRLock 失败表明删除已在等写锁，此时才放行。
			timeout := time.After(5 * time.Second)
			for cm.mu.TryRLock() {
				cm.mu.RUnlock()
				select {
				case err := <-finished:
					cm.mu.RUnlock()
					t.Fatalf("UID check returned before acquiring the write lock: %v", err)
				case <-timeout:
					cm.mu.RUnlock()
					t.Fatal("delete did not wait for the write lock")
				default:
					runtime.Gosched()
				}
			}
			cm.mu.RUnlock()
			if err := <-finished; err != ErrChannelUIDConflict {
				t.Fatalf("delete returned %v, want UID conflict", err)
			}
		})
	}
}

// 保存会给所有协议补 UID。模拟尚未补齐 UID 的内存配置，检查失败时没有跨协议泄漏。
func TestChannelDeleteSaveFailureIsolatesLegacyUIDs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	cm := &ConfigManager{
		configFile: filepath.Join(dir, "config.json"), selfWriteSum: "previous",
		config: Config{
			Upstream:     []UpstreamConfig{{ChannelUID: "remove"}, {Name: "legacy"}},
			ChatUpstream: []UpstreamConfig{{}}, ResponsesUpstream: []UpstreamConfig{{}},
			GeminiUpstream: []UpstreamConfig{{}}, ImagesUpstream: []UpstreamConfig{{}}, VectorsUpstream: []UpstreamConfig{{}},
		},
	}
	before := cm.GetConfig()
	if removed, err := cm.RemoveUpstream(0, "remove"); removed != nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing config directory: removed=%v err=%v", removed, err)
	}
	if !reflect.DeepEqual(cm.GetConfig(), before) || cm.selfWriteSum != "previous" {
		t.Fatal("failed save published candidate UIDs or changed the self-write digest")
	}

	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if removed, err := cm.RemoveUpstream(0, "remove"); err != nil || removed == nil || removed.ChannelUID != "remove" {
		t.Fatalf("retry: removed=%v err=%v", removed, err)
	}
	data, err := os.ReadFile(cm.configFile)
	if err != nil {
		t.Fatal(err)
	}
	var saved Config
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	if cm.selfWriteSum != string(digest[:]) {
		t.Fatal("successful retry did not record the saved file digest")
	}
	for _, protocol := range []string{"messages", "responses", "chat", "gemini", "images", "vectors"} {
		live, disk := UpstreamsForProtocol(cm.config, protocol), UpstreamsForProtocol(saved, protocol)
		if len(live) != 1 || len(disk) != 1 || live[0].ChannelUID == "" || live[0].ChannelUID != disk[0].ChannelUID {
			t.Errorf("%s legacy UID differs between published and saved channels", protocol)
		}
	}
}
