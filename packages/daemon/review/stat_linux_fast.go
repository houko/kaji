//go:build linux && (amd64 || arm64)

package review

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

type fastFileMeta struct {
	exists    bool
	isDir     bool
	isRegular bool
	dev       uint64
	ino       uint64
	size      int64
	modNano   int64
}

func statAtZeroAlloc(path string, st *unix.Stat_t) error {
	if len(path) == 0 || len(path) >= 512 || strings.IndexByte(path, 0) >= 0 {
		return unix.Stat(path, st)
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
			0, 0, 0,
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

func fastStat(path string) fastFileMeta {
	var st unix.Stat_t
	if err := statAtZeroAlloc(path, &st); err != nil {
		return fastFileMeta{}
	}
	mode := st.Mode & unix.S_IFMT
	return fastFileMeta{
		exists:    true,
		isDir:     mode == unix.S_IFDIR,
		isRegular: mode == unix.S_IFREG,
		dev:       uint64(st.Dev),
		ino:       uint64(st.Ino),
		size:      st.Size,
		modNano:   st.Mtim.Nano(),
	}
}
