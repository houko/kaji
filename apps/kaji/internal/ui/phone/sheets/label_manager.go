package sheets

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// LabelManagerSheet is labelManagerDialog on a phone: the labels, each of which opens to be renamed or removed, and a field that adds one. A workspace's own page puts labels on it.
func LabelManagerSheet(cx *core.Scope, app *state.AppState, name, color *core.Signal[string], create func()) core.Node {
	editing := core.NewSignal(cx, false)
	label := core.NewSignalFunc(cx, protocol.WorkspaceLabel{}, nil)
	cx.Effect(func() {
		if !app.LabelManagerOpen.Get() {
			editing.Set(false)
		}
	})
	return core.Group{
		phone.Sheet{TestID: "label-manager-dialog", Open: app.LabelManagerOpen.Get, OnClose: func() { app.LabelManagerOpen.Set(false) }, Title: func() string { return locales.LabelsTitle(cx) }, Children: []core.Node{
			core.Each(app.Labels.Get, func(l protocol.WorkspaceLabel) string { return l.ID }, func(cx *core.Scope, l func() protocol.WorkspaceLabel, _ func() int) core.Node {
				row := phone.ActionRow{TestID: "label-row-" + core.Untracked(cx, l).Name, Leading: phone.Swatch(func() core.Color { return theme.IdentityFill(l().Color) }), Text: func() string { return l().Name }, Push: true, OnPress: func() {
					label.Set(core.Untracked(cx, l))
					editing.Set(true)
				}}
				return core.Group{row, phone.Hairline(cx, row.Edge())}
			}),
			core.View{Style: core.Style{Gap: 10, Padding: core.Edges{Top: 8, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
				phone.Field{TestID: "label-name-input", Value: name.Get, OnChange: name.Set, OnSubmit: create, Placeholder: func() string { return locales.LabelsNewPlaceholder(cx) }},
				labelColors(cx, "label-color-", color),
				phone.Button{TestID: "label-create-btn", Kind: phone.Primary, Text: func() string { return locales.ActionCreate(cx) }, Disabled: func() bool { return strings.TrimSpace(name.Get()) == "" || !phone.Online(app) }, OnPress: create},
			}},
		}},
		labelSheet(cx, app, editing, label.Get),
	}
}

// labelSheet renames, recolors or removes one label.
func labelSheet(cx *core.Scope, app *state.AppState, open *core.Signal[bool], label func() protocol.WorkspaceLabel) core.Node {
	name, color := core.NewSignal(cx, ""), core.NewSignal(cx, "")
	cx.Effect(func() {
		l := label()
		name.Set(l.Name)
		color.Set(l.Color)
	})
	off := func() bool { return strings.TrimSpace(name.Get()) == "" || !phone.Online(app) }
	save := func() {
		if core.Untracked(cx, off) {
			return
		}
		app.CreateOrUpdateLabel(core.Untracked(cx, label).ID, name.GetUntracked(), color.GetUntracked())
		open.Set(false)
	}
	return phone.Sheet{TestID: "label-edit-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: func() string { return label().Name }, Children: []core.Node{phone.Pad(10,
		phone.Field{TestID: "label-edit-name", Value: name.Get, OnChange: name.Set, OnSubmit: save, Placeholder: func() string { return locales.WorkspaceNameLabel(cx) }},
		labelColors(cx, "label-edit-color-", color),
		phone.Button{TestID: "label-edit-save", Kind: phone.Primary, Text: func() string { return locales.ActionSave(cx) }, Disabled: off, OnPress: save},
		phone.DangerAction(cx, "label-edit-delete", func() string { return locales.LabelsDelete(cx) }, func() bool { return !phone.Online(app) }, func() {
			app.DeleteLabel(core.Untracked(cx, label).ID)
			open.Set(false)
		}),
	)}}
}

// labelColors picks a label's color, five to a line, as ten finger-wide targets do not fit on one.
func labelColors(cx *core.Scope, idPrefix string, current *core.Signal[string]) core.Node {
	colors := phone.ColorsOf(cx)
	var dots []core.Node
	for _, token := range formdata.LabelPalette {
		on := func() bool { return current.Get() == token }
		dots = append(dots, base.Button{TestID: idPrefix + token, LabelFunc: func() string { return shellkit.ColorName(token)(cx) }, Selected: on, OnPress: func(core.PressEvent) { current.Set(token) },
			Style: core.Style{Width: core.Pct(20), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(34), Height: core.Pt(34), CornerRadius: 17, Padding: core.All(3), BorderWidth: 2}, StyleFunc: func() core.Style {
					if on() {
						return core.Style{BorderColor: colors.Text()}
					}
					return core.Style{BorderColor: core.Transparent}
				}, Children: []core.Node{core.View{Style: core.Style{FlexGrow: 1, CornerRadius: 12}, StyleFunc: theme.Filled(func() core.Color { return theme.IdentityFill(token) })}}},
			}})
	}
	return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap}, Children: dots}
}
