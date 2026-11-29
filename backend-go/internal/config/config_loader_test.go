package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestInvalidReloadPreservesSiteSyncSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cm := &ConfigManager{configFile: path, backupDir: t.TempDir()}
	if err := cm.AddChatUpstream(UpstreamConfig{Name: "site", BaseURL: "https://example.invalid", APIKeys: []string{"fixture"}}); err != nil {
		t.Fatal(err)
	}
	if err := cm.SetChatChannelPromotion(0, time.Hour); err != nil {
		t.Fatal(err)
	}
	snapshot := cm.GetConfig().ChatUpstream[0]
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cm.loadConfig(); err == nil {
		t.Fatal("非法 JSON 应导致重载失败")
	}
	if err := os.Rename(path, path+".previous"); err != nil {
		t.Fatal(err)
	}
	if err := cm.loadConfig(); !os.IsNotExist(err) {
		t.Fatalf("配置暂时移走时应保留运行状态并返回文件不存在: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("热重载不应重新创建缺失文件: %v", err)
	}
	name := "同步完成"
	if _, err := cm.UpdateChatUpstream(0, UpstreamUpdate{ExpectedSiteSnapshot: &snapshot, Name: &name}); err != nil {
		t.Fatalf("失败重载使在途站点同步快照失效: %v", err)
	}
}

func TestWatcherSkipsSelfWritesButReloadsExternalChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	cm, err := NewConfigManager(path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cm.Close() })
	changes := make(chan Config, 8)
	cm.RegisterOnConfigChange(func(cfg Config) { changes <- cfg })
	if err := cm.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	selfWritten, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// 确保防抖协程处理一次信号，不依赖操作系统是否合并写入事件。
	select {
	case cm.reloadCh <- struct{}{}:
	default:
	}
	select {
	case <-changes:
		t.Fatal("自身保存不应触发重载回调")
	case <-time.After(4 * configReloadDebounce):
	}

	external := cm.GetConfig()
	external.Upstream = []UpstreamConfig{{Name: "external", BaseURL: "https://example.com", APIKeys: []string{"test-key"}, ServiceType: "claude", Priority: 1}}
	data, err := json.Marshal(external)
	if err != nil {
		t.Fatal(err)
	}
	for i, content := range [][]byte{data, selfWritten} {
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		select {
		case cfg := <-changes:
			if i == 0 && (len(cfg.Upstream) != 1 || cfg.Upstream[0].Name != "external") {
				t.Fatalf("外部修改未加载: %+v", cfg.Upstream)
			}
			if i == 1 && len(cfg.Upstream) != 0 {
				t.Fatalf("外部恢复旧内容被误判为自身保存: %+v", cfg.Upstream)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("外部修改 %d 未触发重载", i)
		}
	}
}

// TestWatcher_DebouncesRapidWrites 验证 watcher 在 debounce 窗口内的多次写入合并为一次 loadConfig。
// 通过 RegisterOnConfigChange 计数实际触发次数。
func TestWatcher_DebouncesRapidWrites(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "config.json")
	initial := `{"upstream":[{"name":"a","baseUrl":"https://x.example","apiKeys":["k1"],"serviceType":"claude"}]}`
	if err := os.WriteFile(configPath, []byte(initial), 0644); err != nil {
		t.Fatalf("初始配置写入失败: %v", err)
	}

	cm, err := NewConfigManager(configPath, "")
	if err != nil {
		t.Fatalf("NewConfigManager() error = %v", err)
	}
	defer cm.CloseWatcher()

	var callbackCount atomic.Int32
	done := make(chan struct{}, 1)
	cm.RegisterOnConfigChange(func(_ Config) {
		callbackCount.Add(1)
		select {
		case done <- struct{}{}:
		default:
		}
	})

	// 在 debounce 窗口（100ms）内连续写入多次，期望最终只触发一次重载。
	// 通过修改 name 字段（仍是合法 JSON）来制造多次合法变更。
	for i := 0; i < 5; i++ {
		newName := "ch-" + strings.Repeat("x", i+1)
		updated := strings.Replace(initial, `"name":"a"`, `"name":"`+newName+`"`, 1)
		if err := os.WriteFile(configPath, []byte(updated), 0644); err != nil {
			t.Fatalf("写入 %d 失败: %v", i, err)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 等待 debounce 触发（最长 1s 兜底）
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("未收到任何 change 回调")
	}

	// 再等待一段时间确保后续没有多次触发
	time.Sleep(200 * time.Millisecond)

	if callbackCount.Load() > 2 {
		// 允许极端环境下 2 次（首批 + 末尾边界），但不应等于 5
		t.Fatalf("callback 触发 %d 次，期望 1-2 次（debounce 合并失败）", callbackCount.Load())
	}
	if callbackCount.Load() == 0 {
		t.Fatal("callback 未触发")
	}
}

// TestWatcherHandlesAtomicSave 验证 watcher 能处理编辑器常见的原子保存流程：
// 先写临时文件，再 rename 覆盖目标配置文件。
func TestWatcherHandlesAtomicSave(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "config.json")
	initial := `{"upstream":[{"name":"a","baseUrl":"https://x.example","apiKeys":["k1"],"serviceType":"claude"}]}`
	if err := os.WriteFile(configPath, []byte(initial), 0644); err != nil {
		t.Fatalf("初始配置写入失败: %v", err)
	}

	cm, err := NewConfigManager(configPath, "")
	if err != nil {
		t.Fatalf("NewConfigManager() error = %v", err)
	}
	defer cm.CloseWatcher()

	done := make(chan struct{}, 1)
	cm.RegisterOnConfigChange(func(_ Config) {
		select {
		case done <- struct{}{}:
		default:
		}
	})

	updated := `{"upstream":[{"name":"atomic-save","baseUrl":"https://x.example","apiKeys":["k1"],"serviceType":"claude"}]}`
	tmpPath := filepath.Join(tempDir, "config.json.tmp")
	if err := os.WriteFile(tmpPath, []byte(updated), 0644); err != nil {
		t.Fatalf("临时配置写入失败: %v", err)
	}
	if err := os.Rename(tmpPath, configPath); err != nil {
		t.Fatalf("rename 覆盖失败: %v", err)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("atomic save 未触发配置重载")
	}

	cfg := cm.GetConfig()
	if len(cfg.Upstream) != 1 || cfg.Upstream[0].Name != "atomic-save" {
		t.Fatalf("重载后的配置未更新，got %+v", cfg.Upstream)
	}
}
