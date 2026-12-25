package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/secretsview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsSecrets is Settings → Secrets: the daemon's secrets, which every workspace's sessions, terminals and scripts get, and what masking can and cannot hide.
func settingsSecrets(cx *core.Scope, app *state.AppState) core.Node {
	return secretsview.Section(cx, app, secretsview.Options{
		TestID: "settings-secrets",
		Title:  sectionTitle(cx, locales.SecretsTitle),
		Scope:  protocol.SecretScopeDaemon,
		Footer: func() string { return locales.SecretsSubtitle(cx) + "\n\n" + locales.SecretsModelNote(cx) },
	})
}
