//go:build darwin && !ios

package resources

import (
	"context"
	"os"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

const (
	procPIDTaskInfo = 4
	darwinCTLKern   = 1
	darwinKernProc  = 14
	darwinKernAll   = 0
)

// procTaskInfo matches Darwin's struct proc_taskinfo (identical layout on arm64 and amd64).
type procTaskInfo struct {
	VirtualSize      uint64
	ResidentSize     uint64
	TotalUser        uint64
	TotalSystem      uint64
	ThreadsUser      uint64
	ThreadsSystem    uint64
	Policy           int32
	Faults           int32
	Pageins          int32
	CowFaults        int32
	MessagesSent     int32
	MessagesReceived int32
	SyscallsMach     int32
	SyscallsUnix     int32
	Csw              int32
	Threadnum        int32
	Numrunning       int32
	Priority         int32
}

type machTimebaseInfo struct {
	Numer uint32
	Denom uint32
}

var (
	darwinProcOnce  sync.Once
	darwinProcReady bool
	symProcPidInfo  uintptr
	symSysctl       uintptr
	machTimeScale   float64
)

func initDarwinProc() {
	darwinProcOnce.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		pidInfoSym, err := purego.Dlsym(lib, "proc_pidinfo")
		if err != nil || pidInfoSym == 0 {
			return
		}
		tbSym, err := purego.Dlsym(lib, "mach_timebase_info")
		if err != nil || tbSym == 0 {
			return
		}
		symProcPidInfo = pidInfoSym
		if scSym, err := purego.Dlsym(lib, "sysctl"); err == nil {
			symSysctl = scSym
		}
		var tb machTimebaseInfo
		purego.SyscallN(tbSym, uintptr(unsafe.Pointer(&tb)))
		if tb.Denom == 0 {
			machTimeScale = 1.0
		} else {
			machTimeScale = float64(tb.Numer) / float64(tb.Denom)
		}
		darwinProcReady = true
	})
}

type darwinProcScratch struct {
	data        []byte
	mib         [4]int32
	size        uintptr
	ti          procTaskInfo
	pidArgs     [5]uintptr
	scArgs      [6]uintptr
	pidTable    pidMap
	firstChild  []int32
	nextSibling []int32
	visited     []uint64
	stack       []int32
}

var darwinProcPool = sync.Pool{
	New: func() any {
		return &darwinProcScratch{
			data:  make([]byte, 1<<20), // 1 MiB fits ~1600 KinfoProc structs without a size-query round-trip
			stack: make([]int32, 0, 32),
		}
	},
}

func acquireKinfoProcs(sc *darwinProcScratch) ([]unix.KinfoProc, error) {
	if symSysctl == 0 {
		return unix.SysctlKinfoProcSlice("kern.proc.all")
	}
	sc.mib = [4]int32{darwinCTLKern, darwinKernProc, darwinKernAll, 0}
	const kpSize = unsafe.Sizeof(unix.KinfoProc{})
	for attempt := 0; attempt < 4; attempt++ {
		if len(sc.data) < int(kpSize) {
			sc.data = make([]byte, 1<<20)
		}
		sc.size = uintptr(len(sc.data))
		sc.scArgs = [6]uintptr{
			uintptr(unsafe.Pointer(&sc.mib[0])),
			4,
			uintptr(unsafe.Pointer(&sc.data[0])),
			uintptr(unsafe.Pointer(&sc.size)),
			0,
			0,
		}
		r1, _, errno := purego.SyscallN(symSysctl, sc.scArgs[:]...)
		if int32(r1) == 0 {
			n := int(sc.size / kpSize)
			if n == 0 {
				return nil, nil
			}
			return unsafe.Slice((*unix.KinfoProc)(unsafe.Pointer(&sc.data[0])), n), nil
		}
		if errno != uintptr(unix.ENOMEM) {
			return unix.SysctlKinfoProcSlice("kern.proc.all")
		}
		// Query current needed size and grow buffer with headroom.
		sc.size = 0
		sc.scArgs = [6]uintptr{
			uintptr(unsafe.Pointer(&sc.mib[0])),
			4,
			0,
			uintptr(unsafe.Pointer(&sc.size)),
			0,
			0,
		}
		r2, _, _ := purego.SyscallN(symSysctl, sc.scArgs[:]...)
		needed := int(sc.size)
		if int32(r2) != 0 || needed <= len(sc.data) {
			needed = len(sc.data) * 2
		} else {
			needed += needed/4 + int(kpSize)*16
		}
		sc.data = make([]byte, needed)
	}
	return unix.SysctlKinfoProcSlice("kern.proc.all")
}

