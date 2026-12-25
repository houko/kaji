//go:build darwin

package usage

import "syscall"

func statFileMeta(path string) (size, modNano int64, isDir, ok bool) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return 0, 0, false, false
	}
	return st.Size, st.Mtimespec.Nano(), (st.Mode & syscall.S_IFMT) == syscall.S_IFDIR, true
}
