//go:build !js

package phone

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// The whole card opens the computer. Its three meters are as wide as each other whatever they read, and leave with the readings.
func TestLoadCard(t *testing.T) {
	var online *core.Signal[bool]
	opened := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.PhoneTheme(""))
		online = core.NewSignal(cx, true)
		meter := func(id, value string) core.Node {
			return Meter{TestID: id, Label: say("Memory"), Value: say(value), Note: say("31.2 GB"), Share: func() float64 { return 1 }, Tone: func() LoadTone { return LoadHigh }}
		}
		return core.View{Style: core.Style{Padding: core.Symmetric(0, Inset)}, Children: []core.Node{LoadCard{
			TestID: "card", Name: say("studio-with-a-very-long-name.local"), Status: say("Active"), Detail: say("v0.9.3"), OnPress: func() { opened++ },
			Meters: []core.Node{meter("a", "2%"), meter("b", "100%"), meter("c", "12.48")}, HasMeters: online.Get,
			Foot: []core.Node{Facts(cx, Fact{Icon: lucide.Cpu, Text: say("")})},
		}}}
	}, nsgotest.Size(320, 844), nsgotest.Idiom(core.IdiomPhone))
	card := app.Find("id:card")
	if got, want := card.Props.Label, "studio-with-a-very-long-name.local, Active, v0.9.3"; got != want {
		t.Errorf("the card reads %q, want %q", got, want)
	}
	a, b, c := app.Find("id:a").Frame, app.Find("id:b").Frame, app.Find("id:c").Frame
	// A point may go to one of them where the width does not divide by three.
	if low, high := min(a.Size.Width, b.Size.Width, c.Size.Width), max(a.Size.Width, b.Size.Width, c.Size.Width); high-low > 1 || low < 76 {
		t.Errorf("the meters are %v, %v and %v wide", a.Size.Width, b.Size.Width, c.Size.Width)
	}
	if end := c.Origin.X + c.Size.Width; end > card.Frame.Size.Width-28 {
		t.Errorf("the last meter ends at %v in a card of %v", end, card.Frame.Size.Width)
	}
	app.Press("id:b")
	if opened != 1 {
		t.Errorf("a tap on a meter opened the card %d times", opened)
	}
	online.Set(false)
	app.Settle()
	app.WaitForGone("id:a", time.Second)
	// A line of facts that says nothing takes no room, so what is left is the head.
	if h := app.Find("id:card").Frame.Size.Height; h < Target || h > 80 {
		t.Errorf("the card of a computer without readings is %v high", h)
	}
}

// Large text keeps the card inside the narrowest phone and its numbers whole.
func TestLoadCardWithLargeText(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.PhoneTheme(""))
		meter := func(id, value string) core.Node {
			return Meter{TestID: id, Label: say("Memory"), Value: say(value), Share: func() float64 { return 1 }, Tone: func() LoadTone { return LoadHigh }}
		}
		return core.View{Style: core.Style{Padding: core.Symmetric(0, Inset)}, Children: []core.Node{LoadCard{
			TestID: "card", Name: say("Build box"), Status: say("Active"), Detail: say("v0.9.3, up 3 days"), OnPress: func() {},
			Meters: []core.Node{meter("a", "100%"), meter("b", "12.48")},
		}}}
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, FontScale: 2}), nsgotest.Size(320, 844))
	card := app.Find("id:card").Frame
	for _, id := range []string{"a", "b"} {
		m := app.Find("id:" + id)
		if end := m.Frame.Origin.X + m.Frame.Size.Width; end > card.Size.Width-28 {
			t.Errorf("meter %s ends at %v in a card of %v", id, end, card.Size.Width)
		}
		if n := m.Children[1]; n.Frame.Size.Width > m.Frame.Size.Width {
			t.Errorf("the number of meter %s is %v wide in %v", id, n.Frame.Size.Width, m.Frame.Size.Width)
		}
	}
}

// An empty text hides its icon too, and facts that do not fit go to the next line.
func TestFacts(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{TestID: "facts", Style: core.Style{Width: core.Pt(200)}, Children: []core.Node{
			Facts(cx, Fact{lucide.MessagesSquare, say("3 sessions, 1 running")}, Fact{lucide.Cpu, say("")}, Fact{lucide.HardDrive, say("412 GB free")}),
		}}
	}, nsgotest.Size(320, 844))
	if got := len(app.Find("id:facts").Children[0].Children); got != 2 {
		t.Errorf("%d facts show, want 2", got)
	}
	first, last := app.Find("text:3 sessions, 1 running").Parent.Frame, app.Find("text:412 GB free").Parent.Frame
	if last.Origin.Y <= first.Origin.Y {
		t.Errorf("the facts are at %v and %v, want two lines", first, last)
	}
}
