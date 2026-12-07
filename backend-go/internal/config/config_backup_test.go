package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const backupTestOriginal = `{"fuzzyModeEnabled":true}`

// listDirNames 返回目录内的条目名（已排序）；目录不存在时返回 nil。
func listDirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestSaveConfig_AbortsWhenBackupFails(t *testing.T) {
	// 占用备份目录：在备份目录路径上放一个普通文件，对任何用户都会让创建目录失败。
	blockBackupDir := func(t *testing.T, cm *ConfigManager) func() {
		t.Helper()
		dir := cm.backupDir
		if dir == "" {
			dir = filepath.Join(filepath.Dir(cm.configFile), "backups")
		}
		if err := os.WriteFile(dir, []byte("not a directory"), 0600); err != nil {
			t.Fatal(err)
		}
		return func() {}
	}

	tests := []struct {
		name      string
		backupDir func(root string) string                     // nil 表示使用默认备份目录
		breakFunc func(t *testing.T, cm *ConfigManager) func() // 破坏备份的某一步，返回恢复函数
		wantStep  string
	}{
		{
			name:      "备份目录被同名文件占用",
			backupDir: func(root string) string { return filepath.Join(root, "backups") },
			breakFunc: blockBackupDir,
			wantStep:  "创建备份目录",
		},
		{
			name:      "默认备份目录被同名文件占用",
			backupDir: nil,
			breakFunc: blockBackupDir,
			wantStep:  "创建备份目录",
		},
		{
			name:      "旧配置文件不可读",
			backupDir: func(root string) string { return filepath.Join(root, "backups") },
			breakFunc: func(t *testing.T, cm *ConfigManager) func() {
				t.Helper()
				if err := os.Chmod(cm.configFile, 0000); err != nil {
					t.Fatal(err)
				}
				restore := func() { _ = os.Chmod(cm.configFile, 0600) }
				if _, err := os.ReadFile(cm.configFile); err == nil {
					restore()
					t.Skip("当前用户仍可读取无权限文件")
				}
				return restore
			},
			wantStep: "读取配置文件",
		},
		{
			name:      "备份目录不可写",
			backupDir: func(root string) string { return filepath.Join(root, "backups") },
			breakFunc: func(t *testing.T, cm *ConfigManager) func() {
				t.Helper()
				if err := os.MkdirAll(cm.backupDir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(cm.backupDir, 0500); err != nil {
					t.Fatal(err)
				}
				restore := func() { _ = os.Chmod(cm.backupDir, 0700) }
				probe := filepath.Join(cm.backupDir, "probe")
				if err := os.WriteFile(probe, []byte("x"), 0600); err == nil {
					_ = os.Remove(probe)
					restore()
					t.Skip("当前用户仍可写入只读目录")
				}
				return restore
			},
			wantStep: "写入备份文件",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			configFile := filepath.Join(root, "config.json")
			if err := os.WriteFile(configFile, []byte(backupTestOriginal), 0600); err != nil {
				t.Fatal(err)
			}
			backupDir := ""
			if tt.backupDir != nil {
				backupDir = tt.backupDir(root)
			}
			cm := &ConfigManager{configFile: configFile, backupDir: backupDir}
			cm.mu.Lock()
			cm.config = Config{FuzzyModeEnabled: true}
			cm.mu.Unlock()
			restore := tt.breakFunc(t, cm)
			t.Cleanup(restore)

			err := cm.SetFuzzyModeEnabled(false)
			if err == nil {
				t.Fatal("备份失败时保存必须返回错误")
			}
			if !strings.Contains(err.Error(), "备份") || !strings.Contains(err.Error(), tt.wantStep) {
				t.Fatalf("保存错误应指出失败的备份步骤 %q: %v", tt.wantStep, err)
			}

			// 恢复权限后才能读回主配置
			restore()
			got, readErr := os.ReadFile(configFile)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(got) != backupTestOriginal {
				t.Fatalf("备份失败时不应覆盖主配置，实际内容: %s", got)
			}
			if !cm.GetConfig().FuzzyModeEnabled {
				t.Fatal("保存中止后运行配置不应改变")
			}
		})
	}
}

