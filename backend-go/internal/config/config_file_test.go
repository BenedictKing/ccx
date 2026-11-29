package config

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestConfigSaveKeepsOldReaderAndBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的 os.Open 默认不共享删除权限，已打开的句柄会阻止替换")
	}
	path := filepath.Join(t.TempDir(), "custom.json")
	old := []byte("{\"fuzzyModeEnabled\":false}")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0640); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	prefix := make([]byte, 5)
	if _, err := io.ReadFull(f, prefix); err != nil {
		t.Fatal(err)
	}
	cm := &ConfigManager{configFile: path, backupDir: t.TempDir()}
	if err := cm.SetFuzzyModeEnabled(true); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(append(prefix, rest...), old) {
		t.Fatalf("已打开的文件跨保存读到了不同版本: %v", err)
	}
	data, err := os.ReadFile(path)
	var saved Config
	if err != nil || json.Unmarshal(data, &saved) != nil || !saved.FuzzyModeEnabled {
		t.Fatalf("新读者未读到完整新版: %v", err)
	}
	files, err := os.ReadDir(cm.backupDir)
	if err != nil || len(files) != 1 {
		t.Fatalf("备份数量 %d: %v", len(files), err)
	}
	data, err = os.ReadFile(filepath.Join(cm.backupDir, files[0].Name()))
	if err != nil || !bytes.Equal(data, old) {
		t.Fatalf("备份内容与保存前不同: %v", err)
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0640) {
		t.Fatalf("保存后权限变化: %v, %v", info, err)
	}
}

func TestConfigSaveAndReloadViaSymlink(t *testing.T) {
	dir := t.TempDir()
	targetDir := filepath.Join(dir, "configs")
	if err := os.Mkdir(targetDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "custom.json")
	target := filepath.Join(targetDir, "live.json")
	if err := os.Symlink(filepath.Join("configs", "live.json"), path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("无法创建符号链接: %v", err)
		}
		t.Fatal(err)
	}
	cm, err := NewConfigManager(path, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cm.Close()
	if info, err := os.Stat(target); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("首次创建目标文件权限错误: %v, %v", info, err)
	}
	changes := make(chan bool, 8)
	cm.RegisterOnConfigChange(func(cfg Config) { changes <- cfg.FuzzyModeEnabled })
	for range 2 {
		if err := cm.SaveConfig(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Readlink(path); err != nil {
		t.Fatalf("配置入口链接被替换: %v", err)
	}
	select {
	case <-changes:
		t.Fatal("自写触发了回调")
	case <-time.After(3 * configReloadDebounce):
	}
	for _, enabled := range []bool{false, true} {
		cfg := cm.GetConfig()
		cfg.FuzzyModeEnabled = enabled
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeConfigFile(target, data); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-changes:
			if got != enabled {
				t.Fatalf("热重载结果 %v, want %v", got, enabled)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("外部替换实际目标后没有收到回调")
		}
	}
}
