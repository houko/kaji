//go:build !js

package hosts

import (
	"context"
	"io"
	"net"
	"net/url"
	"slices"
	"strings"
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
)

// cutLine carries connections to a daemon until they are cut.
type cutLine struct {
	addr string
	mu   sync.Mutex
	down bool
	ends []net.Conn
}

func newCutLine(t *testing.T, to string) *cutLine {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &cutLine{addr: ln.Addr().String()}
	t.Cleanup(func() { ln.Close(); l.set(true) })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", to)
			l.mu.Lock()
			if err != nil || l.down {
				l.mu.Unlock()
				in.Close()
				if out != nil {
					out.Close()
				}
				continue
			}
			l.ends = append(l.ends, in, out)
			l.mu.Unlock()
			for _, way := range [][2]net.Conn{{in, out}, {out, in}} {
				go func() {
					_, _ = io.Copy(way[0], way[1])
					way[0].Close()
				}()
			}
		}
	}()
	return l
}

// set breaks every connection and lets no new one through while down.
func (l *cutLine) set(down bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.down = down
	if down {
		for _, c := range l.ends {
			c.Close()
		}
		l.ends = nil
	}
}

// RemoteDesktopResumes breaks the connection under a remote desktop: the last picture stays, marked as old, and the view goes on by itself once the computer is back. Ending the control at the computer ends it for good.
func RemoteDesktopResumes(t *testing.T, video bool) {
	if caps, err := codec.Encoders(); video && (err != nil || len(caps) == 0) {
		t.Skipf("no H.264 encoder here: %v", err)
	}
	if caps, err := codec.Decoders(); video && (err != nil || len(caps) == 0) {
		t.Skipf("no H.264 decoder here: %v", err)
	}
	screen := &fakeHostScreen{}
	var sessions atomic.Int32
	d := startVideoHost(t, screen, func(ctx context.Context, stream io.ReadWriteCloser, cfg remote.Config) error {
		sessions.Add(1)
		if !video {
			return io.ErrUnexpectedEOF
		}
		return remote.New(cfg).Serve(ctx, stream)
	})
	to, err := url.Parse(d.WSURL())
	if err != nil {
		t.Fatal(err)
	}
	line := newCutLine(t, to.Host)
	to.Host = line.addr
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: to.String(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(1100, 760), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	ui.Post(app.RemoteDesktop.Show)
	picture := "id:remote-desktop-screen"
	if video {
		picture = "id:session"
	}
	// clicks reports that a click on the picture reaches the host, which needs a picture.
	clicks := func() {
		t.Helper()
		ui.WaitFor(picture, 20*time.Second)
		screen.reset()
		mid := centerOf(ui, picture)
		ui.WaitUntil(10*time.Second, func() bool {
			ui.Advance(16 * time.Millisecond)
			ui.MouseDownAt(picture, mid, core.MouseButtonLeft)
			ui.MouseUpAt(picture, mid, core.MouseButtonLeft)
			return slices.ContainsFunc(screen.all(), func(in string) bool {
				return strings.HasSuffix(in, "held 1") || strings.HasPrefix(in, "button ") || strings.HasPrefix(in, "click ")
			})
		})
	}
	clicks()

	line.set(true)
	ui.WaitFor("id:remote-desktop-still", 10*time.Second)
	if app.RemoteDesktop.Still.GetUntracked().Pixels == nil {
		t.Fatal("the last picture is gone")
	}
	ui.WaitFor("id:remote-desktop-still >> text:Reconnecting", 3*time.Second)
	ui.Settle()
	name := "remote-desktop-reconnecting-frames"
	if video {
		name = "remote-desktop-reconnecting"
	}
	shotBothThemes(t, ui, app, ui, name)
	line.set(false)
	ui.WaitForGone("id:remote-desktop-still", 40*time.Second)
	clicks()
	switch n := sessions.Load(); {
	case video && n != 2:
		t.Fatalf("%d video sessions, want one before the break and one after", n)
	case !video && n != 1:
		t.Fatalf("%d video sessions, want none after the first failed", n)
	}

	ui.Post(app.RemoteDesktop.StopAll)
	ui.WaitFor("id:remote-desktop-retry", 10*time.Second)
	ui.WaitFor("text:remote control was ended on this computer", 5*time.Second)
	ui.Advance(3 * time.Second)
	if app.RemoteDesktop.Resuming.GetUntracked() || app.RemoteDesktop.Phase.GetUntracked() != state.RemoteDesktopEnded {
		t.Fatal("the view starts again although the control was ended at the computer")
	}
}
