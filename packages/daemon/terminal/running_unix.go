//go:build unix

package terminal

import (
	"context"

	"github.com/shirou/gopsutil/v4/process"
	"golang.org/x/sys/unix"
)

// findForegroundChild returns the first child job that owns the terminal. A helper that shares the shell's process group is in front only as long as the shell itself is.
func findForegroundChild(ctx context.Context, shell *process.Process, children []*process.Process) *process.Process {
	if len(children) == 0 {
		return nil
	}
	own, err := unix.Getpgid(int(shell.Pid))
	if err != nil {
		return nil
	}
	for _, child := range children {
		job, err := unix.Getpgid(int(child.Pid))
		if err != nil || job == own {
			continue
		}
		if front, err := child.ForegroundWithContext(ctx); err == nil && front {
			return child
		}
	}
	return nil
}
