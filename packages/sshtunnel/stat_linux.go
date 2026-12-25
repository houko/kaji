//go:build unix && !darwin

package sshtunnel

import "syscall"

func statSnapshot(p string) watchedStat {
	var st syscall.Stat_t
	if err := syscall.Stat(p, &st); err != nil {
		return watchedStat{path: p, exists: false}
	}
	return watchedStat{
		path:    p,
		exists:  true,
		modNano: st.Mtim.Nano(),
		size:    st.Size,
		ino:     st.Ino,
	}
}
