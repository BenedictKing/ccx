//go:build unix

package config

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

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
