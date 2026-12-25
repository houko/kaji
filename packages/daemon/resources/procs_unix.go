//go:build !windows && !js && !ios && !darwin && !linux

package resources

import (
	"context"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// listProcesses reads every process from the kernel (sysctl and libproc on macOS, /proc on Linux). A process that exits while it is read is skipped; one the daemon's user may not inspect keeps zero CPU time and memory but still links its children into their trees.
func listProcesses(ctx context.Context) ([]procInfo, error) {
	ps, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	procs := make([]procInfo, 0, len(ps))
	for _, p := range ps {
		if p.Pid <= 0 {
			continue
		}
		ppid, err := p.PpidWithContext(ctx)
		if err != nil {
			continue
		}
		created, err := p.CreateTimeWithContext(ctx)
		if err != nil {
			continue
		}
		info := procInfo{PID: int(p.Pid), PPID: int(ppid), Elapsed: max(0, now.Sub(time.UnixMilli(created)))}
		if t, err := p.TimesWithContext(ctx); err == nil {
			info.CPUTime = time.Duration((t.User + t.System) * float64(time.Second))
		}
		if m, err := p.MemoryInfoWithContext(ctx); err == nil {
			info.RSS = m.RSS
		}
		procs = append(procs, info)
	}
	return procs, nil
}
