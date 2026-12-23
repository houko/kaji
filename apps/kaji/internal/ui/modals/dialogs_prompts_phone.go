package modals

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// promptForm is what the dialog that fills in a saved prompt and its phone sheet share.
type promptForm struct {
	values      func() map[string]string
	set         func(name, value string)
	missing     func() []string
	submit      func()
	submitLabel func() string
}

// promptFormSheet is promptFormDialog on a phone.
func promptFormSheet(cx *core.Scope, app *state.AppState, f promptForm) core.Node {
	form := app.Prompts.Form
	open := func() bool { return form.Get() != nil }
	prompt := whileOpen(cx, open, func() protocol.SavedPrompt {
		if f := form.Get(); f != nil {
			return f.Prompt
		}
		return protocol.SavedPrompt{}
	})
	return phone.Sheet{TestID: "prompt-form-dialog", Open: open, OnClose: func() { form.Set(nil) }, Title: func() string { p := prompt(); return p.DisplayTitle() }, Children: []core.Node{
		core.Show{When: func() bool { return prompt().Description != "" }, Then: func(cx *core.Scope) core.Node {
			return phone.Pad(0, phone.Label(func() string { return prompt().Description }, phone.TypeBody, phone.ColorsOf(cx).Muted, 0))
		}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			var rows core.Group
			for _, field := range prompt().Fields {
				rows = append(rows, promptFieldRow(cx, field, func() string { return f.values()[field.Name] }, func(v string) { f.set(field.Name, v) }))
			}
			return rows
		}),
		sheetEnd(phone.Button{TestID: "prompt-form-submit", Kind: phone.Primary, Text: whileOpen(cx, open, f.submitLabel), Disabled: func() bool { return len(f.missing()) > 0 }, OnPress: f.submit}),
	}}
}

// promptFieldRow is promptFieldControl on a phone.
func promptFieldRow(cx *core.Scope, f protocol.PromptField, value func() string, set func(string)) core.Node {
	id := "prompt-form-field-" + f.Name
	label := f.DisplayLabel()
	if f.Required && f.EffectiveType() != protocol.PromptFieldBool {
		label += " *"
	}
	text := func() string { return label }
	switch f.EffectiveType() {
	case protocol.PromptFieldBool:
		return core.Group{phone.OrderSwitch{TestID: id, Text: text, On: func() bool { b, _ := strconv.ParseBool(value()); return b }, OnChange: func(v bool) { set(strconv.FormatBool(v)) }}, phone.Hairline(cx, phone.Inset)}
	case protocol.PromptFieldSelect:
		return core.Group{sheetPick{TestID: id, Text: text, Options: func() []ui.Option[string] { return promptFieldChoices(f) }, Value: value, OnChange: set}, phone.Hairline(cx, phone.Inset)}
	}
	return sheetPart(phone.OrderField{TestID: id, Label: text, Value: value, OnChange: set, Multiline: f.EffectiveType() == protocol.PromptFieldMultiline, Number: f.EffectiveType() == protocol.PromptFieldNumber})
}

// promptEditorForm is what the prompt editor and its phone sheet share.
type promptEditorForm struct {
	name, title, desc, body, provider, model, mode, thinking *core.Signal[string]

	heading, problem      func() string
	variables             []string
	rows                  func() []promptEditorRow
	updateRow             func(key string, edit func(*protocol.PromptField))
	addField              func() (key string)
	removeField           func(key string)
	fieldTypes            func() []ui.Option[protocol.PromptFieldType]
	setProvider, setModel func(string)

	providers, models, modes, thinkings func() []ui.Option[string]
	// known is whether the provider is one the host has, and thinks whether its model has thinking levels.
	known, thinks, saving, valid func() bool
	save                         func()
}

