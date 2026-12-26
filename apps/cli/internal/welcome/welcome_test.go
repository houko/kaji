//go:build !js

package welcome

import (
	"bytes"
	"context"
	"regexp"
	"slices"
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
	return Status{Version: "1.2", DaemonVersion: "1.2", Daemon: daemonRunning, Address: "127.0.0.1:6767", Providers: sortProviders([]protocol.ProviderSnapshotEntry{
		{Provider: "claude", Label: "Claude Code", Enabled: true, Status: protocol.ProviderStatusReady},
		{Provider: "everyapi-claude", Label: "Claude Code (EveryAPI)", Enabled: true, Status: protocol.ProviderStatusReady},
		{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady, CatalogError: "process exited"},
		{Provider: "pi", Label: "Pi", Enabled: true, Status: protocol.ProviderStatusUnavailable},
		{Provider: "off", Label: "Off", Status: protocol.ProviderStatusReady},
		{Provider: "demo", Label: "Demo", Enabled: true, Status: protocol.ProviderStatusReady},
	}), Hosts: sumUp(protocol.PlacementStatus{Hosts: []protocol.PlacementHost{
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
		{"running", fleet(), []string{"Daemon     running at 127.0.0.1:6767", "2 of 3 online, 7 sessions running", "laptop        CPU    -  3 running  CPU full, this computer", "build-server  CPU  12%  4 running  next in line", "away          offline", "2 ready  Claude Code, Claude Code (EveryAPI)", "1 failing  Codex  kaji provider ls"}},
		{"stopped", Status{Daemon: daemonStopped}, []string{"Daemon     not running", "Start it   kaji daemon start"}},
		{"silent", Status{Daemon: daemonSilent, Address: "127.0.0.1:6767"}, []string{"does not answer at 127.0.0.1:6767", "Check it   kaji status"}},
		{"unreachable", Status{Daemon: daemonUnreachable, Problem: "wrong password"}, []string{"cannot be reached", "wrong password"}},
		{"slow hosts", Status{Daemon: daemonRunning}, []string{"Hosts      no answer yet", "Providers  no answer yet"}},
		{"every address", Status{Daemon: daemonRunning, Address: "[::]:6767"}, []string{"running on port 6767"}},
		{"no providers", Status{Daemon: daemonRunning, Providers: &Providers{}}, []string{"none ready", "kaji run --provider claude "}},
		{"only another provider", Status{Daemon: daemonRunning, Providers: &Providers{Ready: []string{"Codex"}, Use: "codex"}}, []string{"kaji run --provider codex "}},
		{"other version", Status{Version: "1", DaemonVersion: "2", Daemon: daemonRunning}, []string{"running, with version 2"}},
		{"no room", Status{Daemon: daemonRunning, Hosts: &Hosts{Online: 1, Total: 1}}, []string{"1 online, 0 sessions running, none has room"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			render(&out, tt.st, terminal{})
			for _, want := range append(tt.want, "kaji run", "kaji ls", "kaji attach", "kaji control status", "kaji --help") {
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
			render(&out, fleet(), terminal{rich: true, width: width, height: 24, colors: colors})
			for line := range strings.Lines(out.String()) {
				if got := ansi.StringWidth(strings.TrimSuffix(line, "\n")); got > width {
					t.Errorf("%d columns, colors %d: a line is %d wide", width, colors, got)
				}
			}
			if colors == noColor && strings.Contains(out.String(), "\x1b") {
				t.Error("control sequences without colors")
			}
			lines := strings.Split(ansi.Strip(out.String()), "\n")
			want := ""
			switch {
			case width >= 80:
				want = margin + strings.TrimRight(largeBanner[0], " ")
			case width >= 44:
				want = margin + strings.TrimRight(smallBanner[0], " ")
			}
			// Without the shadow, the first line is that of the shape.
			got := strings.TrimRight(strings.NewReplacer("█", "#", "╗", " ").Replace(lines[1]), " ")
			if want == "" && strings.Contains(out.String(), "█") || want != "" && got != want {
				t.Errorf("%d columns, colors %d: first line %q, want %q", width, colors, got, want)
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

// The usual new window has 24 lines. The banner must not scroll out of it, whatever the size of the fleet.
func TestWelcomeFitsTheUsualWindow(t *testing.T) {
	st := fleet()
	st.DaemonVersion = "1.3"
	// The longest name that the first command takes.
	st.Providers.Use = "everyapi-antigravity"
	for n := range 40 {
		var out bytes.Buffer
		render(&out, st, terminal{rich: true, width: 80, height: 24, colors: trueColor})
		// The prompt that follows needs the last line.
		if got := strings.Count(out.String(), "\n"); got > 23 {
			t.Fatalf("%d hosts: %d lines", len(st.Hosts.List), got)
		}
		text := ansi.Strip(out.String())
		if !strings.Contains(text, "Give an agent a task\n") {
			t.Fatalf("no explanation beside the first command:\n%s", text)
		}
		if !strings.Contains(text, "build-server") || n == 39 && !regexp.MustCompile(`\+\d\d\n`).MatchString(text) {
			t.Fatalf("%d hosts:\n%s", len(st.Hosts.List), text)
		}
		cpu := 50.0
		st.Hosts.List = append(st.Hosts.List, Host{Name: "another-host", Online: true, CPU: &cpu})
	}
}

func TestBannerRowsAreEqual(t *testing.T) {
	for _, shape := range [][]string{largeBanner, smallBanner} {
		for _, row := range shape {
			if len(row) != len(shape[0]) {
				t.Errorf("%q is %d wide, want %d", row, len(row), len(shape[0]))
			}
		}
		// Every letter has a color of its own in a terminal with 16.
		if got := letterAt(shape, len(shape[0])); got != len(rainbow16)-1 {
			t.Errorf("the last column is in letter %d", got)
		}
	}
}

func TestShadowed(t *testing.T) {
	var got []string
	for _, row := range shadowed([]string{"## ##", "#### ", "## ##"}) {
		got = append(got, string(row))
	}
	want := []string{"██╗██╗", "████╔╝", "██╔██╗", "╚═╝╚═╝"}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
