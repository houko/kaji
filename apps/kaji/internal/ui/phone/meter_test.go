//go:build !js

package phone

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

func say(v string) func() string { return func() string { return v } }

// The fill never leaves its track, and the least reading still shows.
func TestMeterFill(t *testing.T) {
	share := map[string]float64{"none": -1, "zero": 0, "least": .001, "half": .5, "over": 1.6, "nan": math.NaN()}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var kids []core.Node
		for id, v := range share {
			kids = append(kids, core.View{Style: core.Style{Direction: core.Row, Width: core.Pt(100)}, Children: []core.Node{
				Meter{TestID: id, Label: say("CPU"), Value: say("1%"), Share: func() float64 { return v }},
			}})
		}
		return core.View{Children: kids}
	}, nsgotest.Size(320, 844))
	for id, want := range map[string]core.Points{"none": 0, "zero": 0, "least": meterTrack, "half": 50, "over": 100, "nan": 0} {
		track := app.Find("id:" + id).Children[2]
		if got := track.Children[0].Frame.Size.Width; got != want {
			t.Errorf("%s: the fill is %v wide, want %v", id, got, want)
		}
	}
}

// A screen reader hears the name with its number, and a dash and no warning before the first reading.
func TestMeterReadsItsValue(t *testing.T) {
	share := 1.0
	var changed *core.Signal[int]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		changed = core.NewSignal(cx, 0)
		return Meter{TestID: "cpu", Label: say("CPU"), Value: say("96%"), Note: say("8 cores"), Share: func() float64 { changed.Get(); return share }, Tone: func() LoadTone { return LoadCritical }}
	}, nsgotest.Size(320, 844))
	if got := app.Find("id:cpu").Props.Label; got != "CPU, 96%, 8 cores" {
		t.Errorf("the meter reads %q", got)
	}
	app.Find("id:cpu >> text:96%")
	share = -1
	changed.Set(1)
	app.Settle()
	if got := app.Find("id:cpu").Props.Label; got != "CPU, –" {
		t.Errorf("the meter without a reading reads %q", got)
	}
	app.Find("id:cpu >> text:–")
}

// A tone is told apart from the calm one and reads on a card, in both appearances.
func TestLoadColors(t *testing.T) {
	for _, look := range []core.Appearance{core.AppearanceLight, core.AppearanceDark} {
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			cx.SetAppearance(look)
			cx.SetTheme(theme.PhoneTheme(""))
			return core.Func(func(cx *core.Scope) core.Node {
				for _, tone := range []LoadTone{LoadCalm, LoadHigh, LoadCritical} {
					if got := contrast(LoadColor(cx, tone), ColorsOf(cx).Surface()); got < 4.5 {
						t.Errorf("appearance %v: tone %d has a contrast of %.2f", look, tone, got)
					}
				}
				return core.View{}
			})
		}, nsgotest.Size(320, 844))
	}
}

// The newest reading is at the right edge, a short history grows from there, and readings past the capacity or the top stay inside.
func TestLoadPoints(t *testing.T) {
	size := core.Size{Width: 208, Height: 96}
	if got := loadPoints(nil, 100, 60, size); len(got) != 0 {
		t.Errorf("no readings give %d points", len(got))
	}
	short := loadPoints([]float64{0, 100}, 100, 5, size)
	if want := (core.Point{X: 204, Y: chartDot}); short[1] != want {
		t.Errorf("the newest reading is at %v, want %v", short[1], want)
	}
	if want := (core.Point{X: 154, Y: 95}); short[0] != want {
		t.Errorf("the reading before is at %v, want %v", short[0], want)
	}
	long := loadPoints([]float64{9, 9, -5, 50, 400}, 100, 3, size)
	if len(long) != 3 || long[0] != (core.Point{X: chartDot, Y: 95}) || long[2] != (core.Point{X: 204, Y: chartDot}) {
		t.Errorf("five readings in a chart of three are at %v", long)
	}
	if got := loadPoints([]float64{3}, 0, 0, size); got[0] != (core.Point{X: 204, Y: 95}) {
		t.Errorf("a reading without a top is at %v", got[0])
	}
}

// Four tabs and the compose key keep a finger's target and whole names on the narrowest phone in each of the app's languages.
func TestFourTabsOnANarrowPhone(t *testing.T) {
	for _, names := range [][]string{{"Control", "Spaces", "Hosts", "Team"}, {"管制室", "スペース", "ホスト", "チーム"}, {"控制室", "空间", "主机", "团队"}} {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			cx.SetTheme(theme.PhoneTheme(""))
			var tabs []Tab
			for i, name := range names {
				tabs = append(tabs, Tab{TestID: "tab-" + name, Icon: lucide.Server, Text: say(name), Selected: func() bool { return i == 1 }, OnPress: func() {}})
			}
			return core.View{Style: Fill, Children: []core.Node{TabBar(cx, IconButton{TestID: "compose", Label: say("New"), OnPress: func() {}}, tabs...)}}
		}, nsgotest.Size(320, 640), nsgotest.Idiom(core.IdiomPhone))
		for _, name := range names {
			tab := app.Find("id:tab-" + name)
			if f := tab.Frame; f.Size.Width < Target || f.Size.Height < Target {
				t.Errorf("%s is %v by %v", name, f.Size.Width, f.Size.Height)
			}
			text := app.Find("id:tab-" + name + " >> text:" + name)
			// A name as wide as its tab would be a cut or shrunk one.
			if text.Frame.Size.Width >= tab.Frame.Size.Width {
				t.Errorf("%s is %v wide in a tab of %v", name, text.Frame.Size.Width, tab.Frame.Size.Width)
			}
		}
		if f := app.Find("id:compose").Frame; f.Size.Width < Target || f.Origin.X+f.Size.Width > 320-Inset {
			t.Errorf("the compose key is at %v", f)
		}
	}
}
