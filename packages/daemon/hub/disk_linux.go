//go:build !js && !windows && !darwin

package hub

import "syscall"

func statMtimeSec(st *syscall.Stat_t) int64 {
	return st.Mtim.Sec
}
