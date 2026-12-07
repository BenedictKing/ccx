package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BenedictKing/ccx/desktop/internal/backend"
)

func newEnvFileService(t *testing.T, dataDir string) *DesktopService {
	t.Helper()
	return &DesktopService{manager: backend.NewManager(backend.Options{RootDir: t.TempDir(), DataDir: dataDir})}
}

func TestSaveEnvFileWritesAtomically(t *testing.T) {
	tests := []struct {
		name         string
		exists       bool
		existing     string
		existingMode os.FileMode
		content      string
		wantMode     os.FileMode
	}{
		{
			name:     "新文件按 0600 创建",
			content:  "PORT=3688\n",
			wantMode: 0o600,
		},
		{
			name:         "覆盖时完整替换并保留原文件权限",
			exists:       true,
			existing:     strings.Repeat("OLD_SETTING=1\n", 50),
			existingMode: 0o644,
			content:      "PORT=3688\n",
			wantMode:     0o644,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dataDir := t.TempDir()
			envPath := filepath.Join(dataDir, ".env")
			if tt.exists {
				if err := os.WriteFile(envPath, []byte(tt.existing), tt.existingMode); err != nil {
					t.Fatalf("写入原 .env 失败: %v", err)
				}
			}

			if err := newEnvFileService(t, dataDir).SaveEnvFile(tt.content); err != nil {
				t.Fatalf("SaveEnvFile 失败: %v", err)
			}

			got, err := os.ReadFile(envPath)
			if err != nil {
				t.Fatalf("读取 .env 失败: %v", err)
			}
			if string(got) != tt.content {
				t.Errorf("内容 = %q, want %q", got, tt.content)
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(envPath)
				if err != nil {
					t.Fatalf("Stat .env 失败: %v", err)
				}
				if info.Mode().Perm() != tt.wantMode {
					t.Errorf("权限 = %o, want %o", info.Mode().Perm(), tt.wantMode)
				}
			}
			entries, err := os.ReadDir(dataDir)
			if err != nil {
				t.Fatalf("读取数据目录失败: %v", err)
			}
			for _, entry := range entries {
				if entry.Name() != ".env" {
					t.Errorf("保存后残留文件: %s", entry.Name())
				}
			}
		})
	}
}

// TestSaveEnvFileFailureKeepsOriginal 验证写入失败时原 .env 不被截断。
func TestSaveEnvFileFailureKeepsOriginal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 目录只读属性不阻止新建文件")
	}
	dataDir := t.TempDir()
	envPath := filepath.Join(dataDir, ".env")
	if err := os.WriteFile(envPath, []byte("PORT=3000\n"), 0o600); err != nil {
		t.Fatalf("写入原 .env 失败: %v", err)
	}
	if err := os.Chmod(dataDir, 0o555); err != nil {
		t.Fatalf("设置目录只读失败: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dataDir, 0o755) })

	err := newEnvFileService(t, dataDir).SaveEnvFile("PORT=3688\n")
	if err == nil {
		if os.Geteuid() == 0 {
			t.Skip("root 不受目录权限限制，无法构造写入失败")
		}
		t.Fatal("目录只读时 SaveEnvFile 应返回错误")
	}

	got, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("读取 .env 失败: %v", err)
	}
	if string(got) != "PORT=3000\n" {
		t.Errorf("写入失败后原内容被改动: %q", got)
	}
}
