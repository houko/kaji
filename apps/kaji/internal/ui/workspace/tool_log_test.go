//go:build !js

package workspace

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

func logLines(from, to int) string {
	var b strings.Builder
	for i := from; i < to; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func TestToolLogFollowsARunningCommand(t *testing.T) {
	var output *core.Signal[string]
	var running *core.Signal[bool]
	start := func(t *testing.T, text string, runs bool) *nsgotest.App {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			cx.SetTheme(theme.PhoneTheme(""))
			output, running = core.NewSignal(cx, text), core.NewSignal(cx, runs)
			app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
			return selectableToolLog(cx, app, output.Get, running.Get, nil)
		})
		app.Settle()
		return app
	}
	offset := func(app *nsgotest.App) core.Points { return app.Find("id:tool-log").Offset.Y }
	atEnd := func(app *nsgotest.App) bool {
		v := app.Find("id:tool-log")
		return v.Offset.Y > 0 && v.Offset.Y+v.Frame.Size.Height >= v.Content.Height-2
	}
	set := func(app *nsgotest.App, text string, runs bool) {
		app.Post(func() { output.Set(text); running.Set(runs) })
		app.Settle()
	}

	t.Run("growing", func(t *testing.T) {
		app := start(t, logLines(0, 5), true)
		for _, text := range []string{logLines(0, 80), logLines(0, 120), logLines(300, 460)} {
			set(app, text, true)
			if !atEnd(app) {
				t.Fatalf("the last line is not shown: offset %v of %v", offset(app), app.Find("id:tool-log").Content.Height)
			}
		}
		set(app, logLines(300, 500), false)
		if !atEnd(app) {
			t.Fatal("the command's last output is not shown")
		}
		// It is over: the log stays where the reader puts it.
		app.Scroll("id:tool-log", -300)
		at := offset(app)
		set(app, logLines(300, 520), false)
		if offset(app) != at {
			t.Fatalf("the log moved from %v to %v", at, offset(app))
		}
	})
	t.Run("scrolled up", func(t *testing.T) {
		app := start(t, logLines(0, 80), true)
		app.Scroll("id:tool-log", -400)
		at := offset(app)
		set(app, logLines(0, 120), true)
		if offset(app) != at {
			t.Fatalf("the reader was moved from %v to %v", at, offset(app))
		}
		set(app, logLines(0, 130), false)
		if offset(app) != at {
			t.Fatalf("the end of the command moved the reader from %v to %v", at, offset(app))
		}
	})
	t.Run("scrolled up slowly", func(t *testing.T) {
		app := start(t, logLines(0, 80), true)
		for range 20 {
			app.Scroll("id:tool-log", -0.8)
		}
		at := offset(app)
		set(app, logLines(0, 120), true)
		if offset(app) != at {
			t.Fatalf("the reader was moved from %v to %v", at, offset(app))
		}
	})
	t.Run("back at the end", func(t *testing.T) {
		app := start(t, logLines(0, 80), true)
		app.Scroll("id:tool-log", -400)
		app.Scroll("id:tool-log", 100000)
		set(app, logLines(0, 120), true)
		if !atEnd(app) {
			t.Fatal("back at the end, the log does not follow again")
		}
	})
	t.Run("selecting", func(t *testing.T) {
		app := start(t, logLines(0, 80), true)
		at := offset(app)
		app.MouseDown("id:tool-log", core.MouseButtonLeft)
		app.MouseUp("id:tool-log", core.MouseButtonLeft)
		set(app, logLines(0, 120), true)
		if offset(app) != at {
			t.Fatalf("the text being selected moved from %v to %v", at, offset(app))
		}
		app.Press("id:tool-new-output")
		app.Settle()
		if !atEnd(app) {
			t.Fatal("the new output does not show its last line")
		}
	})
	t.Run("finished", func(t *testing.T) {
		app := start(t, logLines(0, 120), false)
		if offset(app) != 0 {
			t.Fatalf("a finished log opens at %v, not at its start", offset(app))
		}
	})
}
