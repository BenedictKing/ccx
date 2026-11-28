package config

import (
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
