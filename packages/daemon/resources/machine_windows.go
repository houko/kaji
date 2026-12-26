//go:build windows

package resources

import (
	"context"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 calls golang.org/x/sys/windows does not wrap.
var (
	kernel32                    = windows.NewLazySystemDLL("kernel32.dll")
	user32                      = windows.NewLazySystemDLL("user32.dll")
	procGetSystemPowerStatus    = kernel32.NewProc("GetSystemPowerStatus")
	procGetTickCount            = kernel32.NewProc("GetTickCount")
	procK32GetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
	procGetLastInputInfo        = user32.NewProc("GetLastInputInfo")
)

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

func readPowerConcurrent() bool { return false }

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
