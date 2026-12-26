// Package secretsview is the write-only secrets list shared by Settings (daemon secrets), a project's settings and a workspace's environment editor: names with their scope, Add secret with a masked value, Replace and Delete. A saved value is never shown again; the daemon never returns one.
package secretsview

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Options say which secrets a Section lists and where it saves.
type Options struct {
	// TestID prefixes the section's test IDs.
	TestID string
	// Title replaces the section's "Secrets" title; nil keeps it.
	Title func() string
	// Scope and ScopeID are where Add secret saves; ScopeID returns "" for the daemon scope.
	Scope   protocol.SecretScope
	ScopeID func() string
	// Effective, when set, supplies the rows (a workspace's secrets in effect, inherited ones locked) in place of listing Scope.
	Effective func() []protocol.SecretInfo
	// Footer, when set, is the section's footer in place of the subtitle.
	Footer func() string
}

// draft is the add or replace form: the name, and whether it replaces an existing secret, whose name then stays fixed.
type draft struct {
	name    string
	replace bool
}

// Section lists secret names with their scope and lets a session that may manage the scope add, replace and delete them.
func Section(cx *core.Scope, app *state.AppState, opts Options) core.Node {
	listed := core.NewSignalFunc(cx, []protocol.SecretInfo(nil), nil)
	editing := core.NewSignal(cx, (*draft)(nil))
	name := core.NewSignal(cx, "")
	value := core.NewSignal(cx, "")
	reveal := core.NewSignal(cx, false)

	scopeID := func() string {
		if opts.ScopeID == nil {
			return ""
		}
		return opts.ScopeID()
	}
	reload := func() {
		if opts.Effective != nil {
			return
		}
		app.ListSecrets(opts.Scope, scopeID(), listed.Set)
	}
	if opts.Effective == nil {
		cx.Effect(func() {
			id := scopeID()
			_ = app.ServerInfo.Get()
			if opts.Scope == protocol.SecretScopeDaemon || id != "" {
				cx.Untrack(func() { app.ListSecrets(opts.Scope, id, listed.Set) })
			}
		})
	}
	rows := func() []protocol.SecretInfo {
		if opts.Effective != nil {
			return opts.Effective()
		}
		return listed.Get()
	}
	// own reports whether a row is a secret of the section's scope, which it may replace and delete; inherited rows stay locked.
	own := func(s protocol.SecretInfo) bool {
		return s.Scope == opts.Scope && s.ScopeID == scopeID()
	}
	canManage := func() bool { return app.CanManageSecrets(opts.Scope) }

	open := func(d draft) {
		name.Set(d.name)
		value.Set("")
		reveal.Set(false)
		editing.Set(&d)
	}
	closeForm := func() {
		editing.Set(nil)
		name.Set("")
		value.Set("")
		reveal.Set(false)
	}
	save := func() {
		n, v := name.GetUntracked(), value.GetUntracked()
		if !protocol.ValidSecretName(n) || len(v) < protocol.MinSecretValueLen {
			return
		}
		app.SaveSecret(protocol.SecretSetRequest{Scope: opts.Scope, ScopeID: scopeID(), Name: n, Value: v}, func() {
			closeForm()
			reload()
		})
	}

	footer := opts.Footer
	if footer == nil {
		footer = func() string { return locales.SecretsSubtitle(cx) }
	}

	scopeLabel := func(s protocol.SecretScope) string {
		switch s {
		case protocol.SecretScopeDaemon:
			return locales.SecretsScopeDaemon(cx)
		case protocol.SecretScopeProject:
			return locales.SecretsScopeProject(cx)
		}
		return locales.SecretsScopeWorkspace(cx)
	}

	title := opts.Title
	if title == nil {
		title = func() string { return locales.SecretsTitle(cx) }
	}
	return motion.FormSection{
		TestID:     opts.TestID,
		TitleFunc:  title,
		FooterFunc: footer,
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(rows()) == 0 && editing.Get() == nil },
				Then: func(cx *core.Scope) core.Node {
					return motion.FormRow{TestID: opts.TestID + "-empty", Icon: lucide.KeyRound, TitleFunc: func() string { return locales.SecretsEmpty(cx) }}
				},
			},
			core.Each(rows, func(s protocol.SecretInfo) string { return string(s.Scope) + "/" + s.Name },
				func(cx *core.Scope, item func() protocol.SecretInfo, _ func() int) core.Node {
					s := item()
					return motion.FormRow{
						TestID:     opts.TestID + "-row-" + s.Name,
						Icon:       lucide.Lock,
						Title:      s.Name,
						TitleStyle: core.Style{FontFamily: ui.Mono},
						DetailFunc: func() string {
							if item().Short {
								return locales.SecretsShortWarning(cx)
							}
							return ""
						},
						Control: core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
							Children: []core.Node{
								motion.Badge{TextFunc: func() string { return scopeLabel(item().Scope) }, Variant: ui.BadgeNeutral},
								core.Show{
									When: func() bool { return own(item()) && canManage() },
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
											Children: []core.Node{
												motion.Action{
													TestID:   opts.TestID + "-replace-" + s.Name,
													TextFunc: func() string { return locales.SecretsReplace(cx) },
													Variant:  ui.ButtonOutline,
													Size:     ui.SizeSmall,
													OnPress:  func() { open(draft{name: item().Name, replace: true}) },
												},
												motion.IconButton{
													TestID:    opts.TestID + "-delete-" + s.Name,
													Icon:      lucide.Trash,
													Size:      24,
													LabelFunc: func() string { return locales.ActionDelete(cx) },
													OnPress: func() {
														it := item()
														app.DeleteSecret(it.Scope, it.ScopeID, it.Name, reload)
													},
												},
											},
										}
									},
								},
							},
						},
					}
				}),
			core.Show{
				When: func() bool { return editing.Get() != nil },
				Then: func(cx *core.Scope) core.Node {
					return form(cx, opts.TestID, editing, name, value, reveal, save, closeForm)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: canManage,
						Then: func(cx *core.Scope) core.Node {
							return motion.FormRow{
								TestID:    opts.TestID + "-add",
								Icon:      lucide.Plus,
								TitleFunc: func() string { return locales.SecretsAdd(cx) },
								OnPress:   func() { open(draft{}) },
							}
						},
					}
				},
			},
		},
	}
}

