package resources

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParsePSDarwin(t *testing.T) {
	procs := parsePS(fixture(t, "ps_darwin.txt"))
	if len(procs) != 6 {
		t.Fatalf("parsed %d processes, want 6 (the malformed line skipped): %+v", len(procs), procs)
	}
	first := procs[0]
	if first.PID != 1 || first.PPID != 0 || first.RSS != 14512*1024 {
		t.Fatalf("first process = %+v", first)
	}
	if want := 2*time.Minute + 41170*time.Millisecond; first.CPUTime != want {
		t.Fatalf("cpu time = %v, want %v", first.CPUTime, want)
	}
	if want := 12*24*time.Hour + 3*time.Hour + 22*time.Minute + 10*time.Second; first.Elapsed != want {
		t.Fatalf("elapsed = %v, want %v", first.Elapsed, want)
	}
	if procs[2].PID != 5001 || procs[2].CPUTime != 12*time.Minute+3500*time.Millisecond || procs[2].Elapsed != 10*time.Minute {
		t.Fatalf("process 5001 = %+v", procs[2])
	}
}

func TestParsePSLinux(t *testing.T) {
	procs := parsePS(fixture(t, "ps_linux.txt"))
	if len(procs) != 3 {
		t.Fatalf("parsed %d processes, want 3", len(procs))
	}
	if p := procs[2]; p.PID != 901 || p.PPID != 900 || p.CPUTime != time.Hour || p.Elapsed != 4*time.Minute+59*time.Second {
		t.Fatalf("process 901 = %+v", p)
	}
	if procs[0].Elapsed != 3*24*time.Hour+time.Hour+2*time.Minute+3*time.Second {
		t.Fatalf("init elapsed = %v", procs[0].Elapsed)
	}
}

func TestParseClockRejectsMalformed(t *testing.T) {
	for _, s := range []string{"", "12", "a:b", "1:2:3:4", "-1:00", "x-01:00"} {
		if _, ok := parseClock(s); ok {
			t.Errorf("parseClock(%q) accepted a malformed value", s)
		}
	}
	if d, ok := parseClock("75:00.25"); !ok || d != 75*time.Minute+250*time.Millisecond {
		t.Errorf("minutes past an hour: %v %v", d, ok)
	}
}

func TestParseVMStatAvailable(t *testing.T) {
	got, ok := parseVMStatAvailable(fixture(t, "vm_stat.txt"))
	if want := uint64(12000+300000+8000) * 16384; !ok || got != want {
		t.Fatalf("available = %d %v, want %d", got, ok, want)
	}
	if _, ok := parseVMStatAvailable("Pages active: 10."); ok {
		t.Fatal("missing free and inactive pages must not produce a value")
	}
}

func TestParseTopCPUBusyUsesLastSample(t *testing.T) {
	got, ok := parseTopCPUBusy(fixture(t, "top.txt"))
	if !ok || got < 29.99 || got > 30.01 {
		t.Fatalf("busy = %v %v, want 30 from the second sample", got, ok)
	}
	if _, ok := parseTopCPUBusy("Processes: 1 total"); ok {
		t.Fatal("output without a CPU line must not produce a value")
	}
}

func TestParseMeminfo(t *testing.T) {
	total, avail, ok := parseMeminfo(fixture(t, "meminfo.txt"))
	if !ok || total != 32768000*1024 || avail != 16384000*1024 {
		t.Fatalf("meminfo = %d %d %v", total, avail, ok)
	}
	if _, _, ok := parseMeminfo("MemTotal: 100 kB\n"); ok {
		t.Fatal("a kernel without MemAvailable must not produce a value")
	}
}

func TestParseIoregIdleSeconds(t *testing.T) {
	if got, ok := parseIoregIdleSeconds(fixture(t, "ioreg.txt")); !ok || got != 42 {
		t.Fatalf("idle = %d %v, want 42", got, ok)
	}
	if _, ok := parseIoregIdleSeconds("+-o IOHIDSystem"); ok {
		t.Fatal("output without HIDIdleTime must not produce a value")
	}
}

func TestParsePmsetOnBattery(t *testing.T) {
	cases := map[string][2]bool{
		"Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1)\t80%; discharging": {true, true},
		"Now drawing from 'AC Power'\n": {false, true},
		"":                              {false, false},
	}
	for in, want := range cases {
		got, ok := parsePmsetOnBattery(in)
		if got != want[0] || ok != want[1] {
			t.Errorf("parsePmsetOnBattery(%q) = %v %v, want %v", in, got, ok, want)
		}
	}
}

func TestParseProcStatAndBusy(t *testing.T) {
	a, ok1 := parseProcStat("cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 2 3 4\n")
	b, ok2 := parseProcStat("cpu  200 0 200 800 100 0 0 0 0 0\n")
	if !ok1 || !ok2 {
		t.Fatal("parse failed")
	}
	if busy, ok := b.busyPercentSince(a); !ok || busy < 66.6 || busy > 66.7 {
		t.Fatalf("busy = %v %v, want 66.7", busy, ok)
	}
	if _, ok := a.busyPercentSince(b); ok {
		t.Fatal("counters going backwards must not produce a value")
	}
}

func TestParseLoadavg(t *testing.T) {
	if v, ok := parseLoadavg("1.25 0.80 0.50 2/512 12345\n"); !ok || v != 1.25 {
		t.Fatalf("load = %v %v", v, ok)
	}
	if _, ok := parseLoadavg(""); ok {
		t.Fatal("empty loadavg must not produce a value")
	}
}

func TestOnBatteryFromSupplies(t *testing.T) {
	cases := []struct {
		name     string
		supplies []powerSupply
		want     bool
	}{
		{"desktop without battery", []powerSupply{{Type: "Mains", Online: "0"}}, false},
		{"laptop on AC", []powerSupply{{Type: "Mains", Online: "1"}, {Type: "Battery", Status: "Charging"}}, false},
		{"laptop unplugged", []powerSupply{{Type: "Mains", Online: "0"}, {Type: "Battery", Status: "Not charging"}}, true},
		{"discharging battery", []powerSupply{{Type: "USB", Online: "1"}, {Type: "Battery", Status: "Discharging"}}, true},
	}
	for _, c := range cases {
		if got := onBatteryFromSupplies(c.supplies); got != c.want {
			t.Errorf("%s: on battery = %v, want %v", c.name, got, c.want)
		}
	}
}
