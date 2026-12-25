package modals

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Saved prompt dialogs: the form sheet that collects a prompt's fields before it is inserted or run, the editor of the daemon's prompts, and the confirmation before one is deleted or reset.

// promptFormDialog collects a saved prompt's field values, then inserts the rendered prompt into the composer or runs it.
func promptFormDialog(cx *core.Scope, app *state.AppState) core.Node {
	form := app.Prompts.Form
	values := core.NewSignalFunc(cx, map[string]string(nil), nil)
	cx.Effect(func() {
		if f := form.Get(); f != nil {
			values.Set(maps.Clone(f.Values))
		}
	})
	setValue := func(name, v string) {
		next := maps.Clone(values.GetUntracked())
		if next == nil {
			next = map[string]string{}
		}
		next[name] = v
		values.Set(next)
	}
	missing := func() []string {
		f := form.Get()
		if f == nil {
			return nil
		}
		return f.MissingFields(values.Get())
	}
	submit := func() {
		if len(core.Untracked(cx, missing)) > 0 {
			return
		}
		app.Prompts.Submit(values.GetUntracked())
	}
	submitLabel := func() string {
		if f := form.Get(); f != nil && f.Action == state.PromptRun {
			return locales.SavedPromptRun(cx)
		}
		return locales.SavedPromptInsert(cx)
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return promptFormSheet(cx, app, promptForm{values: values.Get, set: setValue, missing: missing, submit: submit, submitLabel: submitLabel})
	}
	return motion.Dialog{
		TestID:    "prompt-form-dialog",
		Open:      func() bool { return form.Get() != nil },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(440), core.Pt(520)),
		TitleFunc: func() string {
			if f := form.Get(); f != nil {
				return f.Prompt.DisplayTitle()
			}
			return ""
		},
		DescriptionFunc: func() string {
			if f := form.Get(); f != nil {
				return f.Prompt.Description
			}
			return ""
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				form.Set(nil)
			}
		},
		OnConfirm: submit,
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				f := form.Get()
				if f == nil {
					return nil
				}
				rows := make([]core.Node, 0, len(f.Prompt.Fields))
				for _, field := range f.Prompt.Fields {
					rows = append(rows, promptFieldControl(cx, field, func() string { return values.Get()[field.Name] }, func(v string) { setValue(field.Name, v) }))
				}
				return core.View{Style: core.Style{Gap: 12}, Children: rows}
			}),
		},
		Footer: []core.Node{
			motion.Action{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress:  func() { form.Set(nil) },
			},
			motion.Action{
				TestID:   "prompt-form-submit",
				TextFunc: submitLabel,
				Variant:  ui.ButtonPrimary,
				Size:     ui.SizeSmall,
				Disabled: func() bool { return len(missing()) > 0 },
				OnPress:  submit,
			},
		},
	}
}

// promptFieldControl is the input for one prompt field, by its type.
func promptFieldControl(cx *core.Scope, f protocol.PromptField, value func() string, set func(string)) core.Node {
	label := f.DisplayLabel()
	if f.Required {
		label += " *"
	}
	testID := "prompt-form-field-" + f.Name
	var control core.Node
	switch f.EffectiveType() {
	case protocol.PromptFieldBool:
		return motion.FormSection{Children: []core.Node{motion.FormRow{
			Title: f.DisplayLabel(),
			Control: motion.Switch{
				TestID:   testID,
				Checked:  func() bool { b, _ := strconv.ParseBool(value()); return b },
				OnChange: func(v bool) { set(strconv.FormatBool(v)) },
			},
		}}}
	case protocol.PromptFieldSelect:
		control = motion.Select[string]{TestID: testID, Value: value, OnChange: set, Options: promptFieldChoices(f), Label: f.DisplayLabel()}
	case protocol.PromptFieldMultiline:
		control = motion.Input{TestID: testID, Value: value, OnChange: set, Multiline: true, Label: f.DisplayLabel(), Style: core.Style{MinHeight: core.Pt(84)}}
	case protocol.PromptFieldNumber:
		control = motion.Input{TestID: testID, Value: value, OnChange: set, KeyboardType: core.KeyboardDecimal, Label: f.DisplayLabel(), Invalid: func() bool {
			v := strings.TrimSpace(value())
			_, err := strconv.ParseFloat(v, 64)
			return v != "" && err != nil
		}}
	default:
		control = motion.Input{TestID: testID, Value: value, OnChange: set, Label: f.DisplayLabel()}
	}
	return modalField(cx, func() string { return label }, "", control)
}

