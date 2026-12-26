package forms

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// CopyDaemonDiagnostics copies the daemon's redacted diagnostics.request report (process, config, sessions, providers, tools, log tail).
func CopyDaemonDiagnostics(cx *core.Scope, app *state.AppState) {
	go func() {
		report, err := app.FetchDaemonDiagnostics()
		app.Scope.Post(func() {
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			cx.SetClipboard(report)
			app.NotifyInfo(locales.DiagnosticsDaemonCopied(cx))
		})
	}()
}
