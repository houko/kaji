//go:build windows

package resources

import (
	"context"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 calls golang.org/x/sys/windows does not wrap.
var (
	kernel32                    = windows.NewLazySystemDLL("kernel32.dll")
	user32                      = windows.NewLazySystemDLL("user32.dll")
	procGetSystemTimes          = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx    = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemPowerStatus    = kernel32.NewProc("GetSystemPowerStatus")
	procGetTickCount            = kernel32.NewProc("GetTickCount")
	procK32GetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
	procGetLastInputInfo        = user32.NewProc("GetLastInputInfo")
)

// cpuSampleWindow is how long readCPUBusy waits between its two GetSystemTimes readings.
const cpuSampleWindow = 250 * time.Millisecond

func filetimeTicks(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

func readSystemTimes() (cpuTicks, bool) {
	var idle, kernel, user windows.Filetime
	r, _, _ := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if r == 0 {
		return cpuTicks{}, false
	}
	// Kernel time already includes idle time.
	return cpuTicks{idle: filetimeTicks(idle), total: filetimeTicks(kernel) + filetimeTicks(user)}, true
}

func readCPUBusy(ctx context.Context) (float64, bool) {
	first, ok := readSystemTimes()
	if !ok {
		return 0, false
	}
	select {
	case <-ctx.Done():
		return 0, false
	case <-time.After(cpuSampleWindow):
	}
	second, ok := readSystemTimes()
	if !ok {
		return 0, false
	}
	return second.busyPercentSince(first)
}

// readLoad1 reports nothing: Windows keeps no load average.
func readLoad1() (float64, bool) { return 0, false }

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

// readMemory uses GlobalMemoryStatusEx, whose available memory includes the standby (reclaimable cache) list.
func readMemory(context.Context) (total, available uint64, ok bool) {
	ms := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r == 0 {
		return 0, 0, false
	}
	return ms.TotalPhys, ms.AvailPhys, ms.TotalPhys > 0
}

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

func readOnBattery(context.Context) (bool, bool) {
	var ps systemPowerStatus
	if r, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&ps))); r == 0 {
		return false, false
	}
	switch ps.ACLineStatus {
	case 0:
		return true, true
	case 1:
		return false, true
	}
	return false, false
}

type lastInputInfo struct {
	Size uint32
	Time uint32
}

func readIdleSeconds(context.Context) (int64, bool) {
	info := lastInputInfo{Size: uint32(unsafe.Sizeof(lastInputInfo{}))}
	if r, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		return 0, false
	}
	now, _, _ := procGetTickCount.Call()
	// Both are milliseconds since boot that wrap every 49.7 days; unsigned subtraction handles the wrap.
	return int64(uint32(now)-info.Time) / 1000, true
}
