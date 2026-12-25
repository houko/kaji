package studio

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

var testLabels = SeatLabels{Idle: "Available", Working: "In production", Thinking: "Thinking", Attention: "Needs you", Error: "Stopped", Celebrating: "Done"}

// peopleApp shows a full office on the software chart and records what clicks select.
func peopleApp(t *testing.T, floor func(cx *core.Scope, f Floor) Floor, controls ...core.Node) (*nsgotest.App, *[]string) {
	t.Helper()
	crews := fullCrews()
	for i := range crews {
		crews[i].Title = strings.ToUpper(crews[i].Room)
		crews[i].SeatStatuses = [4]string{SeatWorking, SeatThinking, SeatError, SeatIdle}
	}
	f := Floor{Office: true, Room: "engineering", Names: crews[slices.Index(officeRooms, "engineering")].Names, Active: -1, Crews: &crews, Explore: true, SeatLabels: testLabels}
	var log []string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return View(cx, func() Floor { return floor(cx, f) },
			func(i int) { log = append(log, fmt.Sprint("select ", i)) }, func(room string) { log = append(log, "arrive "+room) }, controls...)
	}, nsgotest.Size(1280, 800), nsgotest.NoGPU())
	app.WaitFor("id:studio-floor", 5*time.Second)
	app.Advance(300 * time.Millisecond)
	return app, &log
}

func personViews(app *nsgotest.App) []*nsgotest.View {
	var out []*nsgotest.View
	for _, v := range app.Find("id:studio-floor").Children {
		if v.Node != nil {
			out = append(out, v)
		}
	}
	return out
}

func insideCanvas(t *testing.T, app *nsgotest.App) {
	t.Helper()
	size := app.Find("id:studio-floor").Frame.Size
	for _, v := range personViews(app) {
		b := v.Node.Bounds
		if b.Origin.X < 0 || b.Origin.Y < 0 || b.Origin.X+b.Size.Width > size.Width || b.Origin.Y+b.Size.Height > size.Height || b.Size.Width < 4 || b.Size.Height < 4 {
			t.Fatalf("%s at %v is outside the canvas %v", v.Node.Label, b, size)
		}
	}
}

func TestPeopleAreNamedButtons(t *testing.T) {
	for _, control := range []bool{false, true} {
		t.Run(fmt.Sprint("control ", control), func(t *testing.T) {
			app, log := peopleApp(t, func(_ *core.Scope, f Floor) Floor { f.ControlRoom = control; return f })
			person := app.Find("label:engineering-1 · Thinking")
			if person.Node.Role != core.RoleButton || person.Node.ValueText != "ENGINEERING" {
				t.Fatalf("person %+v", person.Node)
			}
			insideCanvas(t, app)
			// Everyone exposed is selected by their button, and by a click on the middle of it unless something is drawn over that point.
			middle := 0
			for _, v := range personViews(app) {
				id := v.Node.ID
				var room string
				var seat int
				if _, err := fmt.Sscanf(strings.ReplaceAll(strings.TrimPrefix(id, "studio-person-"), "-", " "), "%s %d", &room, &seat); err != nil {
					t.Fatal(id, err)
				}
				if room != "engineering" && !control {
					// Selecting someone in another room walks there and moves the camera.
					continue
				}
				*log = nil
				app.AccessibilityAction("id:"+id, core.ActionActivate)
				byButton := slices.Clone(*log)
				if len(byButton) == 0 || byButton[len(byButton)-1] != fmt.Sprint("select ", seat) || control && byButton[0] != "arrive "+room {
					t.Fatalf("%s selected %v", id, byButton)
				}
				*log = nil
				b := v.Node.Bounds
				app.PressAt("id:studio-floor", core.Point{X: b.Origin.X + b.Size.Width/2, Y: b.Origin.Y + b.Size.Height/2})
				if slices.Equal(byButton, *log) {
					middle++
				}
			}
			if middle == 0 {
				t.Fatal("no click matched its button")
			}
		})
	}
}

