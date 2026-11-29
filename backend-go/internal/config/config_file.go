package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// configFilePaths 返回入口、各级文件链接和最终目标。允许最后一个文件尚未创建。
func configFilePaths(path string) ([]string, error) {
	var paths []string
	for i := 0; i < 40; i++ {
		dir, base := filepath.Split(path)
		if base == "" || base == "." || base == ".." {
			return nil, &os.PathError{Op: "save", Path: path, Err: syscall.EISDIR}
		}
		if dir == "" {
			dir = "."
		}
		dir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, &os.PathError{Op: "resolve", Path: path, Err: err}
		}
		dir, err = filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		path = filepath.Join(dir, base)
		paths = append(paths, path)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) || (err == nil && info.Mode()&os.ModeSymlink == 0) {
			return paths, nil
		}
		if err != nil {
			return nil, err
		}
		path, err = os.Readlink(path)
		if err != nil {
			return nil, err
		}
		if !filepath.IsAbs(path) {
			// 先交给文件系统解析目录链接，再处理链接内容中的 ".."。
			path = dir + string(os.PathSeparator) + path
		}
	}
	return nil, fmt.Errorf("配置文件符号链接层数过多: %s", path)
}

func writeConfigFile(path string, data []byte) error {
	paths, err := configFilePaths(path)
	if err != nil {
		return err
	}
	target := paths[len(paths)-1]
	info, err := os.Stat(target)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if info != nil {
		if !info.Mode().IsRegular() {
			return &os.PathError{Op: "save", Path: target, Err: os.ErrInvalid}
		}
		// 替换只需要目录可写，另外验证原文件仍允许写入。
		f, err := os.OpenFile(target, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".ccx-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if info != nil {
		err = preserveConfigPermissions(tmp, info)
		if err == nil {
			err = copyConfigACL(target, tmp.Name())
		}
	}
	if err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	err = replaceConfigFile(tmp.Name(), target, info != nil)
	if errors.Is(err, syscall.EBUSY) {
		return fmt.Errorf("无法替换配置文件 %s；若使用 Docker 单文件挂载，请改为挂载整个配置目录: %w", target, err)
	}
	return err
}
