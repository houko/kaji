//go:build !js

package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm/kaji/packages/daemon/server"
)

// The main window opens at the frame stored at the last quit rather than at Run's size.
func TestKajiMainWindowOpensAtSavedFrame(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.StartApp(t, appMain(func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}), nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), fixture.EnglishStorage(map[string]string{
		"kaji.windowState": `{"version":0,"value":{"X":140,"Y":90,"Width":1100,"Height":720,"Maximized":false,"Saved":true}}`,
	}))
	app.WaitFor("id:home-surface", 5*time.Second)
	want := core.WindowFrame{X: 140, Y: 90, Move: true, Width: 1100, Height: 720}
	for _, s := range app.Opened {
		if s.Main {
			if s.Frame != want {
				t.Fatalf("the main window opened at %+v, want %+v", s.Frame, want)
			}
			return
		}
	}
	t.Fatal("no main window opened")
}
