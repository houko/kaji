//go:build !js

package power

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// constrainedFactor is how much longer background polls wait while the host is on battery or in a low-power mode.
	constrainedFactor = 4
	// policyTTL is how long a power-source reading is reused.
	policyTTL = time.Minute
)

var policy struct {
	expiresNano atomic.Int64
	constrained atomic.Bool
	mu          sync.Mutex
}

// Constrained reports whether the host runs on battery or in a low-power mode, reading the power source at most once a minute.
func Constrained() bool {
	now := time.Now().UnixNano()
	if exp := policy.expiresNano.Load(); exp != 0 && now < exp {
		return policy.constrained.Load()
	}
	policy.mu.Lock()
	defer policy.mu.Unlock()
	now = time.Now().UnixNano()
	if exp := policy.expiresNano.Load(); exp != 0 && now < exp {
		return policy.constrained.Load()
	}
	c := readConstrained()
	policy.constrained.Store(c)
	policy.expiresNano.Store(time.Now().Add(policyTTL).UnixNano())
	return c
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
	for rest := out; rest != ""; {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		line = strings.TrimLeft(line, " \t\r")
		if !strings.HasPrefix(line, "lowpowermode") {
			continue
		}
		tail := line[len("lowpowermode"):]
		if len(tail) == 0 || (tail[0] != ' ' && tail[0] != '\t') {
			continue
		}
		tail = strings.TrimLeft(tail, " \t")
		val, _, _ := strings.Cut(tail, " ")
		val, _, _ = strings.Cut(val, "\t")
		return strings.TrimRight(val, "\r") == "1"
	}
	return false
}

// readSmallFile reads a short sysfs attribute without allocating per-read growth buffers.
func readSmallFile(path string, buf []byte) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	n, _ := f.Read(buf)
	_ = f.Close()
	if n <= 0 {
		return "", false
	}
	return strings.TrimSpace(string(buf[:n])), true
}

// sysfsConstrained reads Linux power supplies and the ACPI platform profile under root ("/" outside tests): the host is constrained when no mains or USB supply is online while a battery discharges, or when the platform profile is low-power.
func sysfsConstrained(root string) bool {
	var buf [64]byte
	if v, ok := readSmallFile(filepath.Join(root, "sys/firmware/acpi/platform_profile"), buf[:]); ok && v == "low-power" {
		return true
	}
	supplyDir := filepath.Join(root, "sys/class/power_supply")
	entries, err := os.ReadDir(supplyDir)
	if err != nil {
		return false
	}
	discharging := false
	for _, entry := range entries {
		dir := filepath.Join(supplyDir, entry.Name())
		typ, ok := readSmallFile(filepath.Join(dir, "type"), buf[:])
		if !ok {
			continue
		}
		switch typ {
		case "Mains", "USB":
			if online, ok := readSmallFile(filepath.Join(dir, "online"), buf[:]); ok && online == "1" {
				return false
			}
		case "Battery":
			scope, _ := readSmallFile(filepath.Join(dir, "scope"), buf[:])
			if scope != "Device" {
				if status, ok := readSmallFile(filepath.Join(dir, "status"), buf[:]); ok && status == "Discharging" {
					discharging = true
				}
			}
		}
	}
	return discharging
}