// promptFieldChoices are the choices of a select field, with an empty one unless the field is required.
func promptFieldChoices(f protocol.PromptField) []ui.Option[string] {
	opts := make([]ui.Option[string], 0, len(f.Options)+1)
	if !f.Required {
		opts = append(opts, ui.Option[string]{Value: "", Label: "—"})
	}
	for _, o := range f.Options {
		opts = append(opts, ui.Option[string]{Value: o, Label: o})
	}
	return opts
}

// promptEditorRow is one field of the prompt being edited, keyed so its inputs keep their focus while it changes.
type promptEditorRow struct {
	key   string
	field protocol.PromptField
}

// promptEditorDialog creates or edits one of the daemon's saved prompts: its name, title, description, template, fields and the settings of sessions it starts. Editing a built-in prompt saves the daemon's copy, which shadows it.
func promptEditorDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	editor := app.Prompts.Editor
	name, title, desc, body := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	provider, model, mode, thinking := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	rows := core.NewSignalFunc(cx, []promptEditorRow(nil), nil)
	errText, saving := core.NewSignal(cx, ""), core.NewSignal(cx, false)
	cx.Effect(func() {
		sp := editor.Get()
		if sp == nil {
			return
		}
		cx.Untrack(func() {
			app.Scope.Batch(func() {
				name.Set(sp.Name)
				title.Set(sp.Title)
				desc.Set(sp.Description)
				body.Set(sp.Body)
				provider.Set(sp.Provider)
				model.Set(sp.Model)
				mode.Set(sp.ModeID)
				thinking.Set(sp.ThinkingOptionID)
				next := make([]promptEditorRow, 0, len(sp.Fields))
				for _, f := range sp.Fields {
					next = append(next, promptEditorRow{key: uuid.NewString(), field: f})
				}
				rows.Set(next)
				errText.Set("")
				saving.Set(false)
			})
		})
	})
	updateRow := func(key string, edit func(*protocol.PromptField)) {
		next := slices.Clone(rows.GetUntracked())
		for i := range next {
			if next[i].key == key {
				edit(&next[i].field)
			}
		}
		rows.Set(next)
	}
	draft := func() protocol.SavedPrompt {
		fields := make([]protocol.PromptField, 0, len(rows.Get()))
		for _, r := range rows.Get() {
			f := r.field
			f.Name = strings.TrimSpace(f.Name)
			if f.EffectiveType() != protocol.PromptFieldSelect {
				f.Options = nil
			}
			fields = append(fields, f)
		}
		return protocol.SavedPrompt{
			Name:        strings.TrimSpace(name.Get()),
			Title:       strings.TrimSpace(title.Get()),
			Description: strings.TrimSpace(desc.Get()),
			Body:        body.Get(),
			Fields:      fields,
			PromptRunSettings: protocol.PromptRunSettings{
				Provider:         provider.Get(),
				Model:            model.Get(),
				ModeID:           mode.Get(),
				ThinkingOptionID: thinking.Get(),
			},
		}
	}
	invalid := func() string {
		if err := draft().Validate(); err != nil {
			return err.Error()
		}
		return ""
	}
	save := func() {
		if saving.GetUntracked() || core.Untracked(cx, invalid) != "" {
			return
		}
		saving.Set(true)
		app.Prompts.Save(core.Untracked(cx, draft), func(err error) {
			saving.Set(false)
			if err != nil {
				errText.Set(err.Error())
			}
		})
	}
	providerEntry := func() *protocol.ProviderSnapshotEntry {
		for _, p := range app.Providers.Get() {
			if p.Provider == provider.Get() {
				return &p
			}
		}
		return nil
	}
	modelEntry := func() *protocol.AgentModelDefinition {
		if p := providerEntry(); p != nil {
			for _, m := range p.Models {
				if m.ID == model.Get() {
					return &m
				}
			}
		}
		return nil
	}
	fieldTypeOptions := func() []ui.Option[protocol.PromptFieldType] {
		labels := map[protocol.PromptFieldType]string{
			protocol.PromptFieldText:      locales.SavedPromptTypeText(cx),
			protocol.PromptFieldMultiline: locales.SavedPromptTypeMultiline(cx),
			protocol.PromptFieldSelect:    locales.SavedPromptTypeSelect(cx),
			protocol.PromptFieldBool:      locales.SavedPromptTypeBool(cx),
			protocol.PromptFieldNumber:    locales.SavedPromptTypeNumber(cx),
		}
		out := make([]ui.Option[protocol.PromptFieldType], 0, len(protocol.PromptFieldTypes))
		for _, t := range protocol.PromptFieldTypes {
			out = append(out, ui.Option[protocol.PromptFieldType]{Value: t, Label: labels[t]})
		}
		return out
	}
	variables := make([]string, 0, len(protocol.PromptVariables))
	for _, v := range protocol.PromptVariables {
		variables = append(variables, "{{"+v+"}}")
	}
	editorTitle := func() string {
		if app.Prompts.EditorNew.Get() {
			return locales.SavedPromptNew(cx)
		}
		if sp := editor.Get(); sp != nil {
			return locales.SavedPromptEditorEdit(cx, sp.Name)
		}
		return ""
	}
	// problem is why the prompt cannot be saved, once it has a name.
	problem := func() string {
		if e := errText.Get(); e != "" || name.Get() == "" {
			return e
		}
		return invalid()
	}
	addField := func() string {
		next := slices.Clone(rows.GetUntracked())
		next = append(next, promptEditorRow{key: uuid.NewString(), field: protocol.PromptField{Name: "field" + strconv.Itoa(len(next)+1), Type: protocol.PromptFieldText}})
		rows.Set(next)
		return next[len(next)-1].key
	}
	removeField := func(key string) {
		rows.Set(slices.DeleteFunc(slices.Clone(rows.GetUntracked()), func(r promptEditorRow) bool { return r.key == key }))
	}
	setProvider := func(v string) {
		app.Scope.Batch(func() {
			provider.Set(v)
			model.Set("")
			mode.Set("")
			thinking.Set("")
		})
	}
	providerOptions := func() []ui.Option[string] {
		out := []ui.Option[string]{{Value: "", Label: locales.SavedPromptProviderAny(cx)}}
		for _, p := range app.Providers.Get() {
			label := p.Label
			if label == "" {
				label = p.Provider
			}
			out = append(out, ui.Option[string]{Value: p.Provider, Label: label})
		}
		return out
	}
	setModel := func(v string) {
		model.Set(v)
		thinking.Set("")
	}
	modelOptions := func() []ui.Option[string] {
		out := []ui.Option[string]{{Value: "", Label: locales.ComposerModelDefault(cx)}}
		if p := providerEntry(); p != nil {
			for _, m := range p.Models {
				out = append(out, ui.Option[string]{Value: m.ID, Label: m.Label})
			}
		}
		return out
	}
	modeOptions := func() []ui.Option[string] {
		out := []ui.Option[string]{{Value: "", Label: locales.SavedPromptProviderAny(cx)}}
		if p := providerEntry(); p != nil {
			for _, m := range p.Modes {
				out = append(out, ui.Option[string]{Value: m.ID, Label: m.Label})
			}
		}
		return out
	}
	thinks := func() bool { m := modelEntry(); return m != nil && len(m.ThinkingOptions) > 0 }
	thinkingOptions := func() []ui.Option[string] {
		out := []ui.Option[string]{{Value: "", Label: locales.SavedPromptProviderAny(cx)}}
		if m := modelEntry(); m != nil {
			for _, o := range m.ThinkingOptions {
				out = append(out, ui.Option[string]{Value: o.ID, Label: o.Label})
			}
		}
		return out
	}

	if cx.Env().Idiom() == core.IdiomPhone {
		return promptEditorSheet(cx, app, promptEditorForm{
			name: name, title: title, desc: desc, body: body, provider: provider, model: model, mode: mode, thinking: thinking,
			heading: editorTitle, problem: problem, variables: variables, rows: rows.Get, updateRow: updateRow, addField: addField, removeField: removeField, fieldTypes: fieldTypeOptions,
			setProvider: setProvider, setModel: setModel, providers: providerOptions, models: modelOptions, modes: modeOptions, thinkings: thinkingOptions,
			known: func() bool { return providerEntry() != nil }, thinks: thinks, saving: saving.Get, valid: func() bool { return invalid() == "" }, save: save,
		})
	}
	return motion.Dialog{
		TestID:    "prompt-editor-dialog",
		Open:      func() bool { return editor.Get() != nil },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(640), core.Pt(720)),
		TitleFunc: editorTitle,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				editor.Set(nil)
			}
		},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(560), Width: core.Pct(100)},
				Children: []core.Node{core.View{
					Style: core.Style{Gap: 12, Padding: core.Edges{Right: 6}},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 10},
							Children: []core.Node{
								core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}, Children: []core.Node{
									modalField(cx, func() string { return locales.SavedPromptName(cx) }, "", motion.Input{
										TestID:          "prompt-editor-name",
										Value:           name.Get,
										OnChange:        name.Set,
										PlaceholderFunc: func() string { return locales.SavedPromptNameHint(cx) },
										Disabled:        func() bool { return !app.Prompts.EditorNew.Get() },
										LabelFunc:       func() string { return locales.SavedPromptName(cx) },
									}),
								}},
								core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}, Children: []core.Node{
									modalField(cx, func() string { return locales.SavedPromptTitle(cx) }, "", motion.Input{TestID: "prompt-editor-title", Value: title.Get, OnChange: title.Set, LabelFunc: func() string { return locales.SavedPromptTitle(cx) }}),
								}},
							},
						},
						modalField(cx, func() string { return locales.SavedPromptDescription(cx) }, "", motion.Input{TestID: "prompt-editor-description", Value: desc.Get, OnChange: desc.Set, LabelFunc: func() string { return locales.SavedPromptDescription(cx) }}),
						modalField(cx, func() string { return locales.SavedPromptBody(cx) }, "", motion.Input{
							TestID:    "prompt-editor-body",
							Value:     body.Get,
							OnChange:  body.Set,
							Multiline: true,
							LabelFunc: func() string { return locales.SavedPromptBody(cx) },
							Style:     core.Style{MinHeight: core.Pt(140), FontFamily: ui.Mono, FontSize: 12.5},
						}),
						core.View{
							Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
							Children: append([]core.Node{theme.Textf(func() string { return locales.SavedPromptVariables(cx) }, 12, ui.Medium, colors.Muted)},
								promptVariableChips(cx, variables)...),
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Margin: core.Edges{Top: 4}},
							Children: []core.Node{
								theme.Textf(func() string { return locales.SavedPromptFields(cx) }, 12.5, ui.Medium, colors.Text),
								motion.Action{
									TestID:   "prompt-editor-add-field",
									TextFunc: func() string { return locales.SavedPromptAddField(cx) },
									Icon:     lucide.Plus,
									Variant:  ui.ButtonOutline,
									Size:     ui.SizeSmall,
									Disabled: func() bool { return len(rows.Get()) >= protocol.PromptFieldsMax },
									OnPress:  func() { addField() },
								},
							},
						},
						core.Each(rows.Get, func(r promptEditorRow) string { return r.key }, func(cx *core.Scope, item func() promptEditorRow, index func() int) core.Node {
							key := item().key
							field := func() protocol.PromptField { return item().field }
							return core.View{
								TestID: "prompt-editor-field-" + strconv.Itoa(index()),
								Style:  core.Style{Gap: 8, Padding: core.All(10), CornerRadius: 8, BorderWidth: 1},
								StyleFunc: func() core.Style {
									return core.Style{BorderColor: colors.Border()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignEnd},
										Children: []core.Node{
											core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
												modalField(cx, func() string { return locales.SavedPromptName(cx) }, "", motion.Input{
													TestID:   "prompt-editor-field-name-" + strconv.Itoa(index()),
													Value:    func() string { return field().Name },
													OnChange: func(v string) { updateRow(key, func(f *protocol.PromptField) { f.Name = v }) },
													Style:    core.Style{FontFamily: ui.Mono},
												}),
											}},
											core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
												modalField(cx, func() string { return locales.SavedPromptFieldLabel(cx) }, "", motion.Input{
													Value:    func() string { return field().Label },
													OnChange: func(v string) { updateRow(key, func(f *protocol.PromptField) { f.Label = v }) },
												}),
											}},
											core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
												modalField(cx, func() string { return locales.SavedPromptFieldType(cx) }, "", motion.Select[protocol.PromptFieldType]{
													TestID:      "prompt-editor-field-type-" + strconv.Itoa(index()),
													Value:       func() protocol.PromptFieldType { return field().EffectiveType() },
													OnChange:    func(v protocol.PromptFieldType) { updateRow(key, func(f *protocol.PromptField) { f.Type = v }) },
													OptionsFunc: fieldTypeOptions,
													Style:       core.Style{Width: core.Pct(100), MinWidth: core.Pt(0)},
												}),
											}},
										},
									},
									core.Show{
										When: func() bool { return field().EffectiveType() == protocol.PromptFieldSelect },
										Then: func(cx *core.Scope) core.Node {
											return modalField(cx, func() string { return locales.SavedPromptFieldOptions(cx) }, "", motion.Input{
												Value:    func() string { return strings.Join(field().Options, ", ") },
												OnChange: func(v string) { updateRow(key, func(f *protocol.PromptField) { f.Options = splitChoices(v) }) },
											})
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, Gap: 12, AlignItems: core.AlignCenter},
										Children: []core.Node{
											core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
												modalField(cx, func() string { return locales.SavedPromptFieldDefault(cx) }, "", motion.Input{
													Value:    func() string { return field().Default },
													OnChange: func(v string) { updateRow(key, func(f *protocol.PromptField) { f.Default = v }) },
												}),
											}},
											motion.Checkbox{
												Checked:  func() bool { return field().Required },
												OnChange: func(v bool) { updateRow(key, func(f *protocol.PromptField) { f.Required = v }) },
												TextFunc: func() string { return locales.SavedPromptFieldRequired(cx) },
											},
											motion.IconButton{
												Icon:      lucide.Trash,
												Size:      28,
												LabelFunc: func() string { return locales.SavedPromptRemoveField(cx) },
												OnPress:   func() { removeField(key) },
											},
										},
									},
								},
							}
						}),
						motion.FormSection{
							TitleFunc:  func() string { return locales.SavedPromptRunSettings(cx) },
							FooterFunc: func() string { return locales.SavedPromptRunSettingsDetail(cx) },
							Children: []core.Node{
								motion.FormRow{
									TitleFunc: func() string { return locales.ComposerProvider(cx) },
									Control: motion.Select[string]{
										TestID:      "prompt-editor-provider",
										Value:       provider.Get,
										OnChange:    setProvider,
										OptionsFunc: providerOptions,
									},
								},
								core.Show{
									When: func() bool { return providerEntry() != nil },
									Then: func(cx *core.Scope) core.Node {
										return core.Group{
											motion.FormRow{
												TitleFunc: func() string { return locales.ComposerModel(cx) },
												Control: motion.Select[string]{
													Value:       model.Get,
													OnChange:    setModel,
													OptionsFunc: modelOptions,
												},
											},
											motion.FormRow{
												TitleFunc: func() string { return locales.ComposerMode(cx) },
												Control: motion.Select[string]{
													Value:       mode.Get,
													OnChange:    mode.Set,
													OptionsFunc: modeOptions,
												},
											},
											core.Show{
												When: thinks,
												Then: func(cx *core.Scope) core.Node {
													return motion.FormRow{
														TitleFunc: func() string { return locales.ComposerThinking(cx) },
														Control: motion.Select[string]{
															Value:       thinking.Get,
															OnChange:    thinking.Set,
															OptionsFunc: thinkingOptions,
														},
													}
												},
											},
										}
									},
								},
							},
						},
						core.Show{
							When: func() bool { return problem() != "" },
							Then: func(cx *core.Scope) core.Node {
								return theme.Textf(problem, 12, ui.Regular, colors.Danger)
							},
						},
					},
				}},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress:  func() { editor.Set(nil) },
			},
			motion.Action{
				TestID:   "prompt-editor-save",
				TextFunc: func() string { return locales.ActionSave(cx) },
				Variant:  ui.ButtonPrimary,
				Size:     ui.SizeSmall,
				Disabled: func() bool { return saving.Get() || invalid() != "" },
				OnPress:  save,
			},
		},
	}
}

