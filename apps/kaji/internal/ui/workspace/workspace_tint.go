package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// headerTint is the open workspace's tint, its own or its project's, "" for none (Amp: a thread's colour tints its title bar).
func headerTint(app *state.AppState) func() string {
	return func() string {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.WorkspaceTint(*ws)
		}
		return ""
	}
}

// headerLabels shows the open workspace's labels in its header; pressing one filters the sidebar by it.
func headerLabels(cx *core.Scope, app *state.AppState) core.Node {
	labels := func() []protocol.WorkspaceLabel {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.WorkspaceLabels(*ws)
		}
		return nil
	}
	return core.Show{
		When: func() bool { return len(labels()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style:    core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{shellkit.LabelChips(cx, app, "ws-header-label-", labels)},
			}
		},
	}
}
