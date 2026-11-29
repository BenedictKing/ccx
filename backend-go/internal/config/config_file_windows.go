package config

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ReplaceFileW 保留现有目标的 DACL 等属性，发生合并错误时返回失败。
var replaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

func preserveConfigPermissions(tmp *os.File, info os.FileInfo) error { return nil }

func replaceConfigFile(tmp, target string, existing bool) error {
	if !existing {
		return os.Rename(tmp, target)
	}
	dst, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	src, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	ok, _, err := replaceFileW.Call(uintptr(unsafe.Pointer(dst)), uintptr(unsafe.Pointer(src)), 0, 0, 0, 0)
	if ok == 0 {
		return &os.LinkError{Op: "ReplaceFileW", Old: tmp, New: target, Err: err}
	}
	return nil
}
