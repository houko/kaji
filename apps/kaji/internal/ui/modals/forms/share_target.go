package forms

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// Share sheet targets: a new session, or an existing session's chat.
const (
	ShareTargetNew      = "new"
	ShareTargetExisting = "existing"
)

// ShareWorkspaces are where the session a share starts can work.
func ShareWorkspaces(app *state.AppState) []ui.Option[string] {
	var opts []ui.Option[string]
	for _, w := range app.Workspaces.Get() {
		if !w.Archived {
			opts = append(opts, ui.Option[string]{Value: w.ID, Label: w.Title, TestID: "share-workspace-" + w.ID})
		}
	}
	return opts
}

// ShareProviders are what the session a share starts can run on.
func ShareProviders(app *state.AppState) []ui.Option[string] {
	var opts []ui.Option[string]
	for _, p := range app.Providers.Get() {
		label := p.Label
		if label == "" {
			label = p.Provider
		}
		opts = append(opts, ui.Option[string]{Value: p.Provider, Label: label, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 14}})
	}
	return opts
}

// ShareProvider is the provider picked for the session a share starts, the composer's until one was.
func ShareProvider(app *state.AppState, provider *core.Signal[string]) string {
	if p := provider.Get(); p != "" {
		return p
	}
	return app.ComposerProvider.Get()
}

// ShareWorkspaceTitle is the title of the workspace with the ID, empty when there is none.
func ShareWorkspaceTitle(app *state.AppState, id string) string {
	for _, w := range app.Workspaces.Get() {
		if w.ID == id {
			return w.Title
		}
	}
	return ""
}
