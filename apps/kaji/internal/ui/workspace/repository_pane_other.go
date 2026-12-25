//go:build js || ios || android

package workspace

import (
	"github.com/nsgo-dev/nsgo/core"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// repositoryPane is the repository view, which phones and the web leave out (AppState.RepositoryPaneAvailable).
type repositoryPane struct {
	cx  *core.Scope
	app *state.AppState
}

func newRepositoryPane(cx *core.Scope, app *state.AppState) *repositoryPane {
	return &repositoryPane{cx: cx, app: app}
}

func (p *repositoryPane) keeper() core.Node { return core.Group{} }

func (p *repositoryPane) node(cx *core.Scope) core.Node { return repositoryUnavailable(cx) }
