//go:build linux && (amd64 || arm64)

package skills

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

type fastStatMeta struct {
	exists  bool
	isDir   bool
	isReg   bool
	size    int64
	modNano int64
}

func fstatatZeroAlloc(path string, st *unix.Stat_t, flags int) error {
	if len(path) == 0 || len(path) >= 512 || strings.IndexByte(path, 0) >= 0 {
		for {
			err := unix.Fstatat(unix.AT_FDCWD, path, st, flags)
			if err != unix.EINTR {
				return err
			}
		}
	}
	var buf [512]byte
	copy(buf[:], path)
	buf[len(path)] = 0
	atFDCWD := unix.AT_FDCWD
	for {
		_, _, errno := unix.Syscall6(
			unix.SYS_NEWFSTATAT,
			uintptr(atFDCWD),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(st)),
			uintptr(flags),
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

func statFast(path string) fastStatMeta {
	var st unix.Stat_t
	if err := fstatatZeroAlloc(path, &st, 0); err != nil {
		return fastStatMeta{}
	}
	ft := st.Mode & unix.S_IFMT
	return fastStatMeta{
		exists:  true,
		isDir:   ft == unix.S_IFDIR,
		isReg:   ft == unix.S_IFREG,
		size:    st.Size,
		modNano: st.Mtim.Nano(),
	}
}

func lstatFast(path string) fastStatMeta {
	var st unix.Stat_t
	if err := fstatatZeroAlloc(path, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return fastStatMeta{}
	}
	ft := st.Mode & unix.S_IFMT
	return fastStatMeta{
		exists:  true,
		isDir:   ft == unix.S_IFDIR,
		isReg:   ft == unix.S_IFREG,
		size:    st.Size,
		modNano: st.Mtim.Nano(),
	}
}
