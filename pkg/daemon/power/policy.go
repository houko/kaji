//go:build !js

package power

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// constrainedFactor is how much longer background polls wait while the host is on battery or in a low-power mode.
	constrainedFactor = 4
	// policyTTL is how long a power-source reading is reused.
	policyTTL = time.Minute
)

var policy struct {
	mu          sync.Mutex
	at          time.Time
	constrained bool
}

// Constrained reports whether the host runs on battery or in a low-power mode, reading the power source at most once a minute.
func Constrained() bool {
	policy.mu.Lock()
	defer policy.mu.Unlock()
	if policy.at.IsZero() || time.Since(policy.at) >= policyTTL {
		policy.constrained = readConstrained()
		policy.at = time.Now()
	}
	return policy.constrained
}

// StretchInterval returns d, or d times four while the host is Constrained, so PR polls and provider update checks back off on battery.
func StretchInterval(d time.Duration) time.Duration {
	if Constrained() {
		return d * constrainedFactor
	}
	return d
}

// pmsetOnBattery reads `pmset -g batt`, whose first line names the power source ("Now drawing from 'Battery Power'").
func pmsetOnBattery(out string) bool {
	line, _, _ := strings.Cut(out, "\n")
	return strings.Contains(line, "'Battery Power'")
}

// pmsetLowPowerMode reads the lowpowermode setting from `pmset -g`.
func pmsetLowPowerMode(out string) bool {
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 && f[0] == "lowpowermode" {
			return f[1] == "1"
		}
	}
	return false
}

// sysfsConstrained reads Linux power supplies and the ACPI platform profile under root ("/" outside tests): the host is constrained when no mains or USB supply is online while a battery discharges, or when the platform profile is low-power.
func sysfsConstrained(root string) bool {
	if b, err := os.ReadFile(filepath.Join(root, "sys/firmware/acpi/platform_profile")); err == nil && strings.TrimSpace(string(b)) == "low-power" {
		return true
	}
	dirs, _ := filepath.Glob(filepath.Join(root, "sys/class/power_supply/*"))
	read := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(b))
	}
	discharging := false
	for _, dir := range dirs {
		switch read(dir, "type") {
		case "Mains", "USB":
			if read(dir, "online") == "1" {
				return false
			}
		case "Battery":
			if read(dir, "scope") != "Device" && read(dir, "status") == "Discharging" {
				discharging = true
			}
		}
	}
	return discharging
}
