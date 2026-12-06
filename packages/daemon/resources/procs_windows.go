//go:build windows

package resources

import (
	"context"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

// listProcesses walks one toolhelp snapshot and reads each process's times and working set; processes the daemon's user may not open keep zero usage. gopsutil is not used here: its Windows Ppid takes a fresh toolhelp snapshot of every process for each PID, which makes a full listing quadratic.
func listProcesses(context.Context) ([]procInfo, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	now := time.Now()
	var procs []procInfo
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if entry.ProcessID == 0 {
			continue
		}
		p := procInfo{PID: int(entry.ProcessID), PPID: int(entry.ParentProcessID)}
		readProcessUsage(&p, now)
		procs = append(procs, p)
	}
	return procs, nil
}

func readProcessUsage(p *procInfo, now time.Time) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.PID))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) == nil {
		// Kernel and user times count 100ns intervals.
		p.CPUTime = time.Duration(filetimeTicks(kernel)+filetimeTicks(user)) * 100
		p.Elapsed = now.Sub(time.Unix(0, created.Nanoseconds()))
	}
	mc := processMemoryCounters{CB: uint32(unsafe.Sizeof(processMemoryCounters{}))}
	if r, _, _ := procK32GetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mc)), uintptr(mc.CB)); r != 0 {
		p.RSS = uint64(mc.WorkingSetSize)
	}
}

func filetimeTicks(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}
