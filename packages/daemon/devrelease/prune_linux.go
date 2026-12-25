//go:build linux && !android

package devrelease

import (
	"context"
	"os"
	"path/filepath"
)

func isAllASCIIUnsigned(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// runningExecutables lists the executables under home of the processes this user may inspect.
func runningExecutables(ctx context.Context, home string) ([]os.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open("/proc")
	if err != nil {
		return nil, err
	}
	names, err := f.Readdirnames(-1)
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	realHome, _ := filepath.EvalSymlinks(home)
	var files []os.FileInfo
	var seen map[string]struct{}
	for i, name := range names {
		if i&63 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if !isAllASCIIUnsigned(name) {
			continue
		}
		exe, err := os.Readlink("/proc/" + name + "/exe")
		if err != nil || exe == "" {
			continue
		}
		if filepath.IsAbs(exe) && !hasPathPrefix(exe, home) && !hasPathPrefix(exe, realHome) {
			continue
		}
		if seen == nil {
			seen = make(map[string]struct{}, 4)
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
