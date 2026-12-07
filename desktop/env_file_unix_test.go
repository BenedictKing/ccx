//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestSaveEnvFileReplacesFileInsteadOfTruncating 固定“临时文件 + rename”的实现约束：
// 原地截断重写会在写入中断时留下不完整的 .env，因此保存后必须是新 inode。
func TestSaveEnvFileReplacesFileInsteadOfTruncating(t *testing.T) {
	dataDir := t.TempDir()
	envPath := filepath.Join(dataDir, ".env")
	if err := os.WriteFile(envPath, []byte("PORT=3000\n"), 0o600); err != nil {
		t.Fatalf("写入原 .env 失败: %v", err)
	}
	before := fileInode(t, envPath)

	if err := newEnvFileService(t, dataDir).SaveEnvFile("PORT=3688\n"); err != nil {
		t.Fatalf("SaveEnvFile 失败: %v", err)
	}
	after := fileInode(t, envPath)

	if before == after {
		t.Error("SaveEnvFile 应通过临时文件加 rename 替换 .env，实际仍是原文件（原地截断写入）")
	}
}

func fileInode(t *testing.T, path string) uint64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat %s 失败: %v", path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skipf("当前平台无法读取 inode: %T", info.Sys())
	}
	return stat.Ino
}
