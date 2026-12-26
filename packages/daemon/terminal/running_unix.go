//go:build unix

package terminal

import (
	"context"

	"github.com/shirou/gopsutil/v4/process"
	"golang.org/x/sys/unix"
)

// inForeground reports whether child is the job that has the terminal. A helper that shares the shell's process group is in front only as long as the shell itself is.
func inForeground(ctx context.Context, shell, child *process.Process) bool {
	own, err := unix.Getpgid(int(shell.Pid))
	if err != nil {
		return false
	}
	job, err := unix.Getpgid(int(child.Pid))
	if err != nil || job == own {
		return false
	}
	front, err := child.ForegroundWithContext(ctx)
	return err == nil && front
}
