package shell

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/localdaemon"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/shortcuts"
	"github.com/yldm/kaji/locales"
)

// quitConfirmWindow is how soon a second quit request must follow the first to go through (T3 Code's QuitHold "press twice to quit").
const quitConfirmWindow = 2 * time.Second

const quitGuardToastID = "quit-guard"

// installQuitGuard keeps an accidental quit from stopping running agents: when quitting would stop the local daemon (inside the app, or managed without keep-running) while agents run, the first request is canceled with a toast and a second one within quitConfirmWindow quits. For a managed daemon the toast's action keeps it running and quits at once.
func installQuitGuard(cx *core.Scope, app *state.AppState) {
	var firstAsk time.Time
	desktop.OnQuitRequest(cx, func(q *desktop.QuitRequest) {
		if q.Forced() || !app.Lifecycle.QuitGuard.Get() {
			return
		}
		n := app.AgentsStoppedByQuit()
		if n == 0 {
			return
		}
		now := cx.Now()
		if !firstAsk.IsZero() && now.Sub(firstAsk) <= quitConfirmWindow {
			firstAsk = time.Time{}
			return
		}
		firstAsk = now
		q.Cancel()
		toast := ui.ToastContent{
			ID:          quitGuardToastID,
			Type:        ui.ToastWarning,
			Title:       locales.QuitGuardAgentsRunning(cx, n),
			Description: locales.QuitGuardPressAgain(cx, shortcuts.Display(cx, "mod+q")),
		}
		// Only a daemon the app runs out of process can outlive it.
		if app.Lifecycle.Mode.GetUntracked() == string(localdaemon.ModeManaged) {
			toast.Action = locales.QuitGuardKeepDaemon(cx)
			toast.OnAction = func() {
				app.SetKeepDaemonRunning(true)
				// The guard runs only on desktop, so this is desktop.RequestQuit without its availability check, which a simulated test environment fails; the request comes back through this handler, which now lets it through.
				cx.RequestQuit()
			}
		}
		app.Toasts.Show(toast)
	})
}
