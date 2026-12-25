//go:build darwin && !ios

package devrelease

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/shirou/gopsutil/v4/process"
)

const darwinProcPIDPathInfoMaxSize = 4096

var (
	darwinLibProcOnce  sync.Once
	darwinLibProcOK    bool
	procListAllPIDsSym uintptr
	procPIDPathSym     uintptr
)

func initDarwinLibProc() bool {
	darwinLibProcOnce.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			return
		}
		listSym, err := purego.Dlsym(lib, "proc_listallpids")
		if err != nil || listSym == 0 {
			return
		}
		pathSym, err := purego.Dlsym(lib, "proc_pidpath")
		if err != nil || pathSym == 0 {
			return
		}
		procListAllPIDsSym = listSym
		procPIDPathSym = pathSym
		darwinLibProcOK = true
	})
	return darwinLibProcOK
}

func hasPathPrefixBytes(path, dir []byte) bool {
	if len(dir) == 0 || len(path) < len(dir) || !bytes.HasPrefix(path, dir) {
		return false
	}
	return len(path) == len(dir) || path[len(dir)] == '/'
}

// runningExecutables lists the executables under home of the processes this user may inspect.
// On macOS it resolves libSystem's proc_listallpids and proc_pidpath symbols once and invokes them
// via purego.SyscallN with a reusable buffer, avoiding per-PID dlopen/dlsym, reflection, and heap allocations.
func runningExecutables(ctx context.Context, home string) ([]os.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !initDarwinLibProc() {
		return runningExecutablesFallback(ctx, home)
	}
	r1, _, _ := purego.SyscallN(procListAllPIDsSym, 0, 0)
	n := int(int32(r1))
	if n <= 0 {
		return runningExecutablesFallback(ctx, home)
	}
	pids := make([]int32, n+64)
	r1, _, _ = purego.SyscallN(procListAllPIDsSym, uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)*4))
	runtime.KeepAlive(pids)
	count := int(int32(r1))
	if count <= 0 {
		return runningExecutablesFallback(ctx, home)
	}
	if count > len(pids) {
		count = len(pids)
	}

	realHome, _ := filepath.EvalSymlinks(home)
	homeBytes := []byte(home)
	var realHomeBytes []byte
	if realHome != "" && realHome != home {
		realHomeBytes = []byte(realHome)
	}

	var pathBuf [darwinProcPIDPathInfoMaxSize]byte
	var args [3]uintptr
	args[2] = darwinProcPIDPathInfoMaxSize
	var files []os.FileInfo
	var seen map[string]struct{}

	for i, pid := range pids[:count] {
		if i&63 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if pid <= 0 {
			continue
		}
		args[0] = uintptr(pid)
		args[1] = uintptr(unsafe.Pointer(&pathBuf[0]))
		r1, _, _ := purego.SyscallN(procPIDPathSym, args[:]...)
		runtime.KeepAlive(&pathBuf)
		length := int(int32(r1))
		if length <= 0 {
			continue
		}
		if length > len(pathBuf) {
			length = len(pathBuf)
		}
		exeBytes := pathBuf[:length]
		if nul := bytes.IndexByte(exeBytes, 0); nul >= 0 {
			exeBytes = exeBytes[:nul]
		}
		if len(exeBytes) == 0 {
			continue
		}
		if exeBytes[0] == '/' && !hasPathPrefixBytes(exeBytes, homeBytes) && !hasPathPrefixBytes(exeBytes, realHomeBytes) {
			continue
		}
		exe := string(exeBytes)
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

func runningExecutablesFallback(ctx context.Context, home string) ([]os.FileInfo, error) {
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
