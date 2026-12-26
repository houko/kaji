package thread

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// phoneFolderNotice is sessionFolderCallout on a phone.
func phoneFolderNotice(cx *core.Scope, app *state.AppState) core.Node {
	folder := core.NewMemo(cx, app.SelectedSessionFolder).Get
	return core.Show{When: func() bool { return folder().Dir != "" }, Then: func(cx *core.Scope) core.Node {
		return phoneNotice{TestID: "session-folder", Icon: lucide.FolderGit2, Tint: phone.ColorsOf(cx).Muted, Text: func() string { return locales.SessionFolder(cx, folder().Name()) },
			ActionID: "session-folder-open", Action: func() string {
				if app.WorkspaceCreation.Get() != nil {
					return ""
				}
				return workspace.SessionFolderAction(cx, folder())
			}, Run: func() { app.OpenSessionFolder(core.Untracked(cx, folder)) },
			More: func() []phone.ActionRow {
				return []phone.ActionRow{{TestID: "session-folder-close", Icon: lucide.X, Text: func() string { return locales.ReviewDismiss(cx) }, OnPress: func() { app.CloseFolderNotice(core.Untracked(cx, folder)) }}}
			}}
	}}
}