// promptEditorSheet is promptEditorDialog on a phone. The fields of the prompt are rows, each of which opens to be changed.
func promptEditorSheet(cx *core.Scope, app *state.AppState, f promptEditorForm) core.Node {
	open := func() bool { return app.Prompts.Editor.Get() != nil }
	field := core.NewSignal(cx, "")
	isNew := whileOpen(cx, open, app.Prompts.EditorNew.Get)
	cx.Effect(func() {
		if !open() {
			field.Set("")
		}
	})
	typeLabel := func(t protocol.PromptFieldType) string {
		for _, o := range f.fieldTypes() {
			if o.Value == t {
				return o.Label
			}
		}
		return ""
	}
	pick := func(id string, icon phone.Icon, text func() string, options func() []ui.Option[string], value func() string, change func(string)) core.Node {
		return core.Group{sheetPick{TestID: id, Icon: icon, Text: text, Options: options, Value: value, OnChange: change}, phone.Hairline(cx, phone.LabelEdge)}
	}
	return core.Group{
		phone.Sheet{TestID: "prompt-editor-dialog", Open: open, OnClose: func() { app.Prompts.Editor.Set(nil) }, Title: whileOpen(cx, open, f.heading), Children: []core.Node{
			sheetPart(
				// A saved prompt keeps its name, which stands in the title.
				core.Show{When: isNew, Then: func(cx *core.Scope) core.Node {
					return phone.OrderField{TestID: "prompt-editor-name", Mono: true, Label: func() string { return locales.SavedPromptName(cx) }, Hint: func() string { return locales.SavedPromptNameHint(cx) }, Value: f.name.Get, OnChange: f.name.Set}
				}},
				phone.OrderField{TestID: "prompt-editor-title", Label: func() string { return locales.SavedPromptTitle(cx) }, Value: f.title.Get, OnChange: f.title.Set},
				phone.OrderField{TestID: "prompt-editor-description", Multiline: true, Label: func() string { return locales.SavedPromptDescription(cx) }, Value: f.desc.Get, OnChange: f.desc.Set},
				core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
					phone.Label(func() string { return locales.SavedPromptBody(cx) }, phone.TypeMeta, phone.ColorsOf(cx).Muted, 1),
					phone.Editor{TestID: "prompt-editor-body", Label: func() string { return locales.SavedPromptBody(cx) }, Value: f.body.Get, OnChange: f.body.Set},
					phone.Label(func() string { return strings.Join(f.variables, "  ") }, phone.TypeMono, phone.ColorsOf(cx).Faint, 0),
				}},
			),
			phone.SectionHeader(cx, func() string { return locales.SavedPromptFields(cx) }, nil),
			core.Each(f.rows, func(r promptEditorRow) string { return r.key }, func(cx *core.Scope, r func() promptEditorRow, index func() int) core.Node {
				key := core.Untracked(cx, r).key
				return core.Group{
					phone.ActionRow{TestID: "prompt-editor-field-" + strconv.Itoa(core.Untracked(cx, index)), Text: func() string { p := r().field; return p.DisplayLabel() }, Value: func() string { p := r().field; return typeLabel(p.EffectiveType()) }, Push: true, OnPress: func() { field.Set(key) }},
					phone.Hairline(cx, phone.Inset),
				}
			}),
			phone.ActionRow{TestID: "prompt-editor-add-field", Icon: lucide.Plus, Text: func() string { return locales.SavedPromptAddField(cx) }, Disabled: func() bool { return len(f.rows()) >= protocol.PromptFieldsMax }, OnPress: func() { field.Set(f.addField()) }},
			phone.SectionHeader(cx, func() string { return locales.SavedPromptRunSettings(cx) }, nil),
			pick("prompt-editor-provider", lucide.Bot, func() string { return locales.ComposerProvider(cx) }, f.providers, f.provider.Get, f.setProvider),
			core.Show{When: f.known, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					pick("prompt-editor-model", lucide.Box, func() string { return locales.ComposerModel(cx) }, f.models, f.model.Get, f.setModel),
					pick("prompt-editor-mode", lucide.ShieldCheck, func() string { return locales.ComposerMode(cx) }, f.modes, f.mode.Get, f.mode.Set),
					core.Show{When: f.thinks, Then: func(cx *core.Scope) core.Node {
						return pick("prompt-editor-thinking", lucide.Brain, func() string { return locales.ComposerThinking(cx) }, f.thinkings, f.thinking.Get, f.thinking.Set)
					}},
				}
			}},
			sheetError(cx, f.problem),
			sheetEnd(phone.Button{TestID: "prompt-editor-save", Kind: phone.Primary, Text: func() string { return locales.ActionSave(cx) }, Busy: f.saving, Disabled: func() bool { return !f.valid() || !phone.Online(app) }, OnPress: f.save}),
		}},
		promptFieldSheet(cx, f, field),
	}
}

