//go:build unix

package metadata

import "golang.org/x/sys/unix"

type projectFileSig struct {
	exists  bool
	isDir   bool
	dev     uint64
	ino     uint64
	size    int64
	modSec  int64
	modNsec int64
}

func statProjectFile(path string) projectFileSig {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return projectFileSig{}
	}
	return projectFileSig{
		exists:  true,
		isDir:   (st.Mode & unix.S_IFMT) == unix.S_IFDIR,
		dev:     uint64(st.Dev),
		ino:     uint64(st.Ino),
		size:    st.Size,
		modSec:  int64(st.Mtim.Sec),
		modNsec: int64(st.Mtim.Nsec),
	}
}
