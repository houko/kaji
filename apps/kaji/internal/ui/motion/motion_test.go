package motion

import (
	"bytes"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

func testSurface(t *testing.T, reduce bool) *nsgotest.App {
	t.Helper()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open := core.NewSignal(cx, false)
		moving := Swap(cx, func() { open.Get() })
		return core.View{Style: core.Style{Width: core.Pt(300)}, Children: []core.Node{
			Button{TestID: "toggle", Style: core.Style{Height: core.Pt(40)}, OnPress: func(core.PressEvent) { open.Set(!open.GetUntracked()) }},
			Reveal{When: open.Get, Then: func(*core.Scope) core.Node { return core.View{TestID: "panel", Style: core.Style{Height: core.Pt(80)}} }},
			core.View{TestID: "surface", Style: core.Style{Height: core.Pt(50), Animated: moving}},
			Input{TestID: "input"},
		}}
	}, nsgotest.ManualFrames(), nsgotest.Environment(core.Environment{ReduceMotion: reduce}))
}

func TestSwapAndReflow(t *testing.T) {
	app := testSurface(t, false)
	const view = "id:surface"
	if app.LayoutAnimation != nil || app.Animated(view).Opacity != 1 {
		t.Fatal("initial render animated")
	}
	app.Press("id:toggle")
	if !app.Exists("id:panel") || app.LayoutAnimation == nil {
		t.Fatal("missing layout transition")
	}
	if app.LayoutAnimation.Delete != nil || app.LayoutAnimation.Create != nil {
		t.Fatal("reflow would draw an outgoing screen over its replacement")
	}
	app.Advance(55 * time.Millisecond)
	at := app.Find(view).ShownFrame.Origin.Y
	s := app.Animated(view)
	if at <= 40 || at >= 120 || s.Opacity <= 0.72 || s.Opacity >= 1 || s.Transform.TranslateY <= 0 || s.Transform.TranslateY >= 5 {
		t.Fatalf("missing intermediate frame: y=%v opacity=%v offset=%v", at, s.Opacity, s.Transform.TranslateY)
	}
	app.Press("id:toggle")
	if app.Exists("id:panel") {
		t.Fatal("outgoing control remained interactive")
	}
	app.Advance(300 * time.Millisecond)
	assertSettled(t, app, 40)
	app.LayoutAnimation = nil
	app.Type("id:input", "no motion while typing")
	if app.LayoutAnimation != nil {
		t.Fatal("typing animated the layout")
	}
	assertSettled(t, app, 40)
}

func TestReduceMotion(t *testing.T) {
	app := testSurface(t, true)
	app.Press("id:toggle")
	if app.LayoutAnimation != nil {
		t.Fatal("unexpected motion")
	}
	assertSettled(t, app, 120)
	app.SetEnvironment(core.Environment{})
	app.Press("id:toggle")
	app.Advance(50 * time.Millisecond)
	if app.Animated("id:surface").Opacity == 1 {
		t.Fatal("animation did not resume")
	}
	app.SetEnvironment(core.Environment{ReduceMotion: true})
	if app.Animated("id:surface").Opacity != 1 {
		t.Fatal("unfinished animation")
	}
}

func assertSettled(t *testing.T, app *nsgotest.App, y core.Points) {
	t.Helper()
	s := app.Animated("id:surface")
	if got := app.Find("id:surface").ShownFrame.Origin.Y; got != y || s.Transform.TranslateY != 0 || s.Opacity != 1 {
		t.Fatalf("expected y=%v at rest, got y=%v opacity=%v offset=%v", y, got, s.Opacity, s.Transform.TranslateY)
	}
}