func TestPeopleFollowTheView(t *testing.T) {
	app, _ := peopleApp(t, func(_ *core.Scope, f Floor) Floor { return f })
	near := personViews(app)
	total := 11*4 + 1
	if len(near) == 0 || len(near) >= total {
		t.Fatalf("%d of %d people named at the default zoom, want only those on screen", len(near), total)
	}
	const id = "id:studio-person-engineering-1"
	before := app.Find(id).Node.Bounds
	app.Pan("id:studio-floor", core.Point{X: 60}, core.Point{X: 160})
	app.Advance(300 * time.Millisecond)
	if after := app.Find(id).Node.Bounds; after == before {
		t.Fatalf("the button stayed at %v when the view turned", before)
	}
	insideCanvas(t, app)
	app.Pinch("id:studio-floor", 1, .5, .2)
	app.Advance(600 * time.Millisecond)
	if far := personViews(app); len(far) <= len(near) {
		t.Fatalf("zooming out named %d people, %d before", len(far), len(near))
	}
	app.Resize(600, 420)
	app.Advance(300 * time.Millisecond)
	insideCanvas(t, app)
}

func TestHiddenPeopleAreNotNamed(t *testing.T) {
	for name, change := range map[string]func(*Floor){
		"panel": func(f *Floor) { f.Menu = true },
		"talk":  func(f *Floor) { f.Menu, f.Closeup = true, true },
		"lift":  func(f *Floor) { f.Menu, f.Lift = true, 1 },
	} {
		t.Run(name, func(t *testing.T) {
			app, _ := peopleApp(t, func(_ *core.Scope, f Floor) Floor { change(&f); return f })
			if people := personViews(app); len(people) != 0 {
				t.Fatalf("%d people named, a click selects nobody", len(people))
			}
		})
	}
	// A panel over the scene hides the people behind it, and a browsing panel leaves the others selectable.
	open := func(_ *core.Scope, f Floor) Floor { f.ControlRoom, f.Menu, f.SceneClick = true, true, true; return f }
	app, _ := peopleApp(t, open)
	all := len(personViews(app))
	app, _ = peopleApp(t, open, core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Width: core.Pt(640)}})
	right := personViews(app)
	if len(right) == 0 || len(right) >= all {
		t.Fatalf("%d of %d people named beside the panel", len(right), all)
	}
	for _, v := range right {
		if b := v.Node.Bounds; b.Origin.X+b.Size.Width <= 640 {
			t.Fatalf("%s is behind the panel at %v", v.Node.Label, b)
		}
	}
	// Seats past the company's specialist desks hold nobody.
	app, _ = peopleApp(t, func(_ *core.Scope, f Floor) Floor { f.ControlRoom, f.Hires = true, 1; return f })
	if !app.Exists("id:studio-person-engineering-1") || app.Exists("id:studio-person-engineering-2") {
		t.Fatal("named seats must match the furnished desks")
	}
}

// Someone hidden behind a nearer person or a sign has no point to click, and someone half hidden is clicked where they show.
func TestCoveredPeopleHaveNoClickPoint(t *testing.T) {
	w := officeWorld("lobby")
	back := personHit{room: "lobby", seat: 1, depth: .9, x0: 100, y0: 100, x1: 140, y1: 180}
	front := personHit{room: "lobby", depth: .5, x0: 95, y0: 90, x1: 145, y1: 190}
	if _, _, ok := w.clickPoint([]personHit{back, front}, 0, 800, 600); ok {
		t.Fatal("the nearer person covers the other")
	}
	front.x1 = 125
	people := []personHit{back, front}
	if x, y, ok := w.clickPoint(people, 0, 800, 600); !ok || personAt(people, x, y) != 0 {
		t.Fatalf("the half hidden person is clicked at %v, %v: %t", x, y, ok)
	}
	w.signs = []signHit{{room: "lobby", seat: -1, x0: 90, y0: 90, x1: 150, y1: 190}}
	if _, _, ok := w.clickPoint(people, 0, 800, 600); ok {
		t.Fatal("the sign covers the person")
	}
	// Overflow (>16 overlapping signs) must still preserve exact signAt fallback behavior.
	manySigns := make([]signHit, 20)
	for i := range manySigns {
		manySigns[i] = signHit{room: "other", seat: -1, x0: 90, y0: 90, x1: 150, y1: 190}
	}
	w.signs = manySigns
	if _, _, ok := w.clickPoint(people, 0, 800, 600); ok {
		t.Fatal("overflow signs cover the person")
	}
	// Topmost sign belonging to the same person allows clicking.
	w.signs = append(w.signs, signHit{room: "lobby", seat: 1, x0: 90, y0: 90, x1: 150, y1: 190})
	if _, _, ok := w.clickPoint(people, 0, 800, 600); !ok {
		t.Fatal("same-person topmost sign should allow click")
	}
}

