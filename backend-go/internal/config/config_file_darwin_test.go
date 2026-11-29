package config

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigSavePreservesDarwinACL(t *testing.T) {
	for _, test := range []struct {
		name    string
		rules   []string
		inherit bool
	}{
		{name: "显式授权及顺序", rules: []string{"group:staff allow read", "everyone deny execute"}},
		{name: "保留继承标记", inherit: true},
		{name: "无扩展授权"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.json")
			addRule := func(path, rule string) {
				t.Helper()
				if out, err := exec.Command("/bin/chmod", "+a", rule, path).CombinedOutput(); err != nil {
					t.Fatalf("设置 ACL: %v: %s", err, out)
				}
			}
			entries := func(path string) string {
				t.Helper()
				out, err := exec.Command("/bin/ls", "-lde", path).Output()
				if err != nil {
					t.Fatal(err)
				}
				_, acl, _ := strings.Cut(string(out), "\n")
				return acl
			}
			if test.inherit {
				addRule(dir, "group:staff allow read,file_inherit")
			}
			if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			for _, rule := range test.rules {
				addRule(path, rule)
			}
			want := entries(path)
			entryCount := len(test.rules)
			if test.inherit {
				entryCount++
			}
			if strings.Count(want, "\n") != entryCount || strings.Contains(want, "inherited") != test.inherit {
				t.Fatalf("初始 ACL 与用例不符: %q", want)
			}
			// 临时文件会继承这个新加的目录授权，原配置没有它。
			addRule(dir, "group:staff allow readattr,file_inherit")
			cm := &ConfigManager{configFile: path, backupDir: t.TempDir()}
			if err := cm.SetFuzzyModeEnabled(true); err != nil {
				t.Fatal(err)
			}
			if got := entries(path); got != want {
				t.Fatalf("保存后 ACL 改变: got %q, want %q", got, want)
			}
		})
	}
}

func TestConfigSaveKeepsOriginalWhenDarwinACLCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 可读取受限 ACL")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	const original = `{"fuzzyModeEnabled":false}`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	// 仅新建的临时文件无法读取 ACL，确保失败发生在复制权限时。
	if out, err := exec.Command("/bin/chmod", "+a", "everyone deny readsecurity,file_inherit,only_inherit", dir).CombinedOutput(); err != nil {
		t.Fatalf("设置 ACL: %v: %s", err, out)
	}
	cm := &ConfigManager{configFile: path, backupDir: t.TempDir()}
	var pathErr *os.PathError
	if err := cm.SetFuzzyModeEnabled(true); !os.IsPermission(err) || !errors.As(err, &pathErr) || pathErr.Op != "getattrlist ACL" {
		t.Fatalf("无法复制 ACL 时应返回权限错误: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != original || cm.GetFuzzyModeEnabled() {
		t.Fatalf("失败保存改变了旧文件或运行配置: %q, %v", data, err)
	}
}