func TestSaveConfig_FirstSaveWithoutExistingFileIsNotBackupFailure(t *testing.T) {
	root := t.TempDir()
	configFile := filepath.Join(root, "config.json")
	backupDir := filepath.Join(root, "backups")
	cm := &ConfigManager{configFile: configFile, backupDir: backupDir}

	if err := cm.SetFuzzyModeEnabled(true); err != nil {
		t.Fatalf("首次保存没有旧配置可备份，不应失败: %v", err)
	}

	data, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	var saved Config
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.FuzzyModeEnabled {
		t.Fatalf("首次保存应写入新配置: %s", data)
	}
	if backups := listDirNames(t, backupDir); len(backups) != 0 {
		t.Fatalf("首次保存不应产生备份: %v", backups)
	}
}

func TestBackupConfig_KeepsPreviousContentAndLimit(t *testing.T) {
	root := t.TempDir()
	configFile := filepath.Join(root, "config.json")
	backupDir := filepath.Join(root, "backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	// 文件名排在所有备份之前的无关文件：按目录条目数清理的旧实现会最先删掉它。
	foreign := filepath.Join(backupDir, "0-manual-notes.txt")
	if err := os.WriteFile(foreign, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	cm := &ConfigManager{configFile: configFile, backupDir: backupDir}

	const saves = maxBackups + 3
	for i := 0; i < saves; i++ {
		if err := cm.SetFuzzyModeEnabled(i%2 == 0); err != nil {
			t.Fatalf("保存 %d 失败: %v", i, err)
		}
	}

	var own []string
	for _, name := range listDirNames(t, backupDir) {
		if isConfigBackupFile(name) {
			own = append(own, name)
		}
	}
	if len(own) != maxBackups {
		t.Fatalf("应保留 %d 份备份，实际 %d 份: %v", maxBackups, len(own), own)
	}
	if data, err := os.ReadFile(foreign); err != nil || string(data) != "keep me" {
		t.Fatalf("备份目录里的无关文件被改动: %q, err = %v", data, err)
	}

	// 最旧的三份备份被清理；最新的一份是最后一次保存前的内容。
	latestData, err := os.ReadFile(filepath.Join(backupDir, own[len(own)-1]))
	if err != nil {
		t.Fatal(err)
	}
	var latest Config
	if err := json.Unmarshal(latestData, &latest); err != nil {
		t.Fatal(err)
	}
	if want := (saves-2)%2 == 0; latest.FuzzyModeEnabled != want {
		t.Fatalf("最新备份应为最后一次保存前的内容 (fuzzyModeEnabled=%v)，实际 %v", want, latest.FuzzyModeEnabled)
	}
}

func TestCleanupOldBackups_OnlyRemovesOwnBackups(t *testing.T) {
	backupDir := t.TempDir()
	base := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

	own := make([]string, 0, maxBackups+3)
	for i := 0; i < maxBackups+3; i++ {
		own = append(own, "config-"+base.Add(time.Duration(i)*time.Second).Format(backupTimeLayout)+".json")
	}
	foreign := []string{
		"0-readme.txt", // 排在所有备份之前
		"config-notes.json",
		"config-2000-01-01T00-00-01.json",           // 缺少纳秒段
		"config-2000-01-01T00-00-01.123.json",       // 纳秒位数不对
		"config-2000-13-01T00-00-01.000000000.json", // 非法月份
		"config-2000-01-01T00-00-01.000000000.json.bak",
		"manual-config-2000-01-01T00-00-01.000000000.json",
		"zz-last.txt", // 排在所有备份之后
	}
	for _, name := range append(slices.Clone(foreign), own...) {
		if err := os.WriteFile(filepath.Join(backupDir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}

	// 符合命名格式但不是普通文件的条目同样不动。
	backupDirEntry := "config-" + base.Add(time.Duration(maxBackups+40)*time.Second).Format(backupTimeLayout) + ".json"
	if err := os.Mkdir(filepath.Join(backupDir, backupDirEntry), 0700); err != nil {
		t.Fatal(err)
	}
	foreign = append(foreign, backupDirEntry)

	// 指向目录外的同名格式符号链接不能被当成备份删除（无权限创建符号链接时跳过这一项）。
	linkEntry := "config-" + base.Add(time.Duration(maxBackups+41)*time.Second).Format(backupTimeLayout) + ".json"
	target := filepath.Join(t.TempDir(), "target.json")
	if err := os.WriteFile(target, []byte("target"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(backupDir, linkEntry)); err == nil {
		foreign = append(foreign, linkEntry)
	}

	(&ConfigManager{}).cleanupOldBackups(backupDir)

	want := append(slices.Clone(foreign), own[len(own)-maxBackups:]...)
	slices.Sort(want)
	if got := listDirNames(t, backupDir); !slices.Equal(got, want) {
		t.Fatalf("清理结果与预期不符\n got: %v\nwant: %v", got, want)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "target" {
		t.Fatalf("符号链接目标不应被删除: %q, err = %v", data, err)
	}
	for _, name := range own[:len(own)-maxBackups] {
		if _, err := os.Stat(filepath.Join(backupDir, name)); !os.IsNotExist(err) {
			t.Fatalf("最旧的备份 %s 应被清理: %v", name, err)
		}
	}
}

func TestIsConfigBackupFile(t *testing.T) {
	tests := []struct {
		name string
		file string
		want bool
	}{
		{name: "标准备份文件名", file: "config-2026-12-07T10-04-08.123456789.json", want: true},
		{name: "纳秒段为全零", file: "config-2000-01-01T00-00-00.000000000.json", want: true},
		{name: "缺少纳秒段", file: "config-2026-12-07T10-04-08.json", want: false},
		{name: "纳秒位数不对", file: "config-2026-12-07T10-04-08.12345678.json", want: false},
		{name: "时间非法", file: "config-2026-13-07T10-04-08.123456789.json", want: false},
		{name: "不是时间戳", file: "config-notes.json", want: false},
		{name: "其他前缀", file: "manual-config-2026-12-07T10-04-08.123456789.json", want: false},
		{name: "其他后缀", file: "config-2026-12-07T10-04-08.123456789.json.bak", want: false},
		{name: "无关文件", file: "README.txt", want: false},
		{name: "空文件名", file: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isConfigBackupFile(tt.file); got != tt.want {
				t.Fatalf("isConfigBackupFile(%q) = %v, want %v", tt.file, got, tt.want)
			}
		})
	}
}

// 热重载触发迁移保存时备份失败按重载失败处理：保留原文件和加载前的运行配置。
func TestLoadConfig_AbortsWhenMigrationBackupFails(t *testing.T) {
	root := t.TempDir()
	configFile := filepath.Join(root, "config.json")
	const raw = `{"upstream":[]}` // 缺少 fuzzyModeEnabled 等默认字段，加载时需要迁移保存
	if err := os.WriteFile(configFile, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(root, "backups")
	if err := os.WriteFile(backupDir, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	cm := &ConfigManager{configFile: configFile, backupDir: backupDir}

	err := cm.loadConfig()
	if err == nil || !strings.Contains(err.Error(), "备份") {
		t.Fatalf("迁移保存前的备份失败应导致重载失败，实际: %v", err)
	}
	if data, readErr := os.ReadFile(configFile); readErr != nil || string(data) != raw {
		t.Fatalf("重载失败时原配置文件不应被改写: %q, err = %v", data, readErr)
	}
	if cm.GetConfig().FuzzyModeEnabled {
		t.Fatal("重载失败应回滚到加载前的运行配置")
	}
}
