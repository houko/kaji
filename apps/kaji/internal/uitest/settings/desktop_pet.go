//go:build !js

package settings

import (
	"bytes"
	"image"
	"image/draw"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// petCommits counts the commits a trace prints.
type petCommits int

func (c *petCommits) Write(p []byte) (int, error) {
	*c += petCommits(strings.Count(string(p), "── "))
	return len(p), nil
}

type petApp struct {
	*nsgotest.App
	t       *testing.T
	st      *state.AppState
	env     core.Environment
	commits petCommits
}

// petEnvironment is a Mac with one screen, whose windows can be see-through and stand anywhere.
func petEnvironment() core.Environment {
	return core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop,
		WindowCapabilities: desktop.WindowCapabilities{Place: true, Level: true, Transparent: true, Workspaces: true},
		Displays: []core.DisplayInfo{{Main: true, Frame: core.Bounds{Size: core.Size{Width: 1440, Height: 900}},
			VisibleFrame: core.Bounds{Origin: core.Point{Y: 30}, Size: core.Size{Width: 1440, Height: 800}}}}}
}

// startPet starts the app with no daemon behind it: the test says what the sessions do.
func startPet(t *testing.T, env core.Environment, storage map[string]string) *petApp {
	t.Helper()
	a := &petApp{t: t, env: env}
	a.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true, InitialAppearance: "light"})
		return shell.Root{App: a.st}
	}, nsgotest.Size(1280, 820), nsgotest.NoGPU(), nsgotest.Environment(env), nsgotest.Trace(&a.commits), fixture.EnglishStorage(storage))
	a.WaitFor("id:kaji-root", 10*time.Second)
	return a
}

// pet is the pet's window, nil while there is none.
func (a *petApp) pet() *nsgotest.Surface {
	for _, s := range a.Surfaces() {
		// By its size, as the views of a panel that has not shown yet cannot be asked for on a target.
		if c := s.Config(); c.Kind == nsgotest.SurfacePanel && c.Width == 170 && c.Height == 200 {
			return s
		}
	}
	return nil
}

// petFrame is where the pet's window went last.
func (a *petApp) petFrame() core.WindowFrame {
	var last core.WindowFrame
	for _, r := range a.pet().Window() {
		if r.Action == nsgotest.WindowSetFrame {
			last = r.Frame
		}
	}
	return last
}

func (a *petApp) sessions(sessions ...protocol.SessionSnapshot) {
	a.Post(func() {
		a.st.Workspaces.Set([]protocol.Workspace{{ID: "shop", Title: "Shop front"}, {ID: "docs", Title: "Handbook"}})
		a.st.Sessions.Set(slices.Clone(sessions))
	})
	a.Settle()
	a.decode()
}

// decode tells the pet that its sheets have decoded, which a target does itself: the clip on screen stays until the next one has.
func (a *petApp) decode() {
	p := a.pet()
	if p == nil || !fixture.Headless() {
		return
	}
	for _, id := range petSheets {
		if len(p.FindMounted(id).Image.Source.Data) > 0 {
			p.Load(id, core.Size{Width: 3400, Height: 400})
		}
	}
}

// petSheets are the engine's two players, of which one shows.
var petSheets = [...]string{"id:sheet0", "id:sheet1"}

// plays reports whether the pet shows a clip, such as mira/working.
func (a *petApp) plays(clip string) bool {
	a.t.Helper()
	who, mood, _ := strings.Cut(clip, "/")
	want, err := os.ReadFile("internal/ui/pet/art/" + who + "/sheets/" + mood + ".webp")
	if err != nil {
		a.t.Fatal(err)
	}
	return slices.ContainsFunc(petSheets[:], func(id string) bool {
		shown := a.pet().Query(id)
		return len(shown) == 1 && bytes.Equal(shown[0].Image.Source.Data, want)
	})
}

// wants checks which character and clip the pet shows and what it is called for assistive technology.
func (a *petApp) wants(clip, label string, badge bool) {
	a.t.Helper()
	p := a.pet()
	if p == nil {
		a.t.Fatal("the pet is not on the desktop")
	}
	a.decode()
	if !a.plays(clip) {
		a.t.Errorf("the pet does not play %s", clip)
	}
	if got := p.Find("id:body").Props.Label; got != label {
		a.t.Errorf("the pet is called %q, want %q", got, label)
	}
	if p.Exists("id:desktop-pet-badge") != badge {
		a.t.Errorf("%s: badge shown %v, want %v", clip, !badge, badge)
	}
}

