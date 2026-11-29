package config

import (
	"bytes"
	"encoding/binary"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Darwin 通过 ATTR_CMN_EXTENDED_SECURITY 返回完整、有序的 ACL，包括继承位和 UUID。
func copyConfigACL(source, destination string) error {
	attrs := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	acl, err := readConfigACL(source, &attrs)
	if err != nil {
		return err
	}
	inherited, err := readConfigACL(destination, &attrs)
	if err != nil {
		return err
	}
	if bytes.Equal(acl, inherited) {
		return nil
	}
	if len(acl) == 8 {
		// getattrlist 对无 ACL 的文件仅返回空 attrreference。setattrlist 清除
		// 继承授权时则需要 sys/kauth.h 定义的带 KAUTH_FILESEC_NOACL 的 kauth_filesec。
		const filesecSize = 4 + 16 + 16 + 4 + 4 // magic、属主 UUID、属组 UUID、条目数、flags
		acl = make([]byte, 8+filesecSize)
		binary.NativeEndian.PutUint32(acl, 8) // attrreference 到 filesec 的相对偏移
		binary.NativeEndian.PutUint32(acl[4:], filesecSize)
		binary.NativeEndian.PutUint32(acl[8:], 0x012cc16d) // KAUTH_FILESEC_MAGIC
		binary.NativeEndian.PutUint32(acl[8+4+16+16:], ^uint32(0))
	}
	if err := unix.Setattrlist(destination, &attrs, acl, unix.FSOPT_NOFOLLOW); err != nil {
		return &os.PathError{Op: "setattrlist ACL", Path: destination, Err: err}
	}
	return nil
}

func readConfigACL(path string, attrs *unix.Attrlist) ([]byte, error) {
	name, err := unix.BytePtrFromString(path)
	if err != nil {
		return nil, err
	}
	// x/sys 提供 setattrlist，但没有 getattrlist 的 Go 封装。直接调用不依赖 cgo。
	buf := make([]byte, 256)
	for {
		_, _, errno := syscall.Syscall6(unix.SYS_GETATTRLIST, uintptr(unsafe.Pointer(name)),
			uintptr(unsafe.Pointer(attrs)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
			unix.FSOPT_NOFOLLOW|unix.FSOPT_REPORT_FULLSIZE, 0)
		if errno != 0 {
			return nil, &os.PathError{Op: "getattrlist ACL", Path: path, Err: errno}
		}
		size := int(binary.NativeEndian.Uint32(buf))
		if size < 4+8 { // 总长度和 attrreference
			return nil, &os.PathError{Op: "getattrlist ACL", Path: path, Err: syscall.EINVAL}
		}
		if size <= len(buf) {
			return buf[4:size], nil
		}
		buf = make([]byte, size)
	}
}