// At eye level the wall behind reception hides the people on its far side.
func TestWallHidesPeople(t *testing.T) {
	w := officeWorld("lobby")
	w.built = buildStudio(t)
	lobby, _ := layoutRoom("lobby")
	eye := lobby.at([2]float32{0, 0}).Add(vec{Y: 1.6})
	f := Floor{Office: true, Room: "lobby", FirstPerson: true}
	near := personHit{head: lobby.at([2]float32{0, -1.5}).Add(vec{Y: 1.82})}
	far := personHit{head: lobby.at([2]float32{0, -4}).Add(vec{Y: 1.82})}
	if w.behindWall(&near, eye, f) || !w.behindWall(&far, eye, f) {
		t.Fatal("the wall must hide only the person behind it")
	}
	f.FirstPerson = false
	if w.behindWall(&far, eye, f) {
		t.Fatal("the overhead view looks over the walls")
	}
}

func BenchmarkNamePeople(b *testing.B) {
	crews := fullCrews()
	f := Floor{Office: true, Room: "engineering", Names: crews[2].Names, Crews: &crews, ControlRoom: true, SeatLabels: testLabels}
	w := officeWorld(f.Room)
	w.inspect = func(int) {}
	for range 120 {
		w.step(1.0/60, f, func(int) {})
	}
	for _, named := range []bool{false, true} {
		b.Run(fmt.Sprint("named ", named), func(b *testing.B) {
			d := core.NewDrawing(nil)
			b.ReportAllocs()
			for b.Loop() {
				d.Reset()
				w.step(1.0/60, f, func(int) {})
				w.labels(d, 1280, 800, f)
				if named {
					w.namePeople(d, 1280, 800, f)
				}
			}
			b.ReportMetric(float64(len(w.nodes)), "people")
		})
	}
}

// A covered window pauses the scene's clock, while a script still opens and closes panels in it.
func TestPeopleFollowPanelsInCoveredWindow(t *testing.T) {
	var show func(bool)
	var open *core.Signal[bool]
	panel := core.Show{When: func() bool { return open.Get() }, Then: func(*core.Scope) core.Node {
		return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Width: core.Pt(640)}}
	}}
	app, _ := peopleApp(t, func(cx *core.Scope, f Floor) Floor {
		if open == nil {
			open = core.NewSignal(cx, false)
			show = func(v bool) { cx.Post(func() { open.Set(v) }) }
		}
		f.ControlRoom, f.Menu, f.SceneClick = true, open.Get(), true
		return f
	}, panel)
	// behind counts the people wholly behind the panel's place.
	behind := func() (n int) {
		for _, v := range personViews(app) {
			if b := v.Node.Bounds; b.Origin.X+b.Size.Width <= 640 {
				n++
			}
		}
		return n
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	show(true)
	app.Advance(200 * time.Millisecond)
	if n := behind(); n != 0 {
		t.Fatalf("%d people named behind the open panel", n)
	}
	show(false)
	app.Advance(200 * time.Millisecond)
	if behind() == 0 {
		t.Fatal("nobody named where the panel was")
	}
}
