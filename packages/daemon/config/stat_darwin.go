//go:build darwin

package config

import "syscall"

func statFile(path string) fileSig {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return fileSig{}
	}
	return fileSig{
		exists:  true,
		mode:    uint32(st.Mode),
		size:    st.Size,
		modNano: st.Mtimespec.Nano(),
		ino:     st.Ino,
	}
}
