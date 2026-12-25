//go:build linux

package resources

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

func readPowerConcurrent() bool { return false }

func readOnBattery(context.Context) (bool, bool) {
	dirs, err := filepath.Glob("/sys/class/power_supply/*")
	if err != nil {
		return false, false
	}
	read := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(b))
	}
	supplies := make([]powerSupply, 0, len(dirs))
	for _, dir := range dirs {
		supplies = append(supplies, powerSupply{Type: read(dir, "type"), Online: read(dir, "online"), Status: read(dir, "status")})
	}
	return onBatteryFromSupplies(supplies), true
}

// readIdleSeconds has no display-server-independent source on Linux: X11 and Wayland each keep their own input idle time, and a headless daemon may run with neither.
func readIdleSeconds(context.Context) (int64, bool) { return 0, false }
