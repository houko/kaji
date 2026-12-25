//go:build darwin || (linux && !amd64 && !arm64)

package worktree

import "golang.org/x/sys/unix"

func fstatatNoFollow(fd int, name string, st *unix.Stat_t) error {
	for {
		err := unix.Fstatat(fd, name, st, unix.AT_SYMLINK_NOFOLLOW)
		if err != unix.EINTR {
			return err
		}
	}
}
