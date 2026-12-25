//go:build !js && !ios && !android && !darwin && !linux

package devrelease

import (
	"context"
	"os"
	"path/filepath"

	"github.com/shirou/gopsutil/v4/process"
)

// runningExecutables lists the executables under home of the processes this user may inspect.
func runningExecutables(ctx context.Context, home string) ([]os.FileInfo, error) {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}
	realHome, _ := filepath.EvalSymlinks(home)
	var files []os.FileInfo
	seen := make(map[string]struct{}, 16)
	for _, p := range procs {
		exe, err := p.ExeWithContext(ctx)
		if err != nil || exe == "" {
			continue
		}
		if filepath.IsAbs(exe) && !hasPathPrefix(exe, home) && !hasPathPrefix(exe, realHome) {
			continue
		}
		if _, ok := seen[exe]; ok {
			continue
		}
		seen[exe] = struct{}{}
		if info, err := os.Stat(exe); err == nil {
			files = append(files, info)
		}
	}
	return files, ctx.Err()
}
