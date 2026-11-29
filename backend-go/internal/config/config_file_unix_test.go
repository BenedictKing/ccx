//go:build unix

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWatcherKeepsEntryWhenTargetDirectoryCannotBeListed(t *testing.T) {
	targetDir := t.TempDir()
	target := filepath.Join(targetDir, "target.json")
	entry := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(target, []byte(`{"fuzzyModeEnabled":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, entry); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(targetDir, 0300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(targetDir, 0700) })
	if _, err := os.ReadDir(targetDir); err == nil {
		t.Skip("当前用户仍可列出目标目录")
	}
	cm, err := NewConfigManager(entry, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer cm.Close()
	changes := make(chan bool, 8)
	cm.RegisterOnConfigChange(func(cfg Config) { changes <- cfg.FuzzyModeEnabled })
	write := func(path string, enabled bool) {
		t.Helper()
		cfg := cm.GetConfig()
		cfg.FuzzyModeEnabled = enabled
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(want bool) {
		t.Helper()
		timeout := time.After(3 * time.Second)
		for {
			select {
			case enabled := <-changes:
				if enabled == want {
					return
				}
			case <-timeout:
				t.Fatalf("缺少配置变更回调，期望 fuzzyModeEnabled=%v", want)
			}
		}
	}

	write(entry, false)
	wait(false)
	other := filepath.Join(targetDir, "other.json")
	write(other, true)
	if err := os.Symlink(other, entry+".new"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(entry+".new", entry); err != nil {
		t.Fatal(err)
	}
	wait(true)
	// 入口从链接替换成普通文件后，目录监听应重新跟踪新 inode。
	write(entry+".new", false)
	if err := os.Rename(entry+".new", entry); err != nil {
		t.Fatal(err)
	}
	wait(false)
	write(entry, true)
	wait(true)
}

// foreignOwnerInfo 伪装原文件属于其他用户和组。
type foreignOwnerInfo struct {
	os.FileInfo
	stat *syscall.Stat_t
}

func (i foreignOwnerInfo) Sys() any { return i.stat }

func TestPreserveConfigPermissionsForeignOwner(t *testing.T) {
	type call struct{ uid, gid int }
	tests := []struct {
		name      string
		results   []error
		wantCalls int
		wantErr   bool
	}{
		{name: "完整转交成功", results: []error{nil}, wantCalls: 1},
		{name: "属主无权转交时保留属组", results: []error{syscall.EPERM, nil}, wantCalls: 2},
		{name: "属主属组都无权转交仍保存", results: []error{syscall.EPERM, syscall.EPERM}, wantCalls: 2},
		{name: "非权限错误中止保存", results: []error{syscall.EIO}, wantCalls: 1, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp, err := os.Create(filepath.Join(t.TempDir(), "tmp.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer tmp.Close()
			st, err := tmp.Stat()
			if err != nil {
				t.Fatal(err)
			}
			cur := st.Sys().(*syscall.Stat_t)
			old := *cur
			old.Uid++
			old.Gid++
			var calls []call
			prev := chownConfigFile
			chownConfigFile = func(_ *os.File, uid, gid int) error {
				calls = append(calls, call{uid, gid})
				return tt.results[len(calls)-1]
			}
			defer func() { chownConfigFile = prev }()

			if err := os.Chmod(tmp.Name(), 0600); err != nil {
				t.Fatal(err)
			}
			info := foreignOwnerInfo{FileInfo: fakeMode{st, 0640}, stat: &old}
			err = preserveConfigPermissions(tmp, info)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if len(calls) != tt.wantCalls {
				t.Fatalf("chown 调用 %v, want %d 次", calls, tt.wantCalls)
			}
			if calls[0] != (call{int(old.Uid), int(old.Gid)}) {
				t.Fatalf("首次 chown = %v", calls[0])
			}
			if tt.wantCalls == 2 && calls[1] != (call{-1, int(old.Gid)}) {
				t.Fatalf("回退 chown = %v, want 仅属组", calls[1])
			}
			if tt.wantErr {
				return
			}
			if got, _ := tmp.Stat(); got.Mode().Perm() != 0640 {
				t.Fatalf("权限位 %v, want 0640", got.Mode().Perm())
			}
		})
	}
}

type fakeMode struct {
	os.FileInfo
	perm os.FileMode
}

func (m fakeMode) Mode() os.FileMode { return m.perm }
