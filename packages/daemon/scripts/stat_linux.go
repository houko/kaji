//go:build unix && !darwin && !js

package scripts

import "syscall"

func statMtimeNano(st *syscall.Stat_t) int64 {
	return st.Mtim.Nano()
}
