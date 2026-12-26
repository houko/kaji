//go:build !js

package hosts

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeSimulatorHost has a phone that is off and a tablet that somebody else started. Running ones are attached devices with the screen of fakePhone.
type fakeSimulatorHost struct {
	screen fakePhone

	mu    sync.Mutex
	list  []protocol.RemoteSimulator
	calls []string
}

func (f *fakeSimulatorHost) Displays() []protocol.RemoteDisplay {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []protocol.RemoteDisplay
	for _, sim := range f.list {
		if sim.State == protocol.RemoteSimulatorOn {
			out = append(out, protocol.RemoteDisplay{ID: sim.DisplayID, Width: 540, Height: 1170, Scale: 1, Name: sim.Name})
		}
	}
	return out
}

func (f *fakeSimulatorHost) Screen(int) remotedesktop.DeviceScreen { return &f.screen }

// List ends what was under way at the look before.
func (f *fakeSimulatorHost) List(context.Context) []protocol.RemoteSimulator {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := slices.Clone(f.list)
	for i := range f.list {
		sim := &f.list[i]
		switch sim.State {
		case protocol.RemoteSimulatorStarting:
			sim.State, sim.Started, sim.DisplayID = protocol.RemoteSimulatorOn, true, protocol.FirstDeviceDisplayID+1+i
		case protocol.RemoteSimulatorStopping:
			sim.State, sim.Started, sim.DisplayID = protocol.RemoteSimulatorOff, false, 0
		}
	}
	return out
}

func (f *fakeSimulatorHost) Set(_ context.Context, req protocol.RemoteSimulatorSetRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.IndexFunc(f.list, func(sim protocol.RemoteSimulator) bool { return sim.ID == req.ID })
	switch {
	case i < 0:
		return errors.New("not installed")
	case req.On:
		f.calls = append(f.calls, "start "+req.ID)
		f.list[i].State = protocol.RemoteSimulatorStarting
	case !f.list[i].Started && !req.Foreign:
		return errors.New("somebody else's")
	default:
		f.calls = append(f.calls, "stop "+req.ID)
		f.list[i].State = protocol.RemoteSimulatorStopping
	}
	return nil
}

func (f *fakeSimulatorHost) told() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// RemoteDesktopStartsSimulators starts a simulator of the host from the remote view, sees it and shuts it down, and asks first for one that Kaji did not start.
func RemoteDesktopStartsSimulators(t *testing.T) {
	sims := &fakeSimulatorHost{list: []protocol.RemoteSimulator{
		{ID: "ios:P", Name: "iPhone 18 Pro", System: "iOS 27.0", State: protocol.RemoteSimulatorOff},
		{ID: "ios:T", Name: "iPad Air", System: "iOS 27.0", State: protocol.RemoteSimulatorOn, DisplayID: protocol.FirstDeviceDisplayID},
		{ID: "avd:Pixel_9", Name: "Pixel 9", System: "Android API 36", State: protocol.RemoteSimulatorOff},
	}}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &fakeHostScreen{}, RemoteDesktopDevices: sims, RemoteSimulators: sims})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))
	until := func(cond func() bool) {
		t.Helper()
		var ok atomic.Bool
		ui.WaitUntil(10*time.Second, func() bool {
			ui.Post(func() { ok.Store(cond()) })
			return ok.Load()
		})
	}
	shows := func(phone bool) func() bool {
		return func() bool {
			size := app.RemoteDesktop.FrameSize.GetUntracked()
			return size.Width > 0 && (size.Height > size.Width) == phone
		}
	}
	until(func() bool { return app.RemoteDesktop.Supported() })
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:remote-desktop-frame", 10*time.Second)
	ui.WaitFor("id:remote-desktop-simulators", 5*time.Second)
	ui.Press("id:remote-desktop-simulators")
	ui.WaitFor("id:remote-simulator-ios-P", 5*time.Second)
	ui.WaitFor("id:remote-simulator-ios-T-off", 5*time.Second)
	ui.Settle()
	ui.Screenshot("simulators/menu")
	ui.Press("id:remote-simulator-ios-P")
	until(shows(true))
	ui.WaitFor("id:remote-desktop-frame", 5*time.Second)
	ui.Settle()
	ui.Screenshot("simulators/shown")

	ui.Press("id:remote-desktop-simulators")
	ui.WaitFor("id:remote-simulator-ios-P-off", 5*time.Second)
	ui.Press("id:remote-simulator-ios-P-off")
	until(shows(false))
	if got := sims.told(); !slices.Equal(got, []string{"start ios:P", "stop ios:P"}) {
		t.Fatalf("the host was told %q", got)
	}

	ui.WaitForGone("id:remote-simulator-ios-T", 5*time.Second)
	ui.Press("id:remote-desktop-simulators")
	ui.WaitFor("id:remote-simulator-ios-T-off", 5*time.Second)
	ui.Press("id:remote-simulator-ios-T-off")
	ui.WaitFor("id:remote-simulator-foreign-go", 5*time.Second)
	ui.Settle()
	ui.Screenshot("simulators/foreign")
	if got := sims.told(); len(got) != 2 {
		t.Fatalf("shut down before it was confirmed: %q", got)
	}
	ui.Press("id:remote-simulator-foreign-go")
	ui.WaitUntil(5*time.Second, func() bool { return slices.Contains(sims.told(), "stop ios:T") })
}
