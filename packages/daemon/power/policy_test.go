//go:build !js

package power

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPmsetParsing(t *testing.T) {
	battery := "Now drawing from 'Battery Power'\n -InternalBattery-0 (id=4653155)\t82%; discharging; 5:21 remaining present: true\n"
	ac := "Now drawing from 'AC Power'\n -InternalBattery-0 (id=4653155)\t100%; charged; 0:00 remaining present: true\n"
	desktop := "Now drawing from 'AC Power'\n"
	if !pmsetOnBattery(battery) || pmsetOnBattery(ac) || pmsetOnBattery(desktop) || pmsetOnBattery("") {
		t.Fatal("pmset -g batt power source misread")
	}
	settings := "System-wide power settings:\nCurrently in use:\n standby              1\n lowpowermode         1\n hibernatemode        3\n"
	if !pmsetLowPowerMode(settings) {
		t.Fatal("lowpowermode 1 not detected")
	}
	if pmsetLowPowerMode("Currently in use:\n lowpowermode         0\n powernap             1\n") || pmsetLowPowerMode("") {
		t.Fatal("lowpowermode 0 read as low power")
	}
}

func TestSysfsConstrained(t *testing.T) {
	write := func(root, rel, content string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	laptop := func(online, status string) string {
		root := t.TempDir()
		write(root, "sys/class/power_supply/AC/type", "Mains")
		write(root, "sys/class/power_supply/AC/online", online)
		write(root, "sys/class/power_supply/BAT0/type", "Battery")
		write(root, "sys/class/power_supply/BAT0/status", status)
		return root
	}
	if !sysfsConstrained(laptop("0", "Discharging")) {
		t.Fatal("a discharging laptop is not constrained")
	}
	if sysfsConstrained(laptop("1", "Charging")) {
		t.Fatal("a laptop on mains is constrained")
	}
	if sysfsConstrained(t.TempDir()) {
		t.Fatal("a desktop without supplies is constrained")
	}
	mouse := t.TempDir()
	write(mouse, "sys/class/power_supply/hid-mouse/type", "Battery")
	write(mouse, "sys/class/power_supply/hid-mouse/scope", "Device")
	write(mouse, "sys/class/power_supply/hid-mouse/status", "Discharging")
	if sysfsConstrained(mouse) {
		t.Fatal("a discharging peripheral battery made the host constrained")
	}
	profile := t.TempDir()
	write(profile, "sys/firmware/acpi/platform_profile", "low-power")
	if !sysfsConstrained(profile) {
		t.Fatal("the low-power platform profile is not constrained")
	}
}
