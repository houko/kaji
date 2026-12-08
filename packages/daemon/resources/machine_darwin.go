//go:build darwin && !ios

package resources

import (
	"context"
	"os/exec"
)

// readOnBattery asks pmset for the power source; gopsutil has no battery reading.
func readOnBattery(ctx context.Context) (bool, bool) {
	out, err := runTool(ctx, "pmset", "-g", "batt")
	if err != nil {
		return false, false
	}
	return parsePmsetOnBattery(out)
}

// readIdleSeconds reads the HID idle time from ioreg; gopsutil has no input idle reading.
func readIdleSeconds(ctx context.Context) (int64, bool) {
	out, err := runTool(ctx, "ioreg", "-c", "IOHIDSystem", "-d", "4")
	if err != nil {
		return 0, false
	}
	return parseIoregIdleSeconds(out)
}

// runTool runs a short external command and returns its standard output.
func runTool(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}
