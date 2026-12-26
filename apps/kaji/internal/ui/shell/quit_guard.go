package shell

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// quitConfirmWindow is how soon a second quit request must follow the first to go through (T3 Code's QuitHold "press twice to quit").
const quitConfirmWindow = 2 * time.Second

const quitGuardToastID = "quit-guard"

// installQuitGuard keeps an accidental quit from stopping running sessions and deploys: when quitting would stop the local daemon (inside the app, or managed without keep-running) while some run, the first request is canceled with a toast and a second one within quitConfirmWindow quits. For a managed daemon the toast's action keeps it running and quits at once.
func installQuitGuard(cx *core.Scope, app *state.AppState, window *desktop.Window) {
	var firstAsk time.Time
	desktop.OnQuitRequest(cx, func(q *desktop.QuitRequest) {
		if q.Forced() || !app.Lifecycle.QuitGuard.Get() {
			return
		}
		var running []string
		if n := app.SessionsStoppedByQuit(); n > 0 {
			running = append(running, locales.QuitGuardSessionsRunning(cx, n))
		}
		if n := app.DeploysStoppedByQuit(); n > 0 {
			running = append(running, locales.QuitGuardDeploysRunning(cx, n))
		}
		if app.Cloudflare.Unsaved() {
			running = append(running, locales.QuitGuardCloudflareUnsaved(cx))
		}
		if len(running) == 0 {
			return
		}
		now := cx.Now()
		if !firstAsk.IsZero() && now.Sub(firstAsk) <= quitConfirmWindow {
			firstAsk = time.Time{}
			return
		}
		firstAsk = now
		q.Cancel()
		bringBack(window)
		toast := ui.ToastContent{
			ID:          quitGuardToastID,
			Type:        ui.ToastWarning,
			Title:       strings.Join(running, locales.DaemonBusySeparator(cx)),
			Description: locales.QuitGuardPressAgain(cx, shortcuts.Display(cx, "mod+q")),
		}
		// Only a daemon the app runs out of process can outlive it.
		if app.Lifecycle.Mode.GetUntracked() == string(localdaemon.ModeManaged) {
			toast.Action = locales.QuitGuardKeepDaemon(cx)
			toast.OnAction = func() {
				app.SetKeepDaemonRunning(true)
				// The request comes back through this handler, which now lets it through.
				desktop.RequestQuit(cx)
			}
		}
		app.Toasts.Show(toast)
	})
}