// session is a session that did something just now, on the clock the test moves.
func (a *petApp) session(id, workspace, title string, status protocol.SessionStatus) protocol.SessionSnapshot {
	now := a.st.Scope.WallTime()
	return protocol.SessionSnapshot{ID: id, WorkspaceID: workspace, Title: title, Provider: "claude", Cwd: "/work", Status: status, CreatedAt: now, UpdatedAt: now}
}

func petUnread(a protocol.SessionSnapshot, reason string) protocol.SessionSnapshot {
	a.AttentionRequired, a.AttentionReason, a.AttentionTimestamp = true, reason, &a.UpdatedAt
	return a
}

// DesktopPet: the pet is off until its switch in Settings → Appearance is turned on, then stands in a window of its own that takes no keyboard and acts out what the sessions do; a click opens the session behind its mood, its menu lists the busy sessions, hides it and opens its settings; and another character takes over at once.
func DesktopPet(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("reads the headless model's windows and menus")
	}
	a := startPet(t, petEnvironment(), nil)
	if a.pet() != nil {
		t.Fatal("the pet shows before anyone asked for it")
	}
	a.Post(func() { a.st.OpenSetting("appearance.desktop-pet") })
	a.WaitFor("id:settings-desktop-pet", 5*time.Second)
	if a.Exists("id:desktop-pet-character-ken") {
		t.Error("a pet that is off offers its characters")
	}
	a.Press("id:settings-desktop-pet")
	a.WaitFor("id:desktop-pet-character-ken", 3*time.Second)
	p := a.pet()
	if p == nil {
		t.Fatal("the switch opened no pet")
	}
	cfg := p.Config()
	if cfg.Kind != nsgotest.SurfacePanel || !cfg.NoActivate || !cfg.Transparent || cfg.PointerEvents != core.WindowPointerPainted || cfg.Width != 170 || cfg.Height != 200 {
		t.Errorf("the pet's window opened as %+v", cfg)
	}
	if f := a.petFrame(); !f.Move || f.X != 1440-170-24 || f.Y != 830-200 {
		t.Errorf("the pet stands at %+v, want the bottom right corner clear of the Dock", f)
	}

	fix := a.session("fix", "shop", "Fix the checkout", protocol.SessionStatusRunning)
	write := a.session("write", "docs", "Write the handbook", protocol.SessionStatusRunning)
	a.sessions()
	a.wants("mira/idle", "Mira, Idle", false)
	a.sessions(fix)
	a.wants("mira/working", "Mira, Working, Fix the checkout", false)
	asks := write
	asks.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q"}}
	a.sessions(fix, asks)
	a.wants("mira/waiting", "Mira, Has a question, Write the handbook", true)

	// A click goes to the session that asks, not to the one that works.
	p.Press("id:body")
	a.Settle()
	if got := a.st.SelectedSessionID.GetUntracked(); got != "write" {
		t.Errorf("a click opened session %q, want the one that asks", got)
	}

	// Behind the map the chat it opened is still the app's page, and a click brings it back.
	walkAway := func() {
		t.Helper()
		a.Press("id:campus-explore")
		a.WaitForGone("id:campus-explore", 3*time.Second)
	}
	walkAway()
	p.Press("id:body")
	a.WaitFor("id:campus-explore", 3*time.Second)
	walkAway()

	// The menu has both, the one that asks first.
	p.RightClick("id:body")
	var labels []string
	for _, item := range a.PopupMenu {
		if !item.Separator {
			labels = append(labels, item.Label)
		}
	}
	if want := []string{"Write the handbook", "Fix the checkout", "Hide for now", "Desktop pet settings…"}; !slices.Equal(labels, want) {
		t.Fatalf("the menu has %q, want %q", labels, want)
	}
	a.ChoosePopup("Fix the checkout")
	a.Settle()
	if got := a.st.SelectedSessionID.GetUntracked(); got != "fix" {
		t.Errorf("the menu opened session %q", got)
	}
	a.WaitFor("id:campus-explore", 3*time.Second)

	// A finish shows for two minutes over the session that still works, unless something new comes first.
	done := petUnread(a.session("write", "docs", "Write the handbook", protocol.SessionStatusIdle), protocol.AttentionFinished)
	a.sessions(fix, done)
	a.wants("mira/done", "Mira, Ready for review, Write the handbook", true)
	a.Advance(2 * time.Minute)
	a.Advance(time.Second)
	a.wants("mira/working", "Mira, Working, Fix the checkout", false)

	// A wall clock set back in the meantime has the pet look again rather than stay on the finish.
	a.sessions(fix, petUnread(a.session("write", "docs", "Write the handbook", protocol.SessionStatusIdle), protocol.AttentionFinished))
	a.Clock.SetWallTime(a.Clock.WallTime().Add(-30 * time.Second))
	a.Advance(2 * time.Minute)
	a.wants("mira/done", "Mira, Ready for review, Write the handbook", true)
	a.Advance(31 * time.Second)
	a.wants("mira/working", "Mira, Working, Fix the checkout", false)

	a.sessions(petUnread(a.session("fix", "shop", "Fix the checkout", protocol.SessionStatusIdle), protocol.AttentionError))
	a.wants("mira/failed", "Mira, Failed, Fix the checkout", true)

	// Another character takes over, in the same window.
	a.Post(func() { a.st.OpenSetting("appearance.desktop-pet") })
	a.WaitFor("id:desktop-pet-character-ken", 3*time.Second)
	a.Press("id:desktop-pet-character-ken")
	a.decode()
	a.Advance(2 * time.Second)
	a.wants("ken/failed", "Ken, Failed, Fix the checkout", true)

	// Hidden for now it is gone, the switch reads off and brings it back.
	a.pet().RightClick("id:body")
	a.ChoosePopup("Hide for now")
	a.Settle()
	if a.pet() != nil {
		t.Error("the pet stays after Hide for now")
	}
	if !a.st.PetPref.GetUntracked() {
		t.Error("Hide for now turned the setting off for good")
	}
	a.WaitForGone("id:desktop-pet-character-ken", 3*time.Second)
	a.Press("id:settings-desktop-pet")
	a.WaitFor("id:desktop-pet-character-ken", 3*time.Second)
	if a.pet() == nil {
		t.Error("the switch does not bring a hidden pet back")
	}

	// The menu leads back to the settings from anywhere.
	a.Post(func() { a.st.ActiveNav.Set(state.NavHome) })
	a.Settle()
	a.pet().RightClick("id:body")
	a.ChoosePopup("Desktop pet settings…")
	a.WaitFor("id:settings-desktop-pet", 3*time.Second)
	walkAway()
	a.pet().RightClick("id:body")
	a.ChoosePopup("Desktop pet settings…")
	a.WaitFor("id:campus-explore", 3*time.Second)
	a.Press("id:settings-desktop-pet")
	a.Settle()
	if a.pet() != nil || a.st.PetPref.GetUntracked() {
		t.Error("the switch does not turn the pet off")
	}
}

