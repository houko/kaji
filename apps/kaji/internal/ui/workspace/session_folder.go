package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// sessionFolderAction says what leads to the worktree of f, which may have a workspace already.
func sessionFolderAction(cx *core.Scope, f state.SessionFolder) string {
	if f.WorkspaceID != "" {
		return locales.SessionFolderGo(cx)
	}
	return locales.SessionFolderOpen(cx)
}

// sessionFolderCallout says over the conversation that its session works in another worktree than its own, whose files and changes this workspace does not show, and leads there.
func sessionFolderCallout(cx *core.Scope, app *state.AppState) core.Node {
	folder := core.NewMemo(cx, app.SelectedSessionFolder).Get
	return core.Show{When: func() bool { return folder().Dir != "" }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{
			TestID: "session-folder-callout",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 6, Padding: core.Symmetric(5, 7)},
					Children: []core.Node{
						theme.Icon(lucide.FolderGit2, 13, colors.Muted),
						core.Text{ContentFunc: func() string { return locales.SessionFolder(cx, state.DisplayDir(folder().Dir)) }, MaxLines: 1,
							Style: core.Style{FontSize: 12, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
					},
				},
				motion.Action{
					TestID:   "session-folder-open",
					TextFunc: func() string { return sessionFolderAction(cx, folder()) },
					Icon:     lucide.ArrowRight,
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					Disabled: func() bool { return app.WorkspaceCreation.Get() != nil },
					OnPress:  func() { app.OpenSessionFolder(core.Untracked(cx, folder)) },
				},
				motion.IconButton{
					TestID:    "session-folder-close",
					Icon:      lucide.X,
					Size:      22,
					LabelFunc: func() string { return locales.ReviewDismiss(cx) },
					OnPress:   func() { app.CloseFolderNotice(core.Untracked(cx, folder)) },
				},
			},
		}
	}}
}

// phoneFolderNotice is sessionFolderCallout on a phone.
func phoneFolderNotice(cx *core.Scope, app *state.AppState) core.Node {
	folder := core.NewMemo(cx, app.SelectedSessionFolder).Get
	return core.Show{When: func() bool { return folder().Dir != "" }, Then: func(cx *core.Scope) core.Node {
		return phoneNotice{TestID: "session-folder", Icon: lucide.FolderGit2, Tint: phone.ColorsOf(cx).Muted, Text: func() string { return locales.SessionFolder(cx, folder().Name()) },
			ActionID: "session-folder-open", Action: func() string {
				if app.WorkspaceCreation.Get() != nil {
					return ""
				}
				return sessionFolderAction(cx, folder())
			}, Run: func() { app.OpenSessionFolder(core.Untracked(cx, folder)) },
			More: func() []phone.ActionRow {
				return []phone.ActionRow{{TestID: "session-folder-close", Icon: lucide.X, Text: func() string { return locales.ReviewDismiss(cx) }, OnPress: func() { app.CloseFolderNotice(core.Untracked(cx, folder)) }}}
			}}
	}}
}