func fillDarwinTaskInfo(p *procInfo, sc *darwinProcScratch) {
	if !darwinProcReady {
		return
	}
	const tiSize = int32(unsafe.Sizeof(sc.ti))
	sc.pidArgs[0] = uintptr(int32(p.PID))
	sc.pidArgs[1] = procPIDTaskInfo
	sc.pidArgs[2] = 0
	sc.pidArgs[3] = uintptr(unsafe.Pointer(&sc.ti))
	sc.pidArgs[4] = uintptr(tiSize)
	r1, _, _ := purego.SyscallN(symProcPidInfo, sc.pidArgs[:]...)
	if int32(r1) != tiSize {
		return
	}
	p.RSS = sc.ti.ResidentSize
	p.CPUTime = time.Duration(float64(sc.ti.TotalUser+sc.ti.TotalSystem) * machTimeScale)
}

var darwinEUID = uint32(os.Geteuid())

func canInspectDarwinTask(kp *unix.KinfoProc) bool {
	if darwinEUID == 0 {
		return true
	}
	return kp.Eproc.Ucred.Uid == darwinEUID || kp.Eproc.Pcred.P_ruid == darwinEUID || kp.Eproc.Pcred.P_svuid == darwinEUID
}

func kinfoElapsedNano(kp *unix.KinfoProc, nowUnixNano int64) time.Duration {
	startNano := kp.Proc.P_starttime.Sec*1e9 + int64(kp.Proc.P_starttime.Usec)*1000
	if d := nowUnixNano - startNano; d > 0 {
		return time.Duration(d)
	}
	return 0
}

// listProcesses reads every process from the kernel in one kern.proc.all sysctl plus
// proc_pidinfo(PROC_PIDTASKINFO) for inspectable PIDs (skipping cross-UID PIDs that always fail EPERM for non-root).
func listProcesses(ctx context.Context) ([]procInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	initDarwinProc()
	sc := darwinProcPool.Get().(*darwinProcScratch)
	defer darwinProcPool.Put(sc)

	kprocs, err := acquireKinfoProcs(sc)
	if err != nil {
		return nil, err
	}
	nowUnixNano := time.Now().UnixNano()
	procs := make([]procInfo, 0, len(kprocs))
	for i := range kprocs {
		kp := &kprocs[i]
		pid := int(kp.Proc.P_pid)
		if pid <= 0 {
			continue
		}
		info := procInfo{
			PID:     pid,
			PPID:    int(kp.Eproc.Ppid),
			Elapsed: kinfoElapsedNano(kp, nowUnixNano),
		}
		if canInspectDarwinTask(kp) {
			fillDarwinTaskInfo(&info, sc)
		}
		procs = append(procs, info)
	}
	return procs, nil
}

