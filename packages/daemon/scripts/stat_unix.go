//go:build unix && !js

package scripts

import "syscall"

type fileSig struct {
	exists  bool
	size    int64
	modNano int64
	ino     uint64
}

func statFileSig(path string) fileSig {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return fileSig{}
	}
	return fileSig{
		exists:  true,
		size:    st.Size,
		modNano: statMtimeNano(&st),
		ino:     st.Ino,
	}
}
