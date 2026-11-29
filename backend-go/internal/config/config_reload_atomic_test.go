//go:build unix

package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestReloadMigrationSaveFailureKeepsLastGoodConfigAndRetries(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	external := []byte(`{"upstream":[{"name":"external","baseUrl":"https://example.com","serviceType":"claude","apiKeys":["external-key"]}]}`)
	if err := os.WriteFile(configPath, external, 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(configPath, 0400); err != nil {
		t.Fatal(err)
	}
	if writable, err := os.OpenFile(configPath, os.O_WRONLY, 0); err == nil {
		writable.Close()
		t.Skip("当前用户可以写入只读文件")
	}

	previous := Config{
		FuzzyModeEnabled: false,
		Upstream:         []UpstreamConfig{{Name: "last-good", BaseURL: "https://stable.example", APIKeys: []string{"stable-key"}, ServiceType: "claude", Status: "active"}},
	}
	cm := &ConfigManager{
		config:       previous,
		configFile:   configPath,
		backupDir:    filepath.Join(dir, "backups"),
		selfWriteSum: "last-successful-save",
	}
	callbacks := make(chan Config, 2)
	cm.RegisterOnConfigChange(func(cfg Config) { callbacks <- cfg })

	if err := cm.loadConfig(); err == nil {
		t.Fatal("迁移保存到只读文件应失败")
	}
	if len(cm.config.Upstream) != 1 || &cm.config.Upstream[0] != &previous.Upstream[0] {
		t.Fatal("失败重载替换了原渠道对象")
	}
	if got := cm.GetConfig(); !reflect.DeepEqual(got, previous) {
		t.Fatalf("失败重载替换了最后有效配置: %+v", got.Upstream)
	}
	cm.mu.RLock()
	sum := cm.selfWriteSum
	cm.mu.RUnlock()
	if sum != "last-successful-save" {
		t.Fatalf("失败重载摘要=%q, want 上次成功摘要", sum)
	}
	select {
	case got := <-callbacks:
		t.Fatalf("失败重载触发配置变更回调: %+v", got.Upstream)
	default:
	}

	if err := os.Chmod(configPath, 0600); err != nil {
		t.Fatal(err)
	}
	if err := cm.loadConfig(); err != nil {
		t.Fatalf("重试合法的外部配置: %v", err)
	}
	got := cm.GetConfig()
	if len(got.Upstream) != 1 || got.Upstream[0].Name != "external" || got.Upstream[0].Status != "active" || !got.FuzzyModeEnabled {
		t.Fatalf("迁移结果不完整: %+v", got.Upstream)
	}
	select {
	case callback := <-callbacks:
		if !reflect.DeepEqual(callback.Upstream, got.Upstream) {
			t.Fatalf("回调收到不同的配置快照: %+v", callback.Upstream)
		}
	case <-time.After(time.Second):
		t.Fatal("成功重试没有触发配置变更回调")
	}
}
