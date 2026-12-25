//go:build linux && (amd64 || arm64)

package worktree

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

func fstatatNoFollow(fd int, name string, st *unix.Stat_t) error {
	if len(name) == 0 || len(name) >= 256 || strings.IndexByte(name, 0) >= 0 {
		for {
			err := unix.Fstatat(fd, name, st, unix.AT_SYMLINK_NOFOLLOW)
			if err != unix.EINTR {
				return err
			}
		}
	}
	var buf [256]byte
	copy(buf[:], name)
	buf[len(name)] = 0
	for {
		_, _, errno := unix.Syscall6(
			unix.SYS_NEWFSTATAT,
			uintptr(fd),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(st)),
			uintptr(unix.AT_SYMLINK_NOFOLLOW),
			0, 0,
		)
		if errno == unix.EINTR {
			continue
		}
		if errno != 0 {
			return errno
		}
		return nil
	}
}