// DesktopPetMoves: the pet goes where it is dragged, stays on the screen, and does not keep the app open.
func DesktopPetMoves(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("reads the headless model's window commands")
	}
	a := startPet(t, petEnvironment(), map[string]string{"kaji.pet": `{"version":0,"value":true}`})
	p := a.pet()
	if p == nil {
		t.Fatal("the saved setting shows no pet")
	}
	p.Pan("id:body", core.Point{X: -100, Y: -50}, core.Point{X: -400, Y: -200})
	want := state.PetPlace{X: 1246 - 400, Y: 630 - 200, Moved: true}
	if got := a.st.PetPlace.GetUntracked(); got != want {
		t.Errorf("dragged to %+v, want %+v", got, want)
	}
	if f := a.petFrame(); !f.Move || f.X != want.X || f.Y != want.Y {
		t.Errorf("the window went to %+v, want %+v", f, want)
	}
	if got := a.st.SelectedWorkspaceID.GetUntracked(); got != "" {
		t.Errorf("a drag opened %q", got)
	}
	p.Pan("id:body", core.Point{X: 5000, Y: 5000})
	if f := a.petFrame(); f.X != 1440-170 || f.Y != 830-200 {
		t.Errorf("dragged off the screen the window went to %+v", f)
	}
	// The app ends with its last window, which the pet's is not.
	if !a.CloseWindow() || a.Quits != 1 {
		t.Errorf("closing the last window quit the app %d times", a.Quits)
	}
}

