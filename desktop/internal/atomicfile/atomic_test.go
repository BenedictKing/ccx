package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, path string)
		mode    os.FileMode
		content string
		wantErr bool
	}{
		{
			name:    "创建缺失文件及父目录",
			content: "PORT=3688\n",
			mode:    0o600,
		},
		{
			name: "完整替换旧内容且不残留旧尾巴",
			setup: func(t *testing.T, path string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(strings.Repeat("old", 100)), 0o600); err != nil {
					t.Fatalf("写入旧内容失败: %v", err)
				}
			},
			content: "new",
			mode:    0o600,
		},
		{
			name:    "mode 为 0 时不报错并写入内容",
			content: "value\n",
			mode:    0,
		},
		{
			name: "目标是目录时返回错误",
			setup: func(t *testing.T, path string) {
				t.Helper()
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatalf("创建目录失败: %v", err)
				}
			},
			content: "value\n",
			mode:    0o600,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "nested", "target")
			if tt.setup != nil {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("创建父目录失败: %v", err)
				}
				tt.setup(t, path)
			}

			err := Write(path, []byte(tt.content), tt.mode)
			if tt.wantErr {
				if err == nil {
					t.Fatal("期望返回错误，实际为 nil")
				}
				if leftovers := listTempFiles(t, filepath.Dir(path)); len(leftovers) > 0 {
					t.Errorf("失败后残留临时文件: %v", leftovers)
				}
				return
			}
			if err != nil {
				t.Fatalf("Write 失败: %v", err)
			}

			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("读取失败: %v", err)
			}
			if string(got) != tt.content {
				t.Errorf("内容 = %q, want %q", got, tt.content)
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatalf("Stat 失败: %v", err)
				}
				wantMode := tt.mode
				if wantMode == 0 {
					wantMode = 0o600
				}
				if info.Mode().Perm() != wantMode {
					t.Errorf("权限 = %o, want %o", info.Mode().Perm(), wantMode)
				}
			}
			if leftovers := listTempFiles(t, filepath.Dir(path)); len(leftovers) > 0 {
				t.Errorf("残留临时文件: %v", leftovers)
			}
		})
	}
}

func TestWritePreservingMode(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(t *testing.T, path string)
		wantMode  os.FileMode
		checkLink bool
	}{
		{
			name:     "新文件使用默认权限",
			wantMode: 0o600,
		},
		{
			name: "已有文件保留原权限",
			setup: func(t *testing.T, path string) {
				t.Helper()
				if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
					t.Fatalf("写入旧内容失败: %v", err)
				}
			},
			wantMode: 0o644,
		},
		{
			name: "符号链接写入真实文件且保留链接",
			setup: func(t *testing.T, path string) {
				t.Helper()
				real := filepath.Join(filepath.Dir(path), "real-target")
				if err := os.WriteFile(real, []byte("old"), 0o600); err != nil {
					t.Fatalf("写入真实文件失败: %v", err)
				}
				if err := os.Symlink(real, path); err != nil {
					t.Skipf("当前环境不支持创建符号链接: %v", err)
				}
			},
			wantMode:  0o600,
			checkLink: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "target")
			if tt.setup != nil {
				tt.setup(t, path)
			}

			if err := WritePreservingMode(path, []byte("new"), 0o600); err != nil {
				t.Fatalf("WritePreservingMode 失败: %v", err)
			}

			resolved := path
			if tt.checkLink {
				info, err := os.Lstat(path)
				if err != nil {
					t.Fatalf("Lstat 失败: %v", err)
				}
				if info.Mode()&os.ModeSymlink == 0 {
					t.Fatalf("目标应保持为符号链接，实际模式为 %v", info.Mode())
				}
				resolved = filepath.Join(dir, "real-target")
			}
			got, err := os.ReadFile(resolved)
			if err != nil {
				t.Fatalf("读取失败: %v", err)
			}
			if string(got) != "new" {
				t.Errorf("内容 = %q, want %q", got, "new")
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(resolved)
				if err != nil {
					t.Fatalf("Stat 失败: %v", err)
				}
				if info.Mode().Perm() != tt.wantMode {
					t.Errorf("权限 = %o, want %o", info.Mode().Perm(), tt.wantMode)
				}
			}
		})
	}
}

// listTempFiles 返回目录中残留的临时文件，原子写入成功后不应留下任何临时文件。
func listTempFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatalf("读取目录失败: %v", err)
	}
	var leftovers []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			leftovers = append(leftovers, entry.Name())
		}
	}
	return leftovers
}
