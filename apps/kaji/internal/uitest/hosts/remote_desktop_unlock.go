//go:build !js

package hosts

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-media/codec"
	remote "github.com/nsgo-dev/nsgo-remote/server"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteDesktopUnlockCard answers a locked computer's question in the view: the button waits for a password, a refused one is said, and the question goes when it is answered or when pictures come again.
func RemoteDesktopUnlockCard(t *testing.T) {
	ui, _, app, _ := startRemoteDesktopApp(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}, 1100, 760)
	rd := app.RemoteDesktop
	ui.WaitUntil(10*time.Second, rd.Supported)
	ui.Post(rd.Show)
	ui.WaitFor("id:remote-desktop-enable", 5*time.Second)
	ui.Press("id:remote-desktop-enable")
	ui.WaitFor("id:remote-desktop-frame", 10*time.Second)

	var answers []string
	var answer func(user, password string) error
	answer = func(user, password string) error {
		answers = append(answers, user+":"+password)
		if password == "wrong" {
			rd.AskUnlock(true, true, answer)
		}
		return nil
	}
	ask := func() { rd.AskUnlock(true, false, answer) }

	ui.Post(ask)
	ui.WaitFor("id:remote-unlock >> text:/is locked/", 3*time.Second)
	if ui.Exists("id:remote-unlock-refused") || ui.Enabled("id:remote-unlock-submit") {
		t.Fatal("the question starts as refused, or can be answered without a password")
	}
	ui.Clear("id:remote-unlock-user")
	ui.Type("id:remote-unlock-user", "mia")
	ui.Type("id:remote-unlock-password", "wrong")
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-unlock")
	ui.Press("id:remote-unlock-submit")
	ui.WaitFor("id:remote-unlock-refused", 3*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-unlock-refused")
	ui.Clear("id:remote-unlock-user")
	ui.Type("id:remote-unlock-user", "mia")
	ui.Type("id:remote-unlock-password", "right")
	ui.Submit("id:remote-unlock-password")
	ui.WaitForGone("id:remote-unlock", 3*time.Second)
	if want := []string{"mia:wrong", "mia:right"}; !slices.Equal(answers, want) {
		t.Fatalf("the computer was answered %q, want %q", answers, want)
	}

	// Pictures from before the question say nothing; those after a pause say the computer was unlocked.
	ui.Post(ask)
	ui.WaitFor("id:remote-unlock", 3*time.Second)
	ui.Post(func() { rd.VideoPictures(12) })
	ui.Settle()
	if !ui.Exists("id:remote-unlock") {
		t.Fatal("pictures from before the question took it away")
	}
	ui.Post(func() { rd.VideoPictures(0); rd.VideoPictures(3) })
	ui.WaitForGone("id:remote-unlock", 3*time.Second)
	if len(answers) != 2 {
		t.Fatalf("a computer unlocked in another way was answered: %q", answers)
	}
}

// lockedHost is a videoHost that shows nothing until it is given the account.
type lockedHost struct {
	videoHost
	mu   sync.Mutex
	ask  remote.AuthRequester
	open bool
}

func (h *lockedHost) SetAuthRequester(ask remote.AuthRequester) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ask = ask
}

func (h *lockedHost) Next(ctx context.Context) (remote.Frame, error) {
	for req := (remote.AuthRequest{NeedUsername: true}); ; req.Message = "Authentication failed." {
		h.mu.Lock()
		ask, open := h.ask, h.open
		h.mu.Unlock()
		if open {
			return h.videoHost.Next(ctx)
		}
		user, password, err := ask(ctx, req)
		if err != nil {
			return nil, err
		}
		if user == "" && password == "" {
			return nil, errors.New("authentication canceled")
		}
		h.mu.Lock()
		h.open = user == "mia" && password == "right"
		h.mu.Unlock()
	}
}

// RemoteDesktopUnlock unlocks a computer through its video session, and gives up on one.
func RemoteDesktopUnlock(t *testing.T) {
	if caps, err := codec.Encoders(); err != nil || len(caps) == 0 {
		t.Skipf("no H.264 encoder here: %v", err)
	}
	if caps, err := codec.Decoders(); err != nil || len(caps) == 0 {
		t.Skipf("no H.264 decoder here: %v", err)
	}
	screen := &fakeHostScreen{}
	d := startVideoHost(t, screen, func(ctx context.Context, stream io.ReadWriteCloser, cfg remote.Config) error {
		cfg.Capturer = &lockedHost{videoHost: videoHost{screen}}
		return remote.New(cfg).Serve(ctx, stream)
	})
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(1100, 760), fixture.EnglishStorage(nil))
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	ui.Post(app.RemoteDesktop.Show)
	unlock := func(password string) {
		ui.Clear("id:remote-unlock-user")
		ui.Type("id:remote-unlock-user", "mia")
		ui.Type("id:remote-unlock-password", password)
		ui.Press("id:remote-unlock-submit")
	}
	ui.WaitFor("id:remote-unlock", 20*time.Second)
	unlock("wrong")
	ui.WaitFor("id:remote-unlock-refused", 10*time.Second)
	unlock("right")
	ui.WaitForGone("id:remote-unlock", 3*time.Second)
	// The view counts pictures by the clock, which stands still while a test waits.
	ui.WaitUntil(10*time.Second, func() bool {
		ui.Advance(200 * time.Millisecond)
		return fixture.ReadState(ui, app.RemoteDesktop.VideoStats.GetUntracked).FPS > 0
	})
	if ui.Exists("id:remote-unlock") {
		t.Fatal("the unlocked computer asks again")
	}

	ui.Post(app.RemoteDesktop.Start)
	ui.WaitFor("id:remote-unlock-cancel", 20*time.Second)
	ui.Press("id:remote-unlock-cancel")
	ui.WaitFor("id:remote-desktop-notice >> text:The computer is still locked.", 10*time.Second)
}

// RemoteDesktopNoScreenSharing says what to turn on when a locked Mac cannot be unlocked from afar, before the session connected and after, and tries again when asked.
func RemoteDesktopNoScreenSharing(t *testing.T) {
	var sessions atomic.Int32
	var connects atomic.Bool
	screen := &fakeHostScreen{}
	d := startVideoHost(t, screen, func(ctx context.Context, stream io.ReadWriteCloser, cfg remote.Config) error {
		sessions.Add(1)
		if connects.Load() {
			cfg.Capturer = &unreachableLock{videoHost{screen}}
			_ = remote.New(cfg).Serve(ctx, stream)
		}
		return errors.New(protocol.RemoteDesktopNoScreenSharing)
	})
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(1100, 760), fixture.EnglishStorage(nil))
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	ui.Post(app.RemoteDesktop.Show)
	const notice = "id:remote-desktop-notice >> text:/turn on Screen Sharing in its System Settings/"
	ui.WaitFor(notice, 20*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-no-screen-sharing")
	if ui.Exists("id:remote-desktop-frame") {
		t.Fatal("frames replaced the reason")
	}
	connects.Store(true)
	ui.Press("id:remote-desktop-retry")
	ui.WaitUntil(20*time.Second, func() bool { return sessions.Load() == 2 })
	ui.WaitFor(notice, 20*time.Second)
}

// unreachableLock is a videoHost whose lock screen cannot be reached.
type unreachableLock struct{ videoHost }

func (*unreachableLock) Next(context.Context) (remote.Frame, error) {
	return nil, remote.ErrScreenSharingUnavailable
}
