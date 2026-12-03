//go:build darwin

package resources

import (
	"context"
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// readCPUBusy samples macOS CPU use with top over one second; the kernel's tick counters are not reachable without cgo.
func readCPUBusy(ctx context.Context) (float64, bool) {
	out, err := runTool(ctx, "top", "-l", "2", "-n", "0", "-s", "1")
	if err != nil {
		return 0, false
	}
	return parseTopCPUBusy(out)
}

// readLoad1 decodes the kernel's struct loadavg (three fixed-point values followed by their scale).
func readLoad1() (float64, bool) {
	b, err := unix.SysctlRaw("vm.loadavg")
	if err != nil || len(b) < 24 {
		return 0, false
	}
	scale := binary.LittleEndian.Uint64(b[16:24])
	if scale == 0 {
		return 0, false
	}
	return float64(binary.LittleEndian.Uint32(b[0:4])) / float64(scale), true
}

func readMemory(ctx context.Context) (total, available uint64, ok bool) {
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil || total == 0 {
		return 0, 0, false
	}
	out, err := runTool(ctx, "vm_stat")
	if err != nil {
		return 0, 0, false
	}
	available, ok = parseVMStatAvailable(out)
	return total, min(available, total), ok
}

func readOnBattery(ctx context.Context) (bool, bool) {
	out, err := runTool(ctx, "pmset", "-g", "batt")
	if err != nil {
		return false, false
	}
	return parsePmsetOnBattery(out)
}

func readIdleSeconds(ctx context.Context) (int64, bool) {
	out, err := runTool(ctx, "ioreg", "-c", "IOHIDSystem", "-d", "4")
	if err != nil {
		return 0, false
	}
	return parseIoregIdleSeconds(out)
}