// form is the add or replace form: the name (fixed when replacing), the value masked unless shown while typing, and a hint while either is not acceptable.
func form(cx *core.Scope, testID string, editing *core.Signal[*draft], name, value *core.Signal[string], reveal *core.Signal[bool], save, cancel func()) core.Node {
	colors := ui.ColorsOf(cx)
	replacing := core.NewMemo(cx, func() bool { d := editing.Get(); return d != nil && d.replace }).Get
	valueInput := func(masked bool) core.Node {
		return motion.Input{
			TestID:          testID + "-value",
			Value:           value.Get,
			OnChange:        value.Set,
			OnSubmit:        func(string) { save() },
			Masked:          masked,
			AutoFocus:       replacing(),
			NoAutoCorrect:   true,
			AutoCapitalize:  core.AutoCapitalizeNone,
			PlaceholderFunc: func() string { return locales.SecretsValuePlaceholder(cx) },
			LabelFunc:       func() string { return locales.SecretsValuePlaceholder(cx) },
		}
	}
	hint := core.NewMemo(cx, func() string {
		n, v := name.Get(), value.Get()
		switch {
		case n != "" && !protocol.ValidSecretName(n):
			return locales.SecretsNameHint(cx)
		case v != "" && len(v) < protocol.MinSecretValueLen:
			return locales.SecretsTooShort(cx, strconv.Itoa(protocol.MinSecretValueLen))
		case len(v) >= protocol.MinSecretValueLen && len(v) < protocol.ShortSecretValueLen:
			return locales.SecretsShortWarning(cx)
		}
		return ""
	}).Get
	saveDisabled := core.NewMemo(cx, func() bool {
		return !protocol.ValidSecretName(name.Get()) || len(value.Get()) < protocol.MinSecretValueLen
	}).Get
	// A phone has the two fields under each other.
	fields, nameWidth := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, core.Pt(200)
	if motion.Look.Use(cx) != nil {
		fields, nameWidth = core.Style{Gap: 8}, core.Pct(100)
	}
	return core.View{
		TestID: testID + "-form",
		Style:  core.Style{Padding: core.Symmetric(10, 12), Gap: 8},
		Children: []core.Node{
			core.View{
				Style: fields,
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: nameWidth, FlexShrink: core.Shrink(1)},
						Children: []core.Node{
							motion.Input{
								TestID:          testID + "-name",
								Value:           name.Get,
								OnChange:        name.Set,
								Disabled:        replacing,
								AutoFocus:       !replacing(),
								NoAutoCorrect:   true,
								AutoCapitalize:  core.AutoCapitalizeCharacters,
								Style:           core.Style{FontFamily: ui.Mono},
								PlaceholderFunc: func() string { return locales.SecretsNamePlaceholder(cx) },
								LabelFunc:       func() string { return locales.SecretsNamePlaceholder(cx) },
							},
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Show{
								When: reveal.Get,
								Then: func(cx *core.Scope) core.Node { return valueInput(false) },
								Else: func(cx *core.Scope) core.Node { return valueInput(true) },
							},
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 8},
				Children: []core.Node{
					motion.Checkbox{
						TestID:   testID + "-reveal",
						TextFunc: func() string { return locales.SecretsShowValue(cx) },
						Checked:  reveal.Get,
						OnChange: reveal.Set,
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							motion.Action{
								TestID:   testID + "-cancel",
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  cancel,
							},
							motion.Action{
								TestID: testID + "-save",
								TextFunc: func() string {
									if replacing() {
										return locales.SecretsReplace(cx)
									}
									return locales.SecretsAdd(cx)
								},
								Icon:     lucide.Lock,
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								Disabled: saveDisabled,
								OnPress:  save,
							},
						},
					},
				},
			},
			core.Show{
				When: func() bool { return hint() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{ContentFunc: hint, Style: core.Style{FontSize: 11.5}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }}
				},
			},
		},
	}
}
