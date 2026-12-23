package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sharedDirectoryStatus says whether a shared directory was linked, or why it was skipped.
func sharedDirectoryStatus(cx *core.Scope, d protocol.WorktreeSharedDirectory) string {
	if d.Linked {
		return locales.SetupSharedLinked(cx)
	}
	switch d.Reason {
	case protocol.SharedDirSkipUnsafe:
		return locales.SetupSharedSkipUnsafe(cx)
	case protocol.SharedDirSkipMissing:
		return locales.SetupSharedSkipMissing(cx)
	case protocol.SharedDirSkipNotDirectory:
		return locales.SetupSharedSkipNotDirectory(cx)
	case protocol.SharedDirSkipNotIgnored:
		return locales.SetupSharedSkipNotIgnored(cx)
	case protocol.SharedDirSkipExists:
		return locales.SetupSharedSkipExists(cx)
	}
	return locales.SetupSharedSkipFailed(cx)
}

// setupSharedDirectories lists the setup run's shared directories below the setup header: a link icon for each one linked from the main checkout, a warning with the reason for each one skipped.
func setupSharedDirectories(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	dirs := func() []protocol.WorktreeSharedDirectory {
		if snap := app.SelectedWorkspaceSetup(); snap != nil {
			return snap.Detail.SharedDirectories
		}
		return nil
	}
	return core.Each(dirs, func(d protocol.WorktreeSharedDirectory) string { return d.Path },
		func(cx *core.Scope, item func() protocol.WorktreeSharedDirectory, _ func() int) core.Node {
			return core.View{
				TestID: "setup-shared-" + item().Path,
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 12), Borders: core.Edges{Top: 1}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						if item().Linked {
							return theme.Icon(lucide.FolderSymlink, 13, colors.Muted)
						}
						return theme.Icon(lucide.TriangleAlert, 13, func() core.Color { return theme.StatusWarning(cx.Dark()) })
					}),
					core.Text{
						ContentFunc: func() string { return item().Path },
						MaxLines:    1,
						Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
					core.Text{
						ContentFunc: func() string { return sharedDirectoryStatus(cx, item()) },
						MaxLines:    1,
						Style:       core.Style{FontSize: 11, FlexShrink: core.NoShrink},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
				},
			}
		})
}
