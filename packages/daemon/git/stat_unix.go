//go:build darwin || linux

package git

import "golang.org/x/sys/unix"

type fastFileMeta struct {
	exists  bool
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
		size:    st.Size,
		modNano: st.Mtim.Nano(),
	}
}