func TestControlFeedback(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(320)}, Children: []core.Node{
			Button{TestID: "tab", Style: core.Style{Height: core.Pt(40)}, OnPress: func(core.PressEvent) {}},
			IconButton{TestID: "icon", Label: "Show files", Icon: lucide.Folder, OnPress: func() {}},
			FormRow{TestID: "row", Title: "Settings", OnPress: func() {}},
			Input{TestID: "field"},
		}}
	}, nsgotest.ManualFrames(), nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
	for _, id := range []string{"tab", "icon", "row", "field"} {
		sel := "id:" + id
		if got := app.Find(sel).Style.Transition; got != Feedback {
			t.Errorf("%s transition = %+v", id, got)
		}
	}
	before := app.Find("id:tab").Style.Background
	app.Hover("id:tab")
	if app.Find("id:tab").Style.Background == before {
		t.Fatal("missing hover feedback")
	}
	app.PressDown("id:tab")
	if app.Find("id:tab").Style.Opacity >= 1 {
		t.Fatal("missing press feedback")
	}
	app.PressUp("id:tab")
	app.HoverOut()
	if app.Find("id:tab").Style.Opacity != 1 {
		t.Fatal("press feedback stuck")
	}
	rim := app.Find("id:field").Style.BorderColor
	app.Focus("id:field")
	if app.Find("id:field").Style.BorderColor == rim {
		t.Fatal("missing focus feedback")
	}
}

func TestRapidReversal(t *testing.T) {
	app := testSurface(t, false)
	app.Press("id:toggle")
	app.Advance(80 * time.Millisecond)
	before := app.Find("id:surface").ShownFrame
	fade := app.Animated("id:surface")
	app.Press("id:toggle")
	if now := app.Animated("id:surface"); now.Opacity < fade.Opacity || now.Transform.TranslateY > fade.Transform.TranslateY {
		t.Fatalf("interrupted fade jumped from opacity %.3f / y %.2f to %.3f / y %.2f", fade.Opacity, fade.Transform.TranslateY, now.Opacity, now.Transform.TranslateY)
	}
	if now := app.Find("id:surface").ShownFrame; before != now {
		t.Fatalf("jumped on reversal from %v to %v", before, now)
	}
	app.Advance(120 * time.Millisecond)
	if now := app.Animated("id:surface"); now.Opacity != 1 || now.Transform.TranslateY != 0 {
		t.Fatal("repeated input extended the animation")
	}
	for range 10 {
		app.Advance(30 * time.Millisecond)
		app.Press("id:toggle")
	}
	app.Advance(350 * time.Millisecond)
	assertSettled(t, app, 40)
}

func TestJournalChapterRetainsDraft(t *testing.T) {
	var reveal *core.Signal[string]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		reveal = core.NewSignal(cx, "")
		RevealChapter.Provide(cx, reveal.Get)
		draft := core.NewSignal(cx, "")
		return FormSection{TestID: "page", Title: "Mission", Children: []core.Node{
			Input{TestID: "order", Value: draft.Get, OnChange: draft.Set},
		}}
	}, nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
	app.Type("id:order", "Prepare a report")
	app.Press("id:page-fold")
	app.WaitForGone("id:order", time.Second)
	app.Press("id:page-fold")
	app.WaitFor("id:order", time.Second)
	if got := app.Find("id:order").Text; got != "Prepare a report" {
		t.Fatalf("lost draft on returning to chapter: %q", got)
	}
	app.Press("id:page-fold")
	app.WaitForGone("id:order", time.Second)
	app.Post(func() { reveal.Set("mission.report") })
	app.WaitFor("id:order", time.Second)
}

func TestCompactSectionStaysOpenWithoutACard(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return FormSection{TestID: "page", Title: "Mission", Children: []core.Node{FormRow{TestID: "row", Title: "Settings", OnPress: func() {}}}}
	})
	if app.Exists("id:page-fold") {
		t.Fatal("a phone's section folds")
	}
	if row := app.Find("id:row").WindowFrame(); row.Size.Height < 44 {
		t.Fatalf("row is %v high", row.Size.Height)
	}
}

func TestJournalChoices(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		level := core.NewSignal(cx, 1)
		checked := core.NewSignal(cx, false)
		return core.View{Children: []core.Node{
			Select[int]{TestID: "rank", Options: []ui.Option[int]{{Label: "First", Value: 1}, {Label: "Second", Value: 2, TestID: "second"}}, Value: level.Get, OnChange: level.Set},
			Checkbox{TestID: "equip", Text: "Equip", Checked: checked.Get, OnChange: checked.Set},
			core.Show{When: func() bool { return checked.Get() && level.Get() == 2 }, Then: func(*core.Scope) core.Node { return Badge{TestID: "equipped", Text: "Equipped"} }},
		}}
	})
	app.Press("id:rank")
	app.Press("id:second")
	app.Press("id:equip")
	app.WaitFor("id:equipped", time.Second)
	app.Press("id:equip")
	app.WaitForGone("id:equipped", time.Second)
}

