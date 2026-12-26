package terminal

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestActivityTrackerTransitions(t *testing.T) {
	var a activityTracker
	if a.snapshot() != nil {
		t.Fatal("a new tracker is unknown")
	}
	if !a.set(protocol.TerminalActivityWorking) || a.state != protocol.TerminalActivityWorking || a.reason != "" {
		t.Fatalf("working: %+v", a)
	}
	// working -> idle records finished attention.
	if !a.set(protocol.TerminalActivityIdle) || a.reason != protocol.TerminalAttentionFinished {
		t.Fatalf("finished: %+v", a)
	}
	// A later idle keeps the finished attention.
	if a.set(protocol.TerminalActivityIdle) || a.reason != protocol.TerminalAttentionFinished {
		t.Fatalf("idle after finished: %+v", a)
	}
	if !a.clearAttention() || a.reason != "" || a.state != protocol.TerminalActivityIdle {
		t.Fatalf("clear: %+v", a)
	}
	if a.clearAttention() {
		t.Fatal("clearing twice reports no change")
	}
	if !a.set(activityAttention) || a.state != protocol.TerminalActivityIdle || a.reason != protocol.TerminalAttentionNeedsInput {
		t.Fatalf("needs input: %+v", a)
	}
	snap := a.snapshot()
	if snap == nil || snap.AttentionReason != protocol.TerminalAttentionNeedsInput || snap.ChangedAt == 0 {
		t.Fatalf("snapshot: %+v", snap)
	}
}

// A prompt that was answered in the middle of a turn must not hide that the turn goes on, or that it finished.
func TestActivityTrackerGoesOnAfterAPrompt(t *testing.T) {
	var a activityTracker
	a.set(protocol.TerminalActivityWorking)
	a.set(activityAttention)
	if !a.set(protocol.TerminalActivityWorking) || a.state != protocol.TerminalActivityWorking || a.reason != "" {
		t.Fatalf("after the answer: %+v", a)
	}
	if !a.set(protocol.TerminalActivityIdle) || a.reason != protocol.TerminalAttentionFinished {
		t.Fatalf("after the turn: %+v", a)
	}
}

func TestActivityTrackerInterrupt(t *testing.T) {
	var a activityTracker
	if a.interrupt() {
		t.Fatal("interrupt while unknown changes nothing")
	}
	a.set(protocol.TerminalActivityWorking)
	if !a.interrupt() || a.snapshot() != nil {
		t.Fatalf("interrupt while working goes back to unknown: %+v", a)
	}
	if !isInterruptInput([]byte{0x03}) || !isInterruptInput([]byte{0x1b}) || isInterruptInput([]byte("\x1b[A")) || isInterruptInput([]byte("c")) {
		t.Fatal("isInterruptInput matches exactly Ctrl-C and Escape")
	}
}

func TestHookStateToActivity(t *testing.T) {
	cases := map[string]string{
		protocol.HookActivityRunning:    protocol.TerminalActivityWorking,
		protocol.HookActivityIdle:       protocol.TerminalActivityIdle,
		protocol.HookActivityNeedsInput: activityAttention,
	}
	for in, want := range cases {
		if got, ok := hookStateToActivity(in); !ok || got != want {
			t.Errorf("hookStateToActivity(%q) = %q, %v", in, got, ok)
		}
	}
	if _, ok := hookStateToActivity("bogus"); ok {
		t.Error("unknown hook states are rejected")
	}
}

func TestOSCScannerAcrossChunks(t *testing.T) {
	var titles []string
	var markers []string
	s := oscScanner{
		onTitle: func(title string) { titles = append(titles, title) },
		onCommand: func(marker byte, code *int) {
			m := string(marker)
			if code != nil {
				m += ":" + strings.Repeat("x", *code)
			}
			markers = append(markers, m)
		},
	}
	stream := "plain\x1b]2;~/src\x07\x1b]633;A\x07$ ls\r\n\x1b]633;B\x07\x1b]633;C\x07\x1b]2;ls -la\x1b\\out\x1b]633;D;2\x07\x1b]633;D;oops\x07\x1b]0;multi\nline\x07"
	for i := 0; i < len(stream); i += 3 {
		s.write([]byte(stream[i:min(i+3, len(stream))]))
	}
	if got := strings.Join(titles, "|"); got != "~/src|ls -la|multi" {
		t.Fatalf("titles = %q", got)
	}
	if got := strings.Join(markers, ","); got != "A,B,C,D:xx" {
		t.Fatalf("markers = %q", got)
	}
}

func TestOSCScannerSkipsOversizedPayload(t *testing.T) {
	called := false
	s := oscScanner{onTitle: func(string) { called = true }}
	s.write([]byte("\x1b]2;" + strings.Repeat("a", maxOSCPayload+10) + "\x07"))
	if called {
		t.Fatal("an oversized OSC is skipped")
	}
	s.write([]byte("\x1b]2;ok\x07"))
	if !called {
		t.Fatal("the scanner recovers after an oversized OSC")
	}
}

func TestCaptureSelection(t *testing.T) {
	lines := []string{"a", "b", "c", "d"}
	ptr := func(n int) *int { return &n }
	if got := selectCaptureLines(lines, nil, nil); strings.Join(got, "") != "abcd" {
		t.Fatalf("all = %v", got)
	}
	if got := selectCaptureLines(lines, ptr(-2), nil); strings.Join(got, "") != "cd" {
		t.Fatalf("last two = %v", got)
	}
	if got := selectCaptureLines(lines, ptr(1), ptr(2)); strings.Join(got, "") != "bc" {
		t.Fatalf("range = %v", got)
	}
	if got := selectCaptureLines(lines, ptr(-100), ptr(100)); strings.Join(got, "") != "abcd" {
		t.Fatalf("clamped = %v", got)
	}
	if got := selectCaptureLines(lines, ptr(3), ptr(1)); len(got) != 0 {
		t.Fatalf("empty = %v", got)
	}
	if got := selectCaptureLines(nil, nil, nil); len(got) != 0 {
		t.Fatalf("no lines = %v", got)
	}
}

func TestStripANSI(t *testing.T) {
	in := "\x1b[1;32mgreen\x1b[0m \x1b]8;;https://x\x1b\\link\x1b]8;;\x1b\\ ab\bc\r"
	if got := stripANSI(in); got != "green link ac" {
		t.Fatalf("stripANSI = %q", got)
	}
}

func TestSanitizeTitle(t *testing.T) {
	if got := sanitizeTitle("  vim\tmain.go\nrest"); got != "vimmain.go" {
		t.Fatalf("sanitizeTitle = %q", got)
	}
	long := strings.Repeat("é", 200)
	if got := []rune(sanitizeTitle(long)); len(got) != 121 {
		t.Fatalf("long titles are cut to 120 runes and an ellipsis, got %d", len(got))
	}
}