// DesktopPetRests: the pet asks for next to no drawing while nothing happens, none while it is out of sight, off or motion is reduced, and a computer whose windows cannot be see-through is not offered one.
func DesktopPetRests(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("a native host drives its own display frames")
	}
	a := startPet(t, petEnvironment(), nil)
	a.sessions(a.session("fix", "shop", "Fix the checkout", protocol.SessionStatusRunning))
	minute := func() int {
		// Both players have shown the clip by then, and play on by themselves.
		for range 40 {
			a.Advance(500 * time.Millisecond)
			a.decode()
		}
		before := a.commits
		a.Advance(time.Minute)
		return int(a.commits - before)
	}
	off := minute()
	a.Post(func() { _ = a.st.PetPref.Set(true) })
	working := minute() - off
	a.sessions()
	idle := minute() - off
	t.Logf("commits a minute: %d without the pet, %d more for an idle one, %d for a working one", off, idle, working)
	// Ten frames every ten seconds, and twelve every three and a half.
	if idle < 30 || idle > 90 {
		t.Errorf("an idle pet commits %d times a minute", idle)
	}
	if working < 100 || working > 260 {
		t.Errorf("a working pet commits %d times a minute", working)
	}

	env := a.env
	env.Lifecycle = core.LifecycleBackground
	a.SetEnvironment(env)
	if n := minute() - off; n > 5 {
		t.Errorf("out of sight the pet commits %d times a minute", n)
	}
	env.Lifecycle, env.ReduceMotion = core.LifecycleActive, true
	a.SetEnvironment(env)
	// Only the players change places as the clip starts over.
	if n := minute() - off; n > 15 {
		t.Errorf("with reduced motion the pet commits %d times a minute", n)
	}
	env.WindowCapabilities.Transparent = false
	a.SetEnvironment(env)
	a.Settle()
	if a.pet() != nil {
		t.Error("a pet stands in a window that cannot be see-through")
	}
	a.Post(func() { a.st.OpenSetting("appearance.code-size") })
	a.WaitFor("id:settings-item-appearance.code-size", 5*time.Second)
	if a.Exists("id:settings-desktop-pet") {
		t.Error("the setting shows where no pet can")
	}
}

// DesktopPetLooks shows each mood on a target, whose pictures it saves: the character is there, the glyph beside it, and the corners stay clear.
func DesktopPetLooks(t *testing.T) {
	if fixture.Headless() {
		t.Skip("headless has no pixels")
	}
	a := startPet(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}, nil)
	a.Post(func() { _ = a.st.PetPref.Set(true) })
	a.WaitUntil(10*time.Second, func() bool { return a.pet() != nil })
	a.Advance(time.Second)
	fix := a.session("fix", "shop", "Fix the checkout", protocol.SessionStatusRunning)
	asks := fix
	asks.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q"}}
	idle := a.session("fix", "shop", "Fix the checkout", protocol.SessionStatusIdle)
	for _, m := range []struct {
		name, label string
		sessions    []protocol.SessionSnapshot
	}{{"idle", "Idle", nil}, {"working", "Working", []protocol.SessionSnapshot{fix}}, {"waiting", "Has a question", []protocol.SessionSnapshot{asks}},
		{"done", "Ready for review", []protocol.SessionSnapshot{petUnread(idle, protocol.AttentionFinished)}}, {"failed", "Failed", []protocol.SessionSnapshot{petUnread(idle, protocol.AttentionError)}}} {
		a.sessions(m.sessions...)
		p := a.pet()
		// The sheets' files are not at hand on a target, so the name for assistive technology tells the mood.
		a.WaitUntil(5*time.Second, func() bool { return strings.HasPrefix(p.Find("id:body").Props.Label, "Mira, "+m.label) })
		a.Advance(200 * time.Millisecond)
		p.Screenshot("desktop-pet-" + m.name)
		img := p.Capture()
		rgba := image.NewRGBA(img.Bounds())
		draw.Draw(rgba, rgba.Rect, img, img.Bounds().Min, draw.Src)
		b := rgba.Rect
		if _, _, _, alpha := rgba.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()*5/8).RGBA(); alpha == 0 {
			t.Errorf("%s: nobody stands in the window", m.name)
		}
	}
	a.Post(func() { a.st.OpenSetting("appearance.desktop-pet") })
	a.WaitFor("id:desktop-pet-character-ken", 5*time.Second)
	for _, theme := range []string{"light", "dark"} {
		a.Post(func() { _ = a.st.AppearancePref.Set(theme) })
		a.Settle()
		a.Screenshot("desktop-pet-settings-" + theme)
	}
}
