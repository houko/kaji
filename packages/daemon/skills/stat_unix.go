//go:build darwin || (linux && !amd64 && !arm64)

package skills

import "golang.org/x/sys/unix"

type fastStatMeta struct {
	exists  bool
	isDir   bool
	isReg   bool
	size    int64
	modNano int64
}

func statFast(path string) fastStatMeta {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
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
	if err := unix.Lstat(path, &st); err != nil {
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
