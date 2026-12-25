//go:build !js

package power

import (
	"bytes"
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
	const key = "lowpowermode"
	off := 0
	for {
		idx := strings.Index(out[off:], key)
		if idx < 0 {
			return false
		}
		pos := off + idx
		// Verify key starts at the beginning of its line (only leading spaces/tabs/CR before it).
		lineOK := true
		for j := pos - 1; j >= 0 && out[j] != '\n'; j-- {
			if out[j] != ' ' && out[j] != '\t' && out[j] != '\r' {
				lineOK = false
				break
			}
		}
		after := pos + len(key)
		if lineOK && after < len(out) && (out[after] == ' ' || out[after] == '\t') {
			i := after + 1
			for i < len(out) && (out[i] == ' ' || out[i] == '\t') {
				i++
			}
			if i < len(out) && out[i] == '1' {
				next := i + 1
				return next == len(out) || out[next] == ' ' || out[next] == '\t' || out[next] == '\r' || out[next] == '\n'
			}
			return false
		}
		off = after
	}
}

// readSmallTrimmed reads a short sysfs attribute into buf and returns the trimmed subslice without allocating a string.
func readSmallTrimmed(path string, buf []byte) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	n, _ := f.Read(buf)
	_ = f.Close()
	if n <= 0 {
		return nil, false
	}
	return bytes.TrimSpace(buf[:n]), true
}

// sysfsConstrained reads Linux power supplies and the ACPI platform profile under root ("/" outside tests): the host is constrained when no mains or USB supply is online while a battery discharges, or when the platform profile is low-power.
func sysfsConstrained(root string) bool {
	var buf [64]byte
	if v, ok := readSmallTrimmed(filepath.Join(root, "sys/firmware/acpi/platform_profile"), buf[:]); ok && string(v) == "low-power" {
		return true
	}
	supplyDir := filepath.Join(root, "sys/class/power_supply")
	entries, err := os.ReadDir(supplyDir)
	if err != nil {
		return false
	}
	discharging := false
	for _, entry := range entries {
		dir := supplyDir + string(filepath.Separator) + entry.Name()
		typ, ok := readSmallTrimmed(dir+string(filepath.Separator)+"type", buf[:])
		if !ok {
			continue
		}
		switch string(typ) {
		case "Mains", "USB":
			if online, ok := readSmallTrimmed(dir+string(filepath.Separator)+"online", buf[:]); ok && string(online) == "1" {
				return false
			}
		case "Battery":
			scope, _ := readSmallTrimmed(dir+string(filepath.Separator)+"scope", buf[:])
			if string(scope) != "Device" {
				if status, ok := readSmallTrimmed(dir+string(filepath.Separator)+"status", buf[:]); ok && string(status) == "Discharging" {
					discharging = true
				}
			}
		}
	}
	return discharging
}
