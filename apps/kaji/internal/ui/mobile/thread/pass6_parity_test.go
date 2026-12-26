//go:build !js

package thread

import (
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/mattn/go-runewidth"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass6WorkspaceParity(t *testing.T) {
	// 1. utf16Len parity vs utf16.Encode([]rune(s)).
	for _, s := range []string{"", "hello world", "func 水() {}", "emoji 🚀🔥 end", strings.Repeat("a", 40) + "🎯"} {
		if got, want := workspace.Utf16Len(s), len(utf16.Encode([]rune(s))); got != want {
			t.Errorf("utf16Len(%q) = %d, want %d", s, got, want)
		}
	}

	// 2. cellDisplayWidth parity vs runewidth.StringWidth.
	for _, s := range []string{"", "regular-ascii 123", "tab\there", "日本語", "café", "emoji 🚀"} {
		if got, want := workspace.CellDisplayWidth(s), runewidth.StringWidth(s); got != want {
			t.Errorf("cellDisplayWidth(%q) = %d, want %d", s, got, want)
		}
	}

	// 3. chunksOf and tailLines parity vs strings.Split/Join.
	refChunks := func(s string, n int) []string {
		all := strings.Split(s, "\n")
		var out []string
		for len(all) > n {
			out, all = append(out, strings.Join(all[:n], "\n")), all[n:]
		}
		return append(out, strings.Join(all, "\n"))
	}
	refTail := func(s string, n int) string {
		all := strings.Split(s, "\n")
		return strings.Join(all[max(0, len(all)-n):], "\n")
	}
	for _, s := range []string{"", "one", "a\nb", "a\nb\nc\nd\ne", "a\nb\nc\nd\n", strings.Repeat("line\n", 15)} {
		for _, n := range []int{1, 2, 3, 5, 12} {
			gotC, wantC := chunksOf(s, n), refChunks(s, n)
			if len(gotC) != len(wantC) {
				t.Fatalf("chunksOf(%q, %d) len=%d, want %d", s, n, len(gotC), len(wantC))
			}
			for i := range gotC {
				if gotC[i] != wantC[i] {
					t.Errorf("chunksOf(%q, %d)[%d] = %q, want %q", s, n, i, gotC[i], wantC[i])
				}
			}
			if gotT, wantT := reviewui.TailLines(s, n), refTail(s, n); gotT != wantT {
				t.Errorf("tailLines(%q, %d) = %q, want %q", s, n, gotT, wantT)
			}
		}
	}

	// 4. mergeConsole stability & unsorted fallback.
	own := []workspace.ConsoleLine{{Text: "o1", At: 10}, {Text: "o2", At: 20}}
	page := []workspace.ConsoleLine{{Text: "p1", At: 10}, {Text: "p2", At: 15}}
	if got := consoleWords(workspace.MergeConsole(own, page)); got != "o1\np1\np2\no2" {
		t.Fatalf("mergeConsole stable = %q, want o1\\np1\\np2\\no2", got)
	}
	unsorted := []workspace.ConsoleLine{{Text: "b", At: 30}, {Text: "a", At: 10}}
	if got := consoleWords(workspace.MergeConsole(nil, unsorted)); got != "a\nb" {
		t.Fatalf("mergeConsole unsorted = %q, want a\\nb", got)
	}

	// 5. equalTimelineItem detects Interrupted & Handover changes.
	base := protocol.TimelineItem{Type: protocol.TimelineTurnInterrupted, Interrupted: protocol.TurnInterruptedStopped}
	diff := base
	diff.Interrupted = protocol.TurnInterruptedDaemonExit
	if reviewdata.EqualTimelineItem(base, diff) {
		t.Fatal("equalTimelineItem missed Interrupted change")
	}
	h1 := protocol.TimelineItem{Type: protocol.TimelineModelBackup, Handover: &protocol.ModelHandover{FromModel: "a", ToModel: "b"}}
	h2 := protocol.TimelineItem{Type: protocol.TimelineModelBackup, Handover: &protocol.ModelHandover{FromModel: "a", ToModel: "c"}}
	if reviewdata.EqualTimelineItem(h1, h2) {
		t.Fatal("equalTimelineItem missed Handover change")
	}
}

// consoleWords is lines as one text.
func consoleWords(lines []workspace.ConsoleLine) string {
	words := make([]string, len(lines))
	for i, l := range lines {
		words[i] = l.Text
	}
	return strings.Join(words, "\n")
}
