//go:build unix

package config

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"syscall"
)

// chownConfigFile 便于测试模拟非 root 进程无法转交属主。
var chownConfigFile = func(f *os.File, uid, gid int) error { return f.Chown(uid, gid) }

func preserveConfigPermissions(tmp *os.File, info os.FileInfo) error {
	old := info.Sys().(*syscall.Stat_t)
	current, err := tmp.Stat()
	if err != nil {
		return err
	}
	newStat := current.Sys().(*syscall.Stat_t)
	if old.Uid != newStat.Uid || old.Gid != newStat.Gid {
		err := chownConfigFile(tmp, int(old.Uid), int(old.Gid))
		if err != nil && !errors.Is(err, fs.ErrPermission) {
			return err
		}
		if err != nil {
			// 非 root 进程无法转交属主：文件归运行用户，尽量保留原属组。
			groupKept := old.Gid == newStat.Gid
			if !groupKept {
				gerr := chownConfigFile(tmp, -1, int(old.Gid))
				if gerr != nil && !errors.Is(gerr, fs.ErrPermission) {
					return gerr
				}
				groupKept = gerr == nil
			}
			log.Printf("[Config-Save] 无法保留配置文件属主 uid=%d（保留属组: %t），保存后归当前运行用户", old.Uid, groupKept)
		}
	}
	return tmp.Chmod(info.Mode().Perm())
}

func replaceConfigFile(tmp, target string, existing bool) error {
	return os.Rename(tmp, target)
}
