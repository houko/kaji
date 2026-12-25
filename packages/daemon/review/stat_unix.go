//go:build darwin || (linux && !amd64 && !arm64)

package review

import "golang.org/x/sys/unix"

type fastFileMeta struct {
	exists    bool
	isDir     bool
	isRegular bool
	dev       uint64
	ino       uint64
	size      int64
	modNano   int64
}

func fastStat(path string) fastFileMeta {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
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
