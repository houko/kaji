package resources

import (
	"strconv"
	"strings"
	"time"
)

// parsePmsetOnBattery reads `pmset -g batt`: the first line names the power source.
func parsePmsetOnBattery(out string) (bool, bool) {
	switch {
	case strings.Contains(out, "'Battery Power'"):
		return true, true
	case strings.Contains(out, "'AC Power'"), strings.Contains(out, "'UPS Power'"):
		return false, true
	}
	return false, false
}

// parseIoregIdleSeconds reads HIDIdleTime (nanoseconds since the last keyboard or mouse input) from `ioreg -c IOHIDSystem`.
func parseIoregIdleSeconds(out string) (int64, bool) {
	const prefix = `"HIDIdleTime" = `
	i := strings.Index(out, prefix)
	if i < 0 {
		return 0, false
	}
	s := out[i+len(prefix):]
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '\r' || s[start] == '\n') {
		start++
	}
	end := start
	for end < len(s) && s[end] != ' ' && s[end] != '\t' && s[end] != '\r' && s[end] != '\n' {
		end++
	}
	if start == end {
		return 0, false
	}
	ns, err := strconv.ParseInt(s[start:end], 10, 64)
	if err != nil || ns < 0 {
		return 0, false
	}
	return ns / int64(time.Second), true
}

// powerSupply is one entry of Linux /sys/class/power_supply.
type powerSupply struct {
	Type   string // "Mains" | "Battery" | "USB" | ...
	Online string // "1" when a mains or USB supply is connected
	Status string // battery "Charging" | "Discharging" | "Full" | ...
}

// onBatteryFromSupplies reports whether the machine runs on battery: a battery is discharging, or batteries exist and no external supply is online. A machine without a battery is never on battery.
func onBatteryFromSupplies(supplies []powerSupply) bool {
	hasBattery, external := false, false
	for _, s := range supplies {
		switch s.Type {
		case "Battery":
			hasBattery = true
			if strings.EqualFold(s.Status, "Discharging") {
				return true
			}
		default:
			if strings.TrimSpace(s.Online) == "1" {
				external = true
			}
		}
	}
	return hasBattery && !external
}
