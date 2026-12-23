//go:build !js

package phone

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

func contrast(a, b core.Color) float64 {
	luminance := func(c core.Color) float64 {
		linear := func(v float64) float64 {
			if v <= .04045 {
				return v / 12.92
			}
			return math.Pow((v+.055)/1.055, 2.4)
		}
		r, g, b, _ := c.Components()
		return .2126*linear(r) + .7152*linear(g) + .0722*linear(b)
	}
	hi, lo := luminance(a), luminance(b)
	return (max(hi, lo) + .05) / (min(hi, lo) + .05)
}

// The selected segment stands out from its track, and the waiting count reads on its fill, in both appearances.
func TestPhoneKitContrast(t *testing.T) {
	for _, look := range []core.Appearance{core.AppearanceLight, core.AppearanceDark} {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			cx.SetAppearance(look)
			cx.SetTheme(theme.PhoneTheme(""))
			same := func(s string) string { return s }
			return core.View{Style: Fill, Children: []core.Node{
				PushHeader{Back: func() {}, Waiting: func() int { return 3 }}.Render(cx),
				core.View{TestID: "track", Children: []core.Node{Segments(cx, "seg-", []string{"a", "b"}, same, same, func() string { return "a" }, func(string) {})}},
			}}
		}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
		on, off := app.Find("id:seg-a"), app.Find("id:seg-b")
		if got := contrast(on.Style.Background, on.Parent.Style.Background); got < 1.19 {
			t.Errorf("appearance %v: the selected segment has a contrast of %.2f with its track", look, got)
		}
		if a, b := on.Children[0].TextStyle.Font.Weight, off.Children[0].TextStyle.Font.Weight; a <= b {
			t.Errorf("appearance %v: the selected segment has weight %v, the other %v", look, a, b)
		}
		count := app.Find("id:back-waiting")
		if got := contrast(count.Children[0].TextStyle.Color, count.Style.Background); got < 4.5 {
			t.Errorf("appearance %v: the waiting count has a contrast of %.2f", look, got)
		}
	}
}

// A screen reader hears what a row is set to.
func TestActionRowReadsItsValue(t *testing.T) {
	value := func(v string) func() string { return func() string { return v } }
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			ActionRow{TestID: "set", Text: value("Permissions"), Value: value("Ask first"), OnPress: func() {}},
			ActionRow{TestID: "empty", Text: value("Model"), Value: value(""), OnPress: func() {}},
			ActionRow{TestID: "plain", Text: value("Stop"), OnPress: func() {}},
		}}
	}, nsgotest.Size(390, 844))
	for id, want := range map[string]string{"set": "Permissions, Ask first", "empty": "Model", "plain": "Stop"} {
		if got := app.Find("id:" + id).Props.Label; got != want {
			t.Errorf("%s reads %q, want %q", id, got, want)
		}
	}
}

// A computer that is only linked to another one has a name, though it is not among the saved ones.
func TestHostNameOfALinkedComputer(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		return core.Text{TestID: "name", ContentFunc: func() string { return HostName(s) }}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	go s.ConnectHost(state.HostEntry{ID: "h-7f3a", Name: "Build box", URL: "ws://127.0.0.1:1/ws"})
	app.WaitFor("text:Build box", 5*time.Second)
}
