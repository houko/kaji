//go:build linux && (amd64 || arm64)

package files

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

func fstatatZeroAlloc(dirFD int, path string, st *unix.Stat_t, flags int) error {
	if len(path) == 0 || len(path) >= 512 || strings.IndexByte(path, 0) >= 0 {
		for {
			err := unix.Fstatat(dirFD, path, st, flags)
			if err != unix.EINTR {
				return err
			}
		}
	}
	var buf [512]byte
	copy(buf[:], path)
	buf[len(path)] = 0
	for {
		_, _, errno := unix.Syscall6(
			unix.SYS_NEWFSTATAT,
			uintptr(dirFD),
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

func fastStat(path string) fastFileMeta {
	var st unix.Stat_t
	if err := fstatatZeroAlloc(unix.AT_FDCWD, path, &st, 0); err != nil {
		return fastFileMeta{}
	}
	return fastFileMeta{
		exists:  true,
		isDir:   st.Mode&unix.S_IFMT == unix.S_IFDIR,
		size:    st.Size,
		modNano: st.Mtim.Nano(),
	}
}

func fastLstat(path string) fastFileMeta {
	var st unix.Stat_t
	if err := fstatatZeroAlloc(unix.AT_FDCWD, path, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return fastFileMeta{}
	}
	return fastFileMeta{
		exists:  true,
		isDir:   st.Mode&unix.S_IFMT == unix.S_IFDIR,
		size:    st.Size,
		modNano: st.Mtim.Nano(),
	}
}

func fstatatNoFollow(fd int, name string, st *unix.Stat_t) error {
	return fstatatZeroAlloc(fd, name, st, unix.AT_SYMLINK_NOFOLLOW)
}

func openAtReadOnly(dirFD int, path string) (int, error) {
	if len(path) == 0 || len(path) >= 512 || strings.IndexByte(path, 0) >= 0 {
		for {
			fd, err := unix.Openat(dirFD, path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
			if err != unix.EINTR {
				return fd, err
			}
		}
	}
	var buf [512]byte
	copy(buf[:], path)
	buf[len(path)] = 0
	for {
		r1, _, errno := unix.Syscall6(
			unix.SYS_OPENAT,
			uintptr(dirFD),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unix.O_RDONLY|unix.O_CLOEXEC),
			0, 0, 0,
		)
		if errno == unix.EINTR {
			continue
		}
		if errno != 0 {
			return -1, errno
		}
		return int(r1), nil
	}
}
