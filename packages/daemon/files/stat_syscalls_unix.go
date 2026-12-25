//go:build darwin || (linux && !amd64 && !arm64)

package files

import "golang.org/x/sys/unix"

func fastStat(path string) fastFileMeta {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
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
	if err := unix.Lstat(path, &st); err != nil {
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
	for {
		err := unix.Fstatat(fd, name, st, unix.AT_SYMLINK_NOFOLLOW)
		if err != unix.EINTR {
			return err
		}
	}
}

func openAtReadOnly(dirFD int, path string) (int, error) {
	for {
		var (
			fd  int
			err error
		)
		if dirFD == unix.AT_FDCWD {
			fd, err = unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		} else {
			fd, err = unix.Openat(dirFD, path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		}
		if err != unix.EINTR {
			return fd, err
		}
	}
}
