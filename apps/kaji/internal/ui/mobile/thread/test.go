package thread

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPhoneComposerLeavesAThirdToTheTranscript(t *testing.T) {
	for _, free := range []core.Points{300, 400, 480, 560, 810} {
		for _, attachments := range []bool{false, true} {
			chrome := composerChrome
			if attachments {
				chrome += composerThumb + 8
			}
			const top = 59
			text := composerTextMax(free, top, attachments)
			if text < 2*composerLine {
				t.Errorf("free %v: the text gets %v, less than two lines", free, text)
			}
			if left := free - top - threadHead - chrome - text; text > 2*composerLine && left < free/3-1 {
				t.Errorf("free %v, attachments %v: %v left to the transcript, want a third", free, attachments, left)
			}
		}
	}
}

func TestPhoneComposerFitsWholeWords(t *testing.T) {
	const name, thinks, how = 100, 50, 45
	for _, c := range []struct {
		what                    string
		room, name, thinks, how core.Points
		want                    toolFit
	}{
		{"all", 300, name, thinks, how, toolFit{name: true, thinks: true, how: true}},
		{"no effort", 232, name, thinks, how, toolFit{name: true, how: true}},
		{"how as an icon", 200, name, thinks, how, toolFit{name: true}},
		{"the model as a mark", 162, name, thinks, how, toolFit{how: true}},
		{"marks alone", 110, name, thinks, how, toolFit{}},
		{"idle", 206, name, thinks, 0, toolFit{name: true, thinks: true, how: true}},
		{"idle and narrow", 160, name, thinks, 0, toolFit{name: true, how: true}},
	} {
		if got := fitTools(c.room, c.name, c.thinks, c.how); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.what, got, c.want)
		}
	}
}

func TestPhoneRevealOf(t *testing.T) {
	text := "one\n日本 two\nthree"
	at := len("one\n日本 ")
	if got, want := revealOf("a.go", text, at, at+3), (state.EditorReveal{Path: "a.go", Line: 2, Column: 3, Length: 3}); got != want {
		t.Fatalf("%+v, want %+v", got, want)
	}
}

func TestPhoneTextHelpers(t *testing.T) {
	for in, want := range map[string]string{"a.go": "a.go", "ui/a.go": "ui/a.go", "apps/kaji/ui/a.go": "…/ui/a.go"} {
		if got := shortPath(in); got != want {
			t.Errorf("shortPath(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"a.go": "", "ui/a.go": "ui", "apps/kaji/a.go": "apps/kaji"} {
		if got := parentFolder(in); got != want {
			t.Errorf("parentFolder(%q) = %q, want %q", in, got, want)
		}
	}
	if got := lastLines("a\nb\nc\n\n", 2); got != "b\nc" {
		t.Errorf("lastLines = %q", got)
	}
	if got := lastOf("a\n  b \n\n"); got != "b" {
		t.Errorf("lastOf = %q", got)
	}
	if got := chunksOf("a\nb\nc\nd\ne", 2); !slices.Equal(got, []string{"a\nb", "c\nd", "e"}) {
		t.Errorf("chunksOf = %q", got)
	}
}

func TestPhoneDaysAgo(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 5, 0, 0, time.Local)
	for ago, want := range map[time.Duration]int{time.Minute: 0, 10 * time.Minute: 1, 24 * time.Hour: 1, 25 * time.Hour: 2} {
		if got := workspace.DaysAgo(now, now.Add(-ago)); got != want {
			t.Errorf("%v ago is %d days, want %d", ago, got, want)
		}
	}
}

func TestPhoneFinishedOrders(t *testing.T) {
	at := time.Now()
	item := func(id, staff string, after time.Duration) protocol.BotItem {
		return protocol.BotItem{ID: id, BotID: staff, Status: protocol.BotItemClosed, UpdatedAt: at.Add(after), Studio: &protocol.StudioMission{}}
	}
	items := []protocol.BotItem{item("now", "ken", 0), item("late", "ken", time.Hour), item("early", "ken", time.Minute), item("other", "rin", 0), {ID: "chat", BotID: "ken", Status: protocol.BotItemClosed}}
	var got []string
	for _, it := range finishedOrders(items, "ken", "now") {
		got = append(got, it.ID)
	}
	if !slices.Equal(got, []string{"early", "late"}) {
		t.Fatalf("orders %v", got)
	}
	if finishedOrders(items, "", "now") != nil {
		t.Fatal("a conversation with nobody has no orders")
	}
}
