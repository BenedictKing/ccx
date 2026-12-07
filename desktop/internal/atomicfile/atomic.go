// Package atomicfile 提供基于“同目录临时文件 + rename”的原子写入，
// 避免写入中断或进程退出时留下被截断的配置文件。
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write 以原子方式把 content 写入 path：先写入同目录临时文件，再 rename 覆盖目标。
// mode 为 0 时不调整临时文件权限（保持 os.CreateTemp 的 0600）。rename 在同一文件系统内完成，
// 读者要么看到旧内容，要么看到完整的新内容。
func Write(path string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	// rename 成功后临时路径已不存在，这里的删除只负责清理失败路径。
	defer func() { _ = os.Remove(tmpPath) }()
	if mode != 0 {
		if err := tmp.Chmod(mode); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

// WritePreservingMode 与 Write 相同，但目标文件已存在时沿用其权限位，不存在时使用 defaultMode。
// 目标是符号链接时写入链接指向的真实文件，保持链接本身不被替换。
func WritePreservingMode(path string, content []byte, defaultMode os.FileMode) error {
	mode := defaultMode
	// 目标不存在时 EvalSymlinks 直接失败，此时按原路径创建新文件。
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		mode = info.Mode().Perm()
	}
	return Write(path, content, mode)
}
