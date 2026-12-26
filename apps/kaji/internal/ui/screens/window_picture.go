package screens

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/windowshot"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// windowPictureTimeout bounds macOS's own capture, which waits for the window server and takes well over ten seconds on a busy computer.
const windowPictureTimeout = 45 * time.Second

// WindowPicture registers the key of state.ActionWindowPicture with the operating system: it takes a picture of the window in front, brings Kaji forward and puts the picture into the message being written. The permission to see other apps' windows is asked for the first time the user takes one.
func WindowPicture(cx *core.Scope, app *state.AppState) {
	if !windowshot.Supported {
		return
	}
	taking := false
	show := func() {
		if w := desktop.MainWindow(cx); w != nil {
			w.Focus()
		}
	}
	take := func(front int) {
		taking = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), windowPictureTimeout)
			defer cancel()
			p, err := state.TakeWindowPicture(ctx, front)
			cx.Post(func() {
				taking = false
				show()
				switch {
				case errors.Is(err, windowshot.ErrNoWindow):
					app.NotifyInfo(locales.WindowPictureNone(cx))
				case err != nil:
					app.NotifyError(err.Error())
				default:
					app.AddWindowPicture(p)
				}
			})
		}()
	}
	refused := func() {
		show()
		app.Toasts.Show(ui.ToastContent{
			Type: ui.ToastError, Title: locales.WindowPictureRefused(cx), Action: locales.WindowPictureAllow(cx),
			OnAction: func() {
				desktop.GuidePermission(cx, core.PermissionScreenRecording, desktop.GuideOptions{}, func(core.PermissionStatus) {})
			},
		})
	}
	run := func() {
		if taking {
			return
		}
		// Read before anything of Kaji shows, which would then be in front.
		front := desktop.FrontmostApp(cx).PID
		cx.PermissionStatus(core.PermissionScreenRecording, func(s core.PermissionStatus) {
			if s.Allowed() {
				take(front)
				return
			}
			cx.RequestPermission(core.PermissionScreenRecording, func(s core.PermissionStatus) {
				if s.Allowed() {
					take(front)
					return
				}
				refused()
			})
		})
	}
	app.Shell.WindowPicture.Set(run)
	cx.Cleanup(func() { app.Shell.WindowPicture.Set(nil) })
	// The system tells which app is in front only while someone reads it, so that starts with the key and not with the press.
	cx.Effect(func() {
		if app.Shell.ShortcutCombo(state.ActionWindowPicture) != "" {
			desktop.FrontmostApp(cx)
		}
	})
	systemKey(cx, app, state.ActionWindowPicture, run)
}

// systemKey keeps the key of the ScopeSystem action id registered with the operating system, which runs run whichever app is in front.
func systemKey(cx *core.Scope, app *state.AppState, id string, run func()) {
	cx.Effect(func() {
		combo := app.Shell.ShortcutCombo(id)
		if combo == "" {
			app.Shell.SetSystemKey(id, nil)
			return
		}
		app.Shell.SetSystemKey(id, desktop.RegisterHotKey(cx, combo, func() { cx.Untrack(run) }))
	})
}
