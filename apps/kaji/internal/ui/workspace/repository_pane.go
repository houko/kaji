package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// repositoryUnavailable stands in a repository tab that was restored where there is no repository view: no Git checkout, an older daemon, or one that lets this client only look.
func repositoryUnavailable(cx *core.Scope) core.Node {
	return core.View{
		TestID: "repository-unavailable",
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24)},
		Children: []core.Node{
			motion.Dial(cx, "pane-repository"),
			theme.Textf(func() string { return locales.RepositoryUnavailable(cx) }, 14, ui.Medium, ui.ColorsOf(cx).Text),
		},
	}
}
