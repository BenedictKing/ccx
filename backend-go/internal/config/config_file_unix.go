//go:build unix

package config

import (
	"os"
	"syscall"
)

func preserveConfigPermissions(tmp *os.File, info os.FileInfo) error {
	old := info.Sys().(*syscall.Stat_t)
	current, err := tmp.Stat()
	if err != nil {
		return err
	}
	newStat := current.Sys().(*syscall.Stat_t)
	if old.Uid != newStat.Uid || old.Gid != newStat.Gid {
		if err := tmp.Chown(int(old.Uid), int(old.Gid)); err != nil {
			return err
		}
	}
	return tmp.Chmod(info.Mode().Perm())
}

func replaceConfigFile(tmp, target string, existing bool) error {
	return os.Rename(tmp, target)
}