// splitChoices reads the choices of a select field from the line they are typed in.
func splitChoices(line string) []string {
	var opts []string
	for _, o := range strings.Split(line, ",") {
		if o = strings.TrimSpace(o); o != "" {
			opts = append(opts, o)
		}
	}
	return opts
}

// promptVariableChips shows the built-in template variables as code.
func promptVariableChips(cx *core.Scope, variables []string) []core.Node {
	colors := ui.ColorsOf(cx)
	out := make([]core.Node, 0, len(variables))
	for _, v := range variables {
		out = append(out, core.View{
			Style:     core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 5},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
			Children: []core.Node{core.Text{
				Content:   v,
				Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			}},
		})
	}
	return out
}

// promptDeleteDialog confirms deleting one of the daemon's prompts, or resetting a built-in prompt the daemon edited.
func promptDeleteDialog(cx *core.Scope, app *state.AppState) core.Node {
	pending := app.Prompts.PendingDelete
	reset := func() bool { sp := pending.Get(); return sp != nil && sp.ShadowsBuiltin() }
	title := func() string {
		sp := pending.Get()
		if sp == nil {
			return ""
		}
		if reset() {
			return locales.SavedPromptResetTitle(cx, sp.Name)
		}
		return locales.SavedPromptDeleteTitle(cx, sp.Name)
	}
	description := func() string {
		if reset() {
			return locales.SavedPromptResetDescription(cx)
		}
		return locales.SavedPromptDeleteDescription(cx)
	}
	confirm := func() string {
		if reset() {
			return locales.SavedPromptReset(cx)
		}
		return locales.ActionDelete(cx)
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return promptDeleteSheet(cx, app, title, description, confirm)
	}
	return motion.AlertDialog{
		TestID:          "prompt-delete-dialog",
		Open:            func() bool { return pending.Get() != nil },
		TitleFunc:       title,
		DescriptionFunc: description,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				pending.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { pending.Set(nil) },
			},
			{
				TestID:   "prompt-delete-confirm",
				TextFunc: confirm,
				Role:     core.AlertDestructive,
				OnPress:  app.Prompts.ConfirmDelete,
			},
		},
	}
}
