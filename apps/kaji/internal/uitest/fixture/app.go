//go:build !js

package fixture

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Root is the app of the device a test runs as: the phone's on a phone or a tablet, which a test chooses with nsgotest.Idiom, and otherwise the desktop's, however narrow its window.
func Root(cx *core.Scope, opts state.BootOptions) core.Node {
	if handheld(cx) {
		return mobile.RootWithOptions(cx, opts)
	}
	return shell.RootWithOptions(cx, opts)
}

// RootOf is Root over app, for a test that needs its state.
func RootOf(cx *core.Scope, app *state.AppState) core.Node {
	if handheld(cx) {
		return mobile.Root{App: app}
	}
	return shell.Root{App: app}
}

func handheld(cx *core.Scope) bool {
	idiom := cx.Env().Idiom()
	return idiom == core.IdiomPhone || idiom == core.IdiomTablet
}

// DemoStart is how long a test waits for the demo workspace to open. The daemon runs several git commands before it answers and the app gives it 15 seconds, which a loaded machine can come close to.
const DemoStart = 20 * time.Second

func StartTestApp(t *testing.T, w, h core.Points, opts ...nsgotest.Option) (*nsgotest.App, *server.Daemon) {
	t.Helper()
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return Root(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.Idiom(core.IdiomDesktop), EnglishStorage(nil)}, opts...)...)
	return app, d
}

// ReadState returns what read returns when run on the app's graph goroutine, the only goroutine that may read the app's signals and the state built on them: headless that is the test goroutine, so read runs in place; under -target it is the engine's, where a read from the test goroutine panics with "the reactive graph belongs to another goroutine", so read is posted there and the step settles until it ran.
func ReadState[T any](app *nsgotest.App, read func() T) T {
	if Headless() {
		return read()
	}
	got := make(chan T, 1)
	app.Post(func() { got <- read() })
	app.Settle()
	select {
	case v := <-got:
		return v
	case <-time.After(10 * time.Second):
		panic("fixture: the app's graph goroutine did not run a state read within 10s")
	}
}

// WaitState waits up to timeout until cond, read on the app's graph goroutine as ReadState reads, holds, failing t otherwise, the test that started app.
func WaitState(t testing.TB, app *nsgotest.App, timeout time.Duration, cond func() bool) {
	t.Helper()
	app.WaitUntil(timeout, func() bool { return ReadState(app, cond) })
}

// ExpireToasts moves the app clock past a toast's lifetime, so toasts stop covering the bottom-right corner where buttons such as a dialog's Save sit. Under -target the clock moves only as the test moves it, so a toast never times out by itself there and a press under it lands on the toast.
func ExpireToasts(app *nsgotest.App) {
	app.Advance(6 * time.Second)
}

// EnglishStorage explicitly selects English for tests. A missing preference defaults to Simplified Chinese and an empty value follows the system. Storage replaces the whole store, so a test that seeds other entries passes them here.
func EnglishStorage(entries map[string]string) nsgotest.Option {
	// Tool scenarios pin the task list explicitly. Campus uses fresh storage and JournalReturn checks an unpinned tool launch.
	seed := map[string]string{"kaji.language": `{"version":0,"value":"en"}`, "kaji.campus.startInTools": `{"version":0,"value":true}`, "kaji.home.pinTasks": `{"version":0,"value":true}`}
	maps.Copy(seed, entries)
	return nsgotest.Storage(seed)
}

// DialTestDaemon connects an SDK client to the test daemon, standing in for another device.
func DialTestDaemon(t *testing.T, d *server.Daemon) *client.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "attention-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func SessionAttention(t *testing.T, cl *client.Client, sessionID string) protocol.SessionSnapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := cl.GetSession(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func RunGitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	if ok, err := tryFastGit(dir, args); err != nil {
		t.Fatalf("git %v: %v", args, err)
	} else if ok {
		return
	}
	cmd := FastGitCommand(dir, true, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s (%v)", args, out, err)
	}
}

func StartShellTestApp(t *testing.T, opts state.BootOptions, extra ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	return StartShellTestAppOn(t, StartTestDaemon(t), opts, extra...)
}

// StartTestDaemon starts an empty daemon that the test closes when it ends.
func StartTestDaemon(t *testing.T) *server.Daemon {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// StartShellTestAppOn starts the root shell on d, a daemon the test prepared.
func StartShellTestAppOn(t *testing.T, d *server.Daemon, opts state.BootOptions, extra ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	opts.DaemonURL = d.WSURL()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return Root(cx, opts)
	}, append([]nsgotest.Option{nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), EnglishStorage(nil)}, extra...)...)
}

// StudioCompany reads the company profile and limits of d as another device would.
func StudioCompany(t *testing.T, d *server.Daemon) (protocol.StudioProfile, protocol.StudioLimits) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	op, err := DialTestDaemon(t, d).StudioOperations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return op.Profile, op.Limits
}

// SetUpCompany saves the default company on d, standing in for a host another client already set up, so the first-run sheets do not ask for one.
func SetUpCompany(t *testing.T, d *server.Daemon) protocol.StudioProfile {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, err := DialTestDaemon(t, d).SetStudioProfile(ctx, protocol.DefaultStudioProfile())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// OpenJournal follows the first-launch path for scenarios with fresh storage.
func OpenJournal(app *nsgotest.App) {
	app.WaitFor("id:campus-journal", 8*time.Second)
	app.Press("id:campus-journal")
	app.WaitFor("id:campus-desk", 5*time.Second)
	app.Press("id:btn-toggle-sidebar")
	app.WaitFor("id:left-sidebar", 5*time.Second)
}

// ShowTools unfolds a workspace's tools with the desk's details toggle, as a user does from the journal: the document strip with the session tabs and the chat header (find, the context ring and ⋯). A journal opened from the campus starts with them folded away; one that starts in the tools already shows them.
func ShowTools(app *nsgotest.App) {
	if app.Exists("id:workspace-documents") {
		return
	}
	app.Press("id:atelier-details")
	app.WaitFor("id:workspace-documents", 5*time.Second)
}
