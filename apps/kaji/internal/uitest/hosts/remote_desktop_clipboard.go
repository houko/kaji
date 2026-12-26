//go:build !js

package hosts

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-media/codec"
	remote "github.com/nsgo-dev/nsgo-remote/server"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// fakeHostClipboard is a host's clipboard in memory.
type fakeHostClipboard struct {
	mu    sync.Mutex
	count int64
	c     remote.ClipboardContent
}

func (h *fakeHostClipboard) ChangeCount() (int64, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.count, true
}

func (h *fakeHostClipboard) Read() (remote.ClipboardContent, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.c, nil
}

func (h *fakeHostClipboard) Write(c remote.ClipboardContent) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.c = c
	h.count++
	return nil
}

// RemoteDesktopPhoneClipboard copies at a host a phone controls: the phone's clipboard changes only once its user takes the copy, and the host's only when they send theirs.
func RemoteDesktopPhoneClipboard(t *testing.T) {
	if caps, err := codec.Encoders(); err != nil || len(caps) == 0 {
		t.Skipf("no H.264 encoder here: %v", err)
	}
	if caps, err := codec.Decoders(); err != nil || len(caps) == 0 {
		t.Skipf("no H.264 decoder here: %v", err)
	}
	clip := &fakeHostClipboard{}
	_ = clip.Write(remote.ClipboardContent{Text: "copied before"})
	d := startVideoHost(t, &fakeHostScreen{}, func(ctx context.Context, stream io.ReadWriteCloser, cfg remote.Config) error {
		cfg.Clipboard = clip
		return remote.New(cfg).Serve(ctx, stream)
	})
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	ui.Post(func() { app.Scope.SetClipboard("mine") })
	here := func() string {
		var got string
		read := false
		ui.Post(func() { app.Scope.ReadClipboard(func(text string) { got, read = text, true }) })
		ui.WaitUntil(5*time.Second, func() bool { return read })
		return got
	}
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:session", 20*time.Second)

	// What the host's clipboard held before is there to take, without being offered.
	ui.WaitUntil(10*time.Second, func() bool { return app.RemoteDesktop.HostClip.GetUntracked() != nil })
	if ui.Exists("id:remote-desktop-clip-offer") {
		t.Fatal("the phone offers what was copied before it came")
	}
	time.Sleep(2 * time.Second) // past the start of the session
	_ = clip.Write(remote.ClipboardContent{Text: "https://example.com/report"})
	ui.WaitFor("id:remote-desktop-clip-offer", 10*time.Second)
	if got := here(); got != "mine" {
		t.Fatalf("a copy at the host put %q on the phone's clipboard", got)
	}
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-clip-offer")
	ui.Press("id:remote-desktop-clip-offer")
	ui.WaitUntil(5*time.Second, func() bool { return here() == "https://example.com/report" })
	ui.WaitForGone("id:remote-desktop-clip-offer", 3*time.Second)

	ui.Post(func() { app.Scope.SetClipboard("from the phone") })
	ui.Press("id:remote-desktop-options")
	ui.WaitFor("id:remote-desktop-clip-give", 3*time.Second)
	ui.Settle()
	ui.Screenshot("remote-desktop-clip-menu")
	ui.Press("id:remote-desktop-clip-give")
	ui.WaitUntil(5*time.Second, func() bool { c, _ := clip.Read(); return c.Text == "from the phone" })
}
