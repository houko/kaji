//go:build !js

package welcome

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCollectLeavesAStuckCallBehind(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	start := time.Now()
	got := collect(200*time.Millisecond, Status{Daemon: daemonSilent}, func(_ context.Context, report func(Status)) {
		report(Status{Daemon: daemonRunning})
		// Like a system call, this does not look at the context.
		<-stuck
	})
	if got.Daemon != daemonRunning {
		t.Errorf("status = %+v, want what was known before the call got stuck", got)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s", took)
	}
}

func fleet() Status {
	cpu := 12.0
	return Status{Version: "1.2", DaemonVersion: "1.2", Daemon: daemonRunning, Address: "127.0.0.1:6767", Hosts: sumUp(protocol.PlacementStatus{Hosts: []protocol.PlacementHost{
		{Name: "laptop", Load: &protocol.HostLoad{Running: 3}, Reason: protocol.PlacementCPU},
		{ID: "h1", Name: "build\x1b[31m-server\a", Load: &protocol.HostLoad{Running: 4, CPUPercent: &cpu}, Next: true},
		{ID: "h2", Name: "away", Load: &protocol.HostLoad{Running: 9}, Reason: protocol.PlacementOffline},
	}})}
}

func TestStatesInPlainText(t *testing.T) {
	for _, tt := range []struct {
		name string
		st   Status
		want []string
	}{
		{"running", fleet(), []string{"Daemon running at 127.0.0.1:6767", "2 of 3 online", "7 running", "build-server  CPU 12%"}},
		{"stopped", Status{Daemon: daemonStopped}, []string{"The daemon is not running", "kaji daemon start"}},
		{"silent", Status{Daemon: daemonSilent, Address: "127.0.0.1:6767"}, []string{"The daemon at 127.0.0.1:6767 does not answer", "Check it   kaji status"}},
		{"unreachable", Status{Daemon: daemonUnreachable, Problem: "wrong password"}, []string{"cannot be reached", "wrong password"}},
		{"slow hosts", Status{Daemon: daemonRunning}, []string{"no answer yet"}},
		{"other version", Status{Version: "1", DaemonVersion: "2", Daemon: daemonRunning}, []string{"Version    2  not that of this command"}},
		{"no room", Status{Daemon: daemonRunning, Hosts: &Hosts{Online: 1, Total: 1}}, []string{"1 online", "none has room"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			render(&out, tt.st, terminal{})
			for _, want := range append(tt.want, "kaji run", "kaji ls", "kaji status", "kaji control status", "kaji --help") {
				if !strings.Contains(out.String(), want) {
					t.Errorf("%q is missing in\n%s", want, out.String())
				}
			}
			if bad := regexp.MustCompile(`[^\n -~]`).FindString(out.String()); bad != "" {
				t.Errorf("plain output has %q", bad)
			}
		})
	}
}

func TestWelcomeFitsTheTerminal(t *testing.T) {
	for _, colors := range []palette{noColor, color16, color256, trueColor} {
		for _, width := range []int{20, 44, 64, 80, 200} {
			var out bytes.Buffer
			render(&out, fleet(), terminal{rich: true, width: width, colors: colors})
			for line := range strings.Lines(out.String()) {
				if got := ansi.StringWidth(strings.TrimSuffix(line, "\n")); got > width {
					t.Errorf("%d columns, colors %d: a line is %d wide", width, colors, got)
				}
			}
			if colors == noColor && strings.Contains(out.String(), "\x1b") {
				t.Error("control sequences without colors")
			}
			if mark := strings.Contains(out.String(), "█"); mark != (colors >= color256 && width >= 64) {
				t.Errorf("%d columns, colors %d: mark shown = %v", width, colors, mark)
			}
		}
	}
}

func TestColorsComeFromTheEnvironment(t *testing.T) {
	for _, tt := range []struct {
		env  map[string]string
		want palette
	}{
		{map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}, trueColor},
		{map[string]string{"TERM": "xterm-256color"}, color256},
		{map[string]string{"TERM": "xterm"}, color16},
		{map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor", "NO_COLOR": "1"}, noColor},
	} {
		if got := colorsOf(func(k string) string { return tt.env[k] }); got != tt.want {
			t.Errorf("%v: %d, want %d", tt.env, got, tt.want)
		}
	}
}