// listProcessesForOwners fetches the process table in a single kern.proc.all sysctl,
// finds only the subtrees rooted at owners, and invokes proc_pidinfo exclusively on
// those owned processes (zero proc_pidinfo calls when there are no owners).
func listProcessesForOwners(ctx context.Context, owners []Owner) ([]procInfo, error) {
	if len(owners) == 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	initDarwinProc()
	sc := darwinProcPool.Get().(*darwinProcScratch)
	defer darwinProcPool.Put(sc)

	kprocs, err := acquireKinfoProcs(sc)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	nowUnixNano := now.UnixNano()
	n := len(kprocs)
	sc.pidTable.reset(n)
	for i := range kprocs {
		pid := kprocs[i].Proc.P_pid
		if pid > 0 {
			sc.pidTable.set(pid, int32(i))
		}
	}
	// Quick check: if none of the requested owner PIDs exist, avoid building child links.
	anyPresent := false
	for _, o := range owners {
		if o.PID > 0 {
			if _, ok := sc.pidTable.get(int32(o.PID)); ok {
				anyPresent = true
				break
			}
		}
	}
	if !anyPresent {
		return nil, nil
	}

	if cap(sc.firstChild) < n {
		sc.firstChild = make([]int32, n)
		sc.nextSibling = make([]int32, n)
	} else {
		sc.firstChild = sc.firstChild[:n]
		sc.nextSibling = sc.nextSibling[:n]
		clear(sc.firstChild)
	}
	firstChild := sc.firstChild
	nextSibling := sc.nextSibling
	for i := range kprocs {
		pid := kprocs[i].Proc.P_pid
		ppid := kprocs[i].Eproc.Ppid
		if pid <= 0 || ppid <= 0 || ppid == pid {
			continue
		}
		if pIdx, ok := sc.pidTable.get(ppid); ok {
			nextSibling[i] = firstChild[pIdx]
			firstChild[pIdx] = int32(i + 1)
		}
	}

	words := (n + 63) / 64
	if cap(sc.visited) < words {
		sc.visited = make([]uint64, words)
	} else {
		sc.visited = sc.visited[:words]
		clear(sc.visited)
	}
	visited := sc.visited
	stack := sc.stack[:0]
	selected := make([]procInfo, 0, len(owners)*4)
	for _, o := range owners {
		if o.PID <= 0 {
			continue
		}
		rIdx, ok := sc.pidTable.get(int32(o.PID))
		if !ok || (visited[rIdx>>6]&(1<<(uint(rIdx)&63))) != 0 {
			continue
		}
		visited[rIdx>>6] |= 1 << (uint(rIdx) & 63)
		kp := &kprocs[rIdx]
		rootElapsed := kinfoElapsedNano(kp, nowUnixNano)
		rootInfo := procInfo{
			PID:     int(kp.Proc.P_pid),
			PPID:    int(kp.Eproc.Ppid),
			Elapsed: rootElapsed,
		}
		// If StartedAt mismatches, include the root so attribute() marks it gone without walking unrelated descendants.
		if !o.StartedAt.IsZero() {
			started := now.Add(-rootElapsed)
			if d := started.Sub(o.StartedAt); d > startSlack || d < -startSlack {
				selected = append(selected, rootInfo)
				continue
			}
		}
		fillDarwinTaskInfo(&rootInfo, sc)
		selected = append(selected, rootInfo)
		stack = append(stack[:0], rIdx)
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			pElapsed := kinfoElapsedNano(&kprocs[cur], nowUnixNano)
			for c1 := firstChild[cur]; c1 != 0; c1 = nextSibling[c1-1] {
				cIdx := c1 - 1
				if (visited[cIdx>>6] & (1 << (uint(cIdx) & 63))) != 0 {
					continue
				}
				ckp := &kprocs[cIdx]
				cElapsed := kinfoElapsedNano(ckp, nowUnixNano)
				if pElapsed > 0 && cElapsed > pElapsed+startSlack {
					continue
				}
				visited[cIdx>>6] |= 1 << (uint(cIdx) & 63)
				cInfo := procInfo{
					PID:     int(ckp.Proc.P_pid),
					PPID:    int(ckp.Eproc.Ppid),
					Elapsed: cElapsed,
				}
				fillDarwinTaskInfo(&cInfo, sc)
				selected = append(selected, cInfo)
				stack = append(stack, cIdx)
			}
		}
	}
	sc.stack = stack[:0]
	return selected, nil
}
