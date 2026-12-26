package sheets

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// WorkspaceRenameSheet is workspaceRenameDialog on a phone, without where the workspace came from, which its own page says.
func WorkspaceRenameSheet(cx *core.Scope, app *state.AppState, name, status *core.Signal[string], save func()) core.Node {
	return phone.Sheet{TestID: "workspace-rename-dialog", Open: func() bool { return app.RenameWorkspaceID.Get() != "" }, OnClose: func() { app.RenameWorkspaceID.Set("") }, Title: func() string { return locales.WorkspaceDetailsTitle(cx) }, Children: []core.Node{phone.Pad(12,
		phone.OrderField{TestID: "workspace-rename-input", Label: func() string { return locales.WorkspaceNameLabel(cx) }, Value: name.Get, OnChange: name.Set},
		phone.OrderField{TestID: "workspace-comment-input", Multiline: true, Label: func() string { return locales.WorkspaceStatusComment(cx) }, Value: status.Get, OnChange: status.Set},
		phone.Button{TestID: "workspace-rename-save", Kind: phone.Primary, Text: func() string { return locales.ActionSave(cx) }, Disabled: func() bool { return strings.TrimSpace(name.Get()) == "" || !phone.Online(app) }, OnPress: save},
	)}}
}