// TestControlsSayWhatTheyAre: a checkbox is a box and not a radio's ring, and a row lights up for the choice that is made, not for a switch that is on.
func TestControlsSayWhatTheyAre(t *testing.T) {
	var on *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		on = core.NewSignal(cx, false)
		return core.View{Children: []core.Node{
			Checkbox{TestID: "check", Text: "Include", Checked: on.Get, OnChange: on.Set},
			FormRow{TestID: "switch", Title: "Sounds", Control: Switch{Checked: on.Get, OnChange: on.Set}},
			FormRow{TestID: "choice", Title: "Dark", Checked: on.Get, OnPress: func() {}},
		}}
	}, nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
	box := app.Find("id:check").Children[0]
	if side := box.Frame.Size.Width; side <= 0 || side != box.Frame.Size.Height || box.Style.CornerRadius <= 0 || box.Style.CornerRadius >= side/2 {
		t.Errorf("a checkbox of %v points has corners of %v", side, box.Style.CornerRadius)
	}
	sw, choice := app.Find("id:switch").Style, app.Find("id:choice").Style
	app.Post(func() { on.Set(true) })
	app.Settle()
	app.Advance(time.Second)
	if now := app.Find("id:switch").Style; now.Background != sw.Background || now.BorderColors != sw.BorderColors {
		t.Error("a row looks chosen because its switch is on")
	}
	if now := app.Find("id:choice").Style; now.Background == choice.Background || now.BorderColors == choice.BorderColors {
		t.Error("a chosen row looks like the others")
	}
}

func TestJournalEquipment(t *testing.T) {
	for _, name := range []string{"commission", "party-mira", "party-ken", "party-luna", "astrolabe", "flask", "lockbox", "pane-editor", "pane-scripts", "pane-diff", "pane-design", "pane-terminal", "pane-chat", "pane-git", "pane-browser"} {
		data := miniatureData()[name]
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
			t.Errorf("%s needs a transparent background", name)
		}
	}
}

func TestSkyportArtwork(t *testing.T) {
	for _, name := range []string{"commission", "star", "spirit", "party-mira", "party-ken", "party-luna", "party-maker", "party-pilot", "party-scout"} {
		img, err := png.Decode(bytes.NewReader(Artwork(name).Data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, _, _, alpha := img.At(0, 0).RGBA(); alpha != 0 {
			t.Errorf("%s: missing transparent silhouette", name)
		}
		if strings.HasPrefix(name, "party-") {
			b := img.Bounds()
			for x := range b.Dx() {
				_, _, _, top := img.At(x, 0).RGBA()
				_, _, _, bottom := img.At(x, b.Dy()-1).RGBA()
				if top != 0 || bottom != 0 {
					t.Fatalf("%s touches a horizontal frame edge at x=%d", name, x)
				}
			}
			for y := range b.Dy() {
				_, _, _, left := img.At(0, y).RGBA()
				_, _, _, right := img.At(b.Dx()-1, y).RGBA()
				if left != 0 || right != 0 {
					t.Fatalf("%s touches a vertical frame edge at y=%d", name, y)
				}
			}
		}
	}
	for _, name := range []string{"CEO", "Mira", "Ken", "Luna", "Pilot", "Scout", "Maker"} {
		img, err := png.Decode(bytes.NewReader(Artwork(name).Data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b := img.Bounds()
		if b.Dx() < 256 || b.Dx() != b.Dy() {
			t.Errorf("%s: expected a square portrait, got %v", name, b)
		}
	}
	for _, name := range []string{"guide-Mira", "guide-Ken", "guide-Luna", "harbor"} {
		img, err := jpeg.Decode(bytes.NewReader(Artwork(name).Data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b := img.Bounds()
		if name == "harbor" {
			if b.Dx() < 1536 || b.Dx()*2 != b.Dy()*3 {
				t.Errorf("unexpected panorama dimensions %v", b)
			}
		} else if b.Dx() < 512 || b.Dy() != 2*b.Dx() {
			t.Errorf("%s: unexpected guide dimensions %v", name, b)
		}
	}
}
