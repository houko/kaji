package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// editorViewerToggle switches between the rendered preview and the source of files that have both, or the pages and the editor of an Office document; the choice is remembered per extension.
func editorViewerToggle(cx *core.Scope, app *state.AppState) core.Node {
	hasBoth := func() bool {
		t, ok := app.ActiveOpenFileTab()
		return ok && workspace.TwoViewers(t)
	}
	return core.Show{
		When: hasBoth,
		Then: func(cx *core.Scope) core.Node {
			viewer := func() string {
				t, _ := app.ActiveOpenFileTab()
				return app.FileViewer(t.Path, t.Kind)
			}
			set := func(v string) {
				if p := app.OpenFilePath.GetUntracked(); p != "" {
					app.SetFileViewer(p, v)
				}
			}
			return core.View{
				TestID: "editor-viewer-toggle",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
				Children: []core.Node{
					motion.IconButton{
						TestID:    "editor-view-preview",
						Icon:      lucide.Eye,
						Size:      26,
						Selected:  func() bool { return viewer() == state.FileViewerPreview },
						LabelFunc: func() string { return locales.EditorViewPreview(cx) },
						OnPress:   func() { set(state.FileViewerPreview) },
					},
					motion.IconButton{
						TestID: "editor-view-source",
						Icon: func() *core.SVG {
							if workspace.OfficeOpen(app) {
								return lucide.Pencil()
							}
							return lucide.CodeXml()
						},
						Size:     26,
						Selected: func() bool { return viewer() == state.FileViewerSource },
						LabelFunc: func() string {
							if workspace.OfficeOpen(app) {
								return locales.EditorViewEdit(cx)
							}
							return locales.EditorViewSource(cx)
						},
						OnPress: func() { set(state.FileViewerSource) },
					},
				},
			}
		},
	}
}

// editorOfflineBanner says the active tab shows the copy kept from the last time the file was viewed, while its host is unreachable (Alma's viewed files cached offline).
func editorOfflineBanner(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	offlineAt := func() time.Time {
		if t, ok := app.ActiveOpenFileTab(); ok {
			return t.OfflineAt
		}
		return time.Time{}
	}
	return core.Show{
		When: func() bool { return !offlineAt().IsZero() },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "editor-offline-banner",
				Role:   core.RoleStatus,
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
					Padding:    core.Symmetric(6, 12),
					Borders:    core.Edges{Bottom: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					theme.Icon(lucide.CloudOff, 14, colors.Muted),
					theme.Textf(func() string {
						return locales.EditorOfflineCopy(cx, workspace.OfflineCopyTime(cx, offlineAt(), cx.WallTime()))
					}, 12, ui.Medium, colors.Muted),
				},
			}
		},
	}
}

// editorConflictBanner warns that the open file changed or was deleted on disk (Paseo FileConflictAlert). A changed file offers Overwrite and Reload; a deleted file keeps the open copy, which Save writes back.
func editorConflictBanner(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	diskState := func() string {
		t, ok := app.ActiveOpenFileTab()
		if !ok {
			return ""
		}
		return t.DiskState
	}
	return core.Show{
		When: func() bool { return diskState() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "editor-conflict-banner",
				Role:   core.RoleAlert,
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Wrap:       core.Wrap,
					Gap:        10,
					Padding:    core.Symmetric(8, 12),
					Borders:    core.Edges{Bottom: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Surface(), BorderColors: core.EdgeColors{Bottom: theme.StatusWarning(cx.Dark())}}
				},
				Children: []core.Node{
					theme.Icon(lucide.TriangleAlert, 15, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(160), Gap: 2},
						Children: []core.Node{
							theme.Textf(func() string {
								if diskState() == state.DiskDeleted {
									return locales.FileDeletedOnDisk(cx)
								}
								return locales.FileChangedOnDisk(cx)
							}, 12.5, ui.Medium, colors.Text),
							theme.Textf(func() string {
								if diskState() == state.DiskDeleted {
									return locales.FilePreservedDescription(cx)
								}
								return locales.FileConflictDescription(cx)
							}, 11.5, ui.Regular, colors.Muted),
						},
					},
					core.Show{
						When: func() bool { return diskState() == state.DiskChanged },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									motion.Action{
										TestID:   "editor-conflict-overwrite",
										TextFunc: func() string { return locales.FileOverwrite(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.OverwriteOpenFile(app.OpenFilePath.GetUntracked()) },
									},
									motion.Action{
										TestID:   "editor-conflict-reload",
										TextFunc: func() string { return locales.FileReload(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.ReloadOpenFile(app.OpenFilePath.GetUntracked()) },
									},
								},
							}
						},
					},
				},
			}
		},
	}
}
