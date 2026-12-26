package modals

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shareSessionRows is how many matching sessions the share sheet lists.
const shareSessionRows = 8

// shareTargetDialog sends what another app shared to a Kaji session (Alma's share extension, Amp's share to Puck): it picks the host, a new session in a workspace or an existing session, lets the user edit the shared text and drop shared files, and sends only when the user confirms, since shared content is untrusted.
func shareTargetDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shares
	text := core.NewSignal(cx, "")
	files := core.NewSignalFunc(cx, []state.OutboxFile(nil), nil)
	target := core.NewSignal(cx, formdata.ShareTargetExisting)
	query := core.NewSignal(cx, "")
	sessionID := core.NewSignal(cx, "")
	workspaceID := core.NewSignal(cx, "")
	provider := core.NewSignal(cx, "")
	shown := ""
	// A share arriving fills the sheet: its text and files, the host the last share went to, and the target the user most likely means.
	cx.Effect(func() {
		d := sh.Current()
		cx.Untrack(func() {
			if d == nil || d.ID == shown {
				if d == nil {
					shown = ""
				}
				return
			}
			shown = d.ID
			text.Set(d.Text)
			files.Set(append([]state.OutboxFile(nil), d.Files...))
			query.Set("")
			sessionID.Set(app.SelectedSessionID.GetUntracked())
			workspaceID.Set(app.SelectedWorkspaceID.GetUntracked())
			provider.Set(app.Chat.Preferences.Get().Provider)
			if hosts := sh.HostsByRecent(); len(hosts) > 0 && hosts[0].ID != app.ActiveHostID.GetUntracked() && hosts[0].ID == sh.LastHost.Get() {
				sh.SelectHost(hosts[0].ID)
			}
			if len(sh.ShareSessions("")) == 0 {
				target.Set(formdata.ShareTargetNew)
			} else {
				target.Set(formdata.ShareTargetExisting)
			}
		})
	})
	// Picking another host lists its sessions and workspaces once it connects; a choice made on the last host does not carry over. Until then the lists still hold the last host's sessions and workspaces, so the sheet offers no target.
	lastHost := app.ActiveHostID.GetUntracked()
	switching := core.NewSignal(cx, false)
	cx.Effect(func() {
		host := app.ActiveHostID.Get()
		if host == lastHost {
			return
		}
		lastHost = host
		cx.Untrack(func() {
			switching.Set(true)
			sessionID.Set("")
			workspaceID.Set(app.SelectedWorkspaceID.GetUntracked())
		})
	})
	cx.Effect(func() {
		if app.ConnStatus.Get() == "connected" {
			cx.Untrack(func() { switching.Set(false) })
		}
	})
	effectiveWorkspace := func() string {
		id := workspaceID.Get()
		for _, w := range app.Workspaces.Get() {
			if w.ID == id && !w.Archived {
				return id
			}
		}
		for _, w := range app.Workspaces.Get() {
			if !w.Archived {
				return w.ID
			}
		}
		return ""
	}
	canSend := func() bool {
		if switching.Get() || strings.TrimSpace(text.Get()) == "" && len(files.Get()) == 0 {
			return false
		}
		if target.Get() == formdata.ShareTargetNew {
			return effectiveWorkspace() != ""
		}
		return sessionID.Get() != ""
	}
	send := func() {
		d := sh.Current()
		if d == nil || !core.Untracked(cx, canSend) {
			return
		}
		t := state.ShareTarget{HostID: app.ActiveHostID.GetUntracked()}
		if target.GetUntracked() == formdata.ShareTargetNew {
			t.WorkspaceID = core.Untracked(cx, effectiveWorkspace)
			t.Provider = provider.GetUntracked()
		} else {
			t.SessionID = sessionID.GetUntracked()
		}
		sh.Send(d.ID, t, text.GetUntracked(), files.GetUntracked())
	}
	discard := func() {
		if d := sh.Current(); d != nil {
			sh.Discard(d.ID)
		}
	}

	hosts := func() []ui.Option[string] {
		var opts []ui.Option[string]
		for _, h := range sh.HostsByRecent() {
			opts = append(opts, ui.Option[string]{Value: h.ID, Label: h.Name, TestID: "share-host-" + h.ID})
		}
		return opts
	}
	removeFile := func(p string) {
		files.Update(func(list []state.OutboxFile) []state.OutboxFile {
			out := make([]state.OutboxFile, 0, len(list))
			for _, f := range list {
				if f.Path != p {
					out = append(out, f)
				}
			}
			return out
		})
	}

	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.ShareTargetSheet(cx, app, sheetui.ShareForm{
			Text: text, Target: target, Query: query, Session: sessionID, Workspace: workspaceID, Provider: provider,
			Files: files.Get, RemoveFile: removeFile, Hosts: hosts, Switching: switching.Get, EffectiveWorkspace: effectiveWorkspace,
			CanSend: canSend, Send: send, Discard: discard,
		})
	}
	return motion.Dialog{
		TestID:    "share-target-dialog",
		Open:      func() bool { return sh.Current() != nil },
		TitleFunc: func() string { return locales.ShareTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(480), core.Pt(560)),
		// The sheet stays until the share is sent or discarded, so a share is never dropped by a stray tap outside it.
		OnOpenChange: func(bool, base.Reason) {},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, Width: core.Pct(100)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(app.Hosts.Get()) > 1 },
						Then: func(cx *core.Scope) core.Node {
							return formdata.ModalField(cx, func() string { return locales.ShareHost(cx) }, "",
								motion.Select[string]{
									TestID:      "share-host",
									Value:       app.ActiveHostID.Get,
									OnChange:    sh.SelectHost,
									OptionsFunc: hosts,
								})
						},
					},
					motion.Tabs[string]{
						TestID:    "share-target",
						LabelFunc: func() string { return locales.ShareTitle(cx) },
						Equal:     true,
						Value:     target.Get,
						OnChange:  target.Set,
						Options: []ui.Option[string]{
							{Value: formdata.ShareTargetExisting, LabelFunc: func() string { return locales.ShareExistingSession(cx) }, TestID: "share-target-existing"},
							{Value: formdata.ShareTargetNew, LabelFunc: func() string { return locales.ShareNewSession(cx) }, TestID: "share-target-new"},
						},
					},
					core.Show{
						When: switching.Get,
						Then: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string { return locales.HostConnecting(cx) }, 12.5, ui.Regular, colors.Muted)
						},
						Else: func(cx *core.Scope) core.Node {
							return motion.Reveal{
								When: func() bool { return target.Get() == formdata.ShareTargetNew },
								Then: func(cx *core.Scope) core.Node {
									return shareNewSessionFields(cx, app, workspaceID, effectiveWorkspace, provider)
								},
								Else: func(cx *core.Scope) core.Node { return shareSessionPicker(cx, app, query, sessionID) },
							}
						},
					},
					formdata.ModalField(cx, func() string { return locales.ShareMessage(cx) }, "",
						motion.Input{
							TestID:    "share-text",
							Value:     text.Get,
							OnChange:  text.Set,
							Multiline: true,
							LabelFunc: func() string { return locales.ShareMessage(cx) },
							Style:     core.Style{MinHeight: core.Pt(72), MaxHeight: core.Pt(160)},
						}),
					core.Show{
						When: func() bool { return len(files.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "share-files",
								Style:  core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
								Children: []core.Node{
									core.Each(files.Get, func(f state.OutboxFile) string { return f.Path },
										func(cx *core.Scope, item func() state.OutboxFile, _ func() int) core.Node {
											return shareFileChip(cx, item, func() { removeFile(item().Path) })
										}),
								},
							}
						},
					},
					core.Show{
						When: func() bool { return !switching.Get() && app.ConnStatus.Get() != "connected" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									theme.Icon(lucide.CloudOff, 13, colors.Muted),
									theme.Textf(func() string { return locales.ShareHostOffline(cx) }, 12, ui.Regular, colors.Muted),
								},
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TestID:   "share-discard",
				TextFunc: func() string { return locales.ShareDiscard(cx) },
				Variant:  ui.ButtonSecondary,
				OnPress:  discard,
			},
			motion.Action{
				TestID:   "share-send",
				TextFunc: func() string { return locales.ShareSend(cx) },
				Icon:     lucide.Send,
				Variant:  ui.ButtonPrimary,
				Disabled: func() bool { return !canSend() },
				OnPress:  send,
			},
		},
	}
}