// promptFieldSheet changes the field of the prompt whose key is open. Its changes are the editor's at once, which saves them with the rest.
func promptFieldSheet(cx *core.Scope, f promptEditorForm, key *core.Signal[string]) core.Node {
	open := func() bool { return key.Get() != "" }
	field := whileOpen(cx, open, func() protocol.PromptField {
		for _, r := range f.rows() {
			if r.key == key.Get() {
				return r.field
			}
		}
		return protocol.PromptField{}
	})
	// The choices are kept as they are typed: read back from the field, a comma without a choice after it yet would go again.
	choices := core.NewSignal(cx, "")
	cx.Effect(func() {
		if open() {
			choices.Set(strings.Join(core.Untracked(cx, field).Options, ", "))
		}
	})
	edit := func(change func(*protocol.PromptField)) { f.updateRow(key.GetUntracked(), change) }
	types := func() []ui.Option[string] {
		var out []ui.Option[string]
		for _, o := range f.fieldTypes() {
			out = append(out, ui.Option[string]{Value: string(o.Value), Label: o.Label})
		}
		return out
	}
	return phone.Sheet{TestID: "prompt-editor-field-sheet", Open: open, OnClose: func() { key.Set("") }, Title: func() string { p := field(); return p.DisplayLabel() }, Children: []core.Node{
		sheetPart(
			phone.OrderField{TestID: "prompt-editor-field-name", Mono: true, Label: func() string { return locales.SavedPromptName(cx) }, Value: func() string { return field().Name }, OnChange: func(v string) { edit(func(p *protocol.PromptField) { p.Name = v }) }},
			phone.OrderField{TestID: "prompt-editor-field-label", Label: func() string { return locales.SavedPromptFieldLabel(cx) }, Value: func() string { return field().Label }, OnChange: func(v string) { edit(func(p *protocol.PromptField) { p.Label = v }) }},
			phone.OrderField{TestID: "prompt-editor-field-default", Label: func() string { return locales.SavedPromptFieldDefault(cx) }, Value: func() string { return field().Default }, OnChange: func(v string) { edit(func(p *protocol.PromptField) { p.Default = v }) }},
		),
		sheetPick{TestID: "prompt-editor-field-type", Text: func() string { return locales.SavedPromptFieldType(cx) }, Options: types, Value: func() string { p := field(); return string(p.EffectiveType()) }, OnChange: func(v string) { edit(func(p *protocol.PromptField) { p.Type = protocol.PromptFieldType(v) }) }},
		core.Show{When: func() bool { p := field(); return p.EffectiveType() == protocol.PromptFieldSelect }, Then: func(cx *core.Scope) core.Node {
			return sheetPart(phone.OrderField{TestID: "prompt-editor-field-options", Label: func() string { return locales.SavedPromptFieldOptions(cx) }, Value: choices.Get, OnChange: func(v string) {
				choices.Set(v)
				edit(func(p *protocol.PromptField) { p.Options = splitChoices(v) })
			}})
		}},
		phone.Hairline(cx, phone.Inset),
		phone.OrderSwitch{TestID: "prompt-editor-field-required", Text: func() string { return locales.SavedPromptFieldRequired(cx) }, On: func() bool { return field().Required }, OnChange: func(v bool) { edit(func(p *protocol.PromptField) { p.Required = v }) }},
		sheetEnd(phone.DangerAction(cx, "prompt-editor-field-remove", func() string { return locales.SavedPromptRemoveField(cx) }, nil, func() {
			k := key.GetUntracked()
			key.Set("")
			f.removeField(k)
		})),
	}}
}

// promptDeleteSheet is promptDeleteDialog on a phone.
func promptDeleteSheet(cx *core.Scope, app *state.AppState, title, description, confirm func() string) core.Node {
	pending := app.Prompts.PendingDelete
	open := func() bool { return pending.Get() != nil }
	return phone.Sheet{TestID: "prompt-delete-dialog", Open: open, OnClose: func() { pending.Set(nil) }, Title: whileOpen(cx, open, title), Children: []core.Node{phone.Pad(12,
		confirmText(cx, whileOpen(cx, open, description)),
		phone.DangerAction(cx, "prompt-delete-confirm", whileOpen(cx, open, confirm), func() bool { return !phone.Online(app) }, app.Prompts.ConfirmDelete),
	)}}
}
