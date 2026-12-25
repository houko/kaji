//go:build darwin || linux

package files

import "golang.org/x/sys/unix"

type fastFileMeta struct {
	exists  bool
	isDir   bool
	size    int64
	modNano int64
}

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