// shareNewSessionFields picks the workspace and provider of the session a share starts.
func shareNewSessionFields(cx *core.Scope, app *state.AppState, workspaceID *core.Signal[string], effectiveWorkspace func() string, provider *core.Signal[string]) core.Node {
	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			formdata.ModalField(cx, func() string { return locales.ShareWorkspace(cx) }, "",
				motion.Select[string]{
					TestID:      "share-workspace",
					Value:       effectiveWorkspace,
					OnChange:    workspaceID.Set,
					OptionsFunc: func() []ui.Option[string] { return formdata.ShareWorkspaces(app) },
				}),
			formdata.ModalField(cx, func() string { return locales.ComposerProvider(cx) }, "",
				motion.Select[string]{
					TestID:      "share-provider",
					Value:       func() string { return formdata.ShareProvider(app, provider) },
					OnChange:    provider.Set,
					OptionsFunc: func() []ui.Option[string] { return formdata.ShareProviders(app) },
				}),
		},
	}
}

// shareSessionPicker lists the sessions a share can go to, those that need attention first, with a search over their titles and workspaces.
func shareSessionPicker(cx *core.Scope, app *state.AppState, query, sessionID *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	rows := func() []protocol.SessionSnapshot {
		list := app.Shares.ShareSessions(query.Get())
		if len(list) > shareSessionRows {
			list = list[:shareSessionRows]
		}
		return list
	}
	return core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			motion.Input{
				TestID:          "share-session-search",
				Value:           query.Get,
				OnChange:        query.Set,
				PlaceholderFunc: func() string { return locales.ShareSearchSessions(cx) },
				LabelFunc:       func() string { return locales.ShareSearchSessions(cx) },
			},
			core.Show{
				When: func() bool { return len(rows()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.ShareNoSessions(cx) }, 12.5, ui.Regular, colors.Muted)
				},
			},
			core.Each(rows, func(a protocol.SessionSnapshot) string { return a.ID },
				func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
					selected := func() bool { return sessionID.Get() == item().ID }
					return motion.Button{
						TestID:  "share-session-" + item().ID,
						Label:   item().Title,
						OnPress: func(core.PressEvent) { sessionID.Set(item().ID) },
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          8,
							Padding:      core.Symmetric(6, 10),
							CornerRadius: 8,
							BorderWidth:  1,
						},
						StyleFunc: func() core.Style {
							if selected() {
								return core.Style{Background: colors.Raised(), BorderColor: colors.Accent()}
							}
							return core.Style{BorderColor: colors.Line()}
						},
						Children: []core.Node{
							theme.ProviderMark{Provider: item().Provider, Size: 16},
							core.View{
								Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return item().Title },
										MaxLines:    1,
										Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
									},
									core.Text{
										ContentFunc: func() string { return formdata.ShareWorkspaceTitle(app, item().WorkspaceID) },
										MaxLines:    1,
										Style:       core.Style{FontSize: 11.5},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
									},
								},
							},
							core.Show{
								When: func() bool { return item().AttentionRequired },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style:     core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, FlexShrink: core.NoShrink},
										StyleFunc: func() core.Style { return core.Style{Background: theme.StatusWarning(cx.Dark())} },
									}
								},
							},
						},
					}
				}),
		},
	}
}

// shareFileChip shows a shared file the share will attach, with a button that leaves it out.
func shareFileChip(cx *core.Scope, item func() state.OutboxFile, remove func()) core.Node {
	colors := ui.ColorsOf(cx)
	icon := lucide.File
	if strings.HasPrefix(item().MIME, "image/") {
		icon = lucide.Image
	}
	return core.View{
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          5,
			Padding:      core.Edges{Top: 3, Right: 3, Bottom: 3, Left: 8},
			CornerRadius: 6,
			BorderWidth:  1,
			MaxWidth:     core.Pt(240),
		},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
		Children: []core.Node{
			theme.Icon(icon, 12.5, colors.Muted),
			core.Text{
				ContentFunc: func() string { return item().Name },
				MaxLines:    1,
				Style:       core.Style{FontSize: 12, FlexShrink: core.Shrink(1)},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
			},
			theme.Textf(func() string { return state.FormatBytes(uint64(max(item().Size, 0))) }, 11, ui.Regular, colors.Faint),
			motion.IconButton{
				TestID:    "share-file-remove",
				Icon:      lucide.X,
				Size:      18,
				LabelFunc: func() string { return locales.ShareRemoveFile(cx) },
				OnPress:   remove,
			},
		},
	}
}
