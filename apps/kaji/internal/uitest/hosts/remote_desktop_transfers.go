//go:build !js

package hosts

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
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

// slowStream takes what the client sends at the speed of a slow line while slow is set.
type slowStream struct {
	io.ReadWriteCloser
	slow *atomic.Bool
}

func (s slowStream) Read(b []byte) (int, error) {
	if s.slow.Load() {
		time.Sleep(20 * time.Millisecond)
		b = b[:min(len(b), 16<<10)]
	}
	return s.ReadWriteCloser.Read(b)
}

// RemoteDesktopTransfers drops files on a host's screen: they show how far they are, can be canceled, and say when they arrived or why they did not.
func RemoteDesktopTransfers(t *testing.T) {
	if caps, err := codec.Encoders(); err != nil || len(caps) == 0 {
		t.Skipf("no H.264 encoder here: %v", err)
	}
	if caps, err := codec.Decoders(); err != nil || len(caps) == 0 {
		t.Skipf("no H.264 decoder here: %v", err)
	}
	desktop := t.TempDir()
	var slow, refuse atomic.Bool
	d := startVideoHost(t, &fakeHostScreen{}, func(ctx context.Context, stream io.ReadWriteCloser, cfg remote.Config) error {
		cfg.Files = &remote.Files{DropDir: func() (string, error) {
			if refuse.Load() {
				return "", errors.New("the disk is full")
			}
			return desktop, nil
		}}
		return remote.New(cfg).Serve(ctx, slowStream{stream, &slow})
	})
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(1100, 760), fixture.EnglishStorage(nil))
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:session", 20*time.Second)

	files := t.TempDir()
	file := func(name string, size int64) string {
		path := filepath.Join(files, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
		return "file://" + path
	}
	arrived := func(name string) bool {
		_, err := os.Stat(filepath.Join(desktop, name))
		return err == nil
	}

	slow.Store(true)
	ui.DropFiles("id:session", file("Recording.mov", 64<<20))
	ui.WaitFor("id:remote-transfer >> text:Recording.mov", 10*time.Second)
	ui.WaitFor("id:remote-transfer >> text:of 64", 5*time.Second)
	shotBothThemes(t, ui, app, ui, "remote-desktop-transfer")
	ui.Press("id:remote-transfer-cancel")
	ui.WaitUntil(10*time.Second, func() bool { return !ui.Exists("id:remote-transfer") })
	slow.Store(false)

	ui.DropFiles("id:session", file("notes.txt", 10))
	ui.WaitFor("text:The files are on the other computer's desktop", 10*time.Second)
	if !arrived("notes.txt") || arrived("Recording.mov") {
		t.Fatalf("the host kept notes.txt %v and the canceled Recording.mov %v", arrived("notes.txt"), arrived("Recording.mov"))
	}
	if ui.Exists("text:The files were not transferred") {
		t.Fatal("a transfer the user canceled is not an error")
	}

	refuse.Store(true)
	ui.DropFiles("id:session", file("more.txt", 10))
	ui.WaitFor("text:The files were not transferred", 10*time.Second)
	if ui.Exists("id:remote-transfer") {
		t.Fatal("a failed transfer must leave the screen")
	}
}
