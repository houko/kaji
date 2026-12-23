package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// PhoneContact is the page of who does the work: employee id, or the agent of the workspace id stands for (state.ContactWorkspace).
func PhoneContact(cx *core.Scope, app *state.AppState, s *PhoneStudio, id string) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		if ws, ok := state.ContactWorkspace(id); ok {
			return workspaceContact(cx, app, ws)
		}
		return s.control.staffPage(cx)
	})
}

// workspaceContact is a workspace whose agent is nobody of the company.
func workspaceContact(cx *core.Scope, app *state.AppState, id string) core.Node {
	colors := phone.ColorsOf(cx)
	row := func() state.ControlRow {
		for _, r := range app.Control.Rows.Get() {
			if r.HostID == "" && r.Workspace.ID == id {
				return r
			}
		}
		return state.ControlRow{}
	}
	return core.View{TestID: "phone-contact", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return "" }, phone.Back(cx, app), nil),
		core.Show{When: func() bool { return row().Key != "" }, Then: func(cx *core.Scope) core.Node {
			return phone.Column("phone-contact-body",
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14, Padding: core.Edges{Top: 2, Left: phone.Inset, Right: phone.Inset, Bottom: 18}}, Children: []core.Node{
					phone.RowAvatar(cx, app, row, 52, colors.Background),
					core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 1}, Children: []core.Node{
						core.Text{Role: core.RoleHeader, ContentFunc: func() string { return phone.RowName(row()) }, MaxLines: 2, Style: phone.TypePerson, StyleFunc: ui.Colored(colors.Text)},
						phone.Label(func() string { return phone.RowPlace(app, row()) }, phone.TypeBody, colors.Muted, 2),
					}},
				}},
				phone.Actions(cx, phone.ActionRow{TestID: "phone-contact-chat", Icon: lucide.MessageCircle, Text: func() string { return locales.StudioControlOpenChat(cx) }, Push: true, OnPress: func() { app.Control.Open(row()) }}),
			)
		}},
	}}
}
