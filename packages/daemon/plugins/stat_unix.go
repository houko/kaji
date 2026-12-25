//go:build darwin || linux

package plugins

import "golang.org/x/sys/unix"

func statDirModTime(path string) (modNano int64, isDir bool) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return 0, false
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return 0, false
	}
	return st.Mtim.Nano(), true
}
