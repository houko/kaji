package thread

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneScripts are the workspace's scripts, and what they and the terminals run with: variables and secrets.
type phoneScripts struct {
	app    *state.AppState
	colors phone.Colors
	// key and value are the variable being written; known says that it exists.
	editing, known, reveal, sync *core.Signal[bool]
	key, value                   *core.Signal[string]
	// secret is the one being written, and replaces says that it exists.
	secreting, replaces, visible *core.Signal[bool]
	// dropping and burning ask before the variable or the secret is deleted.
	dropping, burning   *core.Signal[bool]
	secret, secretValue *core.Signal[string]
}

func phoneScriptsPage(cx *core.Scope, app *state.AppState) core.Node {
	flag := func(v bool) *core.Signal[bool] { return core.NewSignal(cx, v) }
	text := func() *core.Signal[string] { return core.NewSignal(cx, "") }
	s := &phoneScripts{app: app, colors: phone.ColorsOf(cx), editing: flag(false), known: flag(false), reveal: flag(false), sync: flag(true), key: text(), value: text(), secreting: flag(false), dropping: flag(false), burning: flag(false), replaces: flag(false), visible: flag(false), secret: text(), secretValue: text()}
	return core.View{TestID: "pane-scripts", Style: phone.Fill, Children: []core.Node{
		toolHeader(cx, app, state.PaneScripts),
		phone.OfflineBar(cx, app),
		phone.Column("scripts-list", s.setup(cx), s.scripts(cx), s.env(cx), s.secrets(cx)),
		s.sheets(cx),
	}}
}

// setup is how the worktree's own setup went, with each command's log.
func (s *phoneScripts) setup(cx *core.Scope) core.Node {
	app := s.app
	snap := func() protocol.WorkspaceSetupSnapshot {
		if v := app.SelectedWorkspaceSetup(); v != nil {
			return *v
		}
		return protocol.WorkspaceSetupSnapshot{}
	}
	status := func() protocol.WorkspaceSetupStatus { return snap().Status }
	runnable := func() bool {
		ws := app.SelectedWorkspace()
		return status() != protocol.SetupRunning && ws != nil && !ws.Archived && !workspace.RecoveryNeedsBanner(app.SelectedWorkspaceRecovery())
	}
	mono := func(id string, show func() bool, text func() string) core.Node {
		return core.Show{When: show, Then: func(cx *core.Scope) core.Node { return phone.Pad(0, phone.MonoBox(cx, id, text)) }}
	}
	return core.Show{When: func() bool { return status() != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "workspace-setup-section", Style: core.Style{Gap: 8, Padding: core.Edges{Bottom: 8}}, Children: []core.Node{
			phone.SectionHeader(cx, reviewdata.Saying(cx, locales.SetupTitle), func() string { return workspace.SetupStatusLabel(cx, status()) }),
			mono("workspace-setup-error", func() bool { return snap().Error != "" && len(snap().Detail.Commands) == 0 }, func() string { return snap().Error }),
			mono("workspace-setup-pending", func() bool { return status() == protocol.SetupBlocked }, func() string { return strings.Join(snap().PendingCommands, "\n") }),
			core.Each(func() []protocol.WorktreeSharedDirectory { return snap().Detail.SharedDirectories }, func(d protocol.WorktreeSharedDirectory) string { return d.Path }, func(cx *core.Scope, d func() protocol.WorktreeSharedDirectory, _ func() int) core.Node {
				return phone.OrderFact(cx, "setup-shared-"+core.Untracked(cx, d).Path, func() string { return d().Path }, func() string { return workspace.SharedDirectoryStatus(cx, d()) })
			}),
			core.Each(func() []protocol.WorktreeSetupCommand { return snap().Detail.Commands }, func(c protocol.WorktreeSetupCommand) int { return c.Index }, func(cx *core.Scope, c func() protocol.WorktreeSetupCommand, _ func() int) core.Node {
				id := strconv.Itoa(core.Untracked(cx, c).Index)
				return s.logged(cx, loggedRow{id: "setup-command-" + id, lead: workspace.SetupStatusIcon(cx, func() protocol.WorkspaceSetupStatus { return workspace.CommandStatus(c()) }, 18), name: func() string { return c().Command }, value: func() string {
					return phoneSpan(cx, time.Duration(c().DurationMs)*time.Millisecond)
				}, log: func() string { return workspace.RenderSetupLog(c().Log) }, status: func() string { return workspace.SetupStatusLabel(cx, workspace.CommandStatus(c())) }, open: core.Untracked(cx, c).Status == protocol.SetupCommandFailed})
			}),
			core.Show{When: runnable, Then: func(cx *core.Scope) core.Node {
				return phone.Pad(0, phone.Button{TestID: "btn-setup-run", Icon: lucide.Hammer, Text: func() string {
					if status() == protocol.SetupBlocked {
						return locales.SetupRun(cx)
					}
					return locales.SetupRunAgain(cx)
				}, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() {
					if ws := app.SelectedWorkspace(); ws != nil {
						app.RunWorkspaceSetup(ws.ID)
					}
				}})
			}},
		}}
	}}
}

// loggedRow is something that runs, whose log unfolds under it.
type loggedRow struct {
	id string
	// toggle is the row's own test id, id when empty.
	toggle       string
	lead         core.Node
	name, detail func() string
	value, log   func() string
	// status says to assistive technology what lead shows. It is nil when value does.
	status func() string
	end    core.Node
	open   bool
}

func (s *phoneScripts) logged(cx *core.Scope, r loggedRow) core.Node {
	colors, open := s.colors, core.NewSignal(cx, r.open)
	names := []core.Node{phone.Label(r.name, phone.TypeMonoName, colors.Text, 1)}
	if r.detail != nil {
		names[0] = phone.Label(r.name, phone.TypeLabel, colors.Text, 1)
		names = append(names, phone.Label(r.detail, phone.TypeMono, colors.Muted, 1))
	}
	kids := []core.Node{r.lead, core.View{Style: phone.Grow.Merge(core.Style{Gap: 1}), Children: names}}
	if r.value != nil {
		kids = append(kids, phone.Label(r.value, phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink}), colors.Faint, 1))
	}
	label := func() string {
		parts := []string{r.name()}
		for _, part := range []func() string{r.status, r.value} {
			if part != nil {
				parts = append(parts, part())
			}
		}
		return phone.Spoken(parts...)
	}
	has := func() bool { return strings.TrimSpace(r.log()) != "" }
	kids = append(kids, core.Show{When: has, Then: func(*core.Scope) core.Node {
		return theme.Icon(func() *core.SVG {
			if open.Get() {
				return lucide.ChevronDown()
			}
			return lucide.ChevronRight()
		}, 18, colors.Faint)
	}})
	return core.View{TestID: r.id, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: []core.Node{
			base.Button{TestID: reviewdata.NonEmpty(r.toggle, r.id+"-toggle"), LabelFunc: label, Expanded: open.Get, Disabled: func() bool { return !has() }, OnPress: func(core.PressEvent) { open.Set(!open.GetUntracked()) },
				Style: phone.Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(56), Padding: core.Symmetric(8, phone.Inset)}), StyleFunc: phone.Pressed(cx), Children: kids},
			r.end,
		}},
		core.Show{When: func() bool { return open.Get() && has() }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Edges{Bottom: 12}}, Children: []core.Node{phone.Pad(0, phone.MonoBox(cx, r.id+"-log", r.log))}}
		}},
	}}
}

func (s *phoneScripts) scripts(cx *core.Scope) core.Node {
	app, colors := s.app, s.colors
	broken := func() bool { return app.ScriptsError.Get() != "" }
	return core.Group{core.Show{When: broken, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "scripts-config-error", Style: core.Style{Padding: core.Symmetric(12, 0), Gap: 8}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Left: phone.Inset, Right: 4}}, Children: []core.Node{
				core.View{Style: phone.Grow, Children: []core.Node{phone.Label(reviewdata.Saying(cx, locales.ScriptsConfigFailed), phone.TypeBody, colors.Danger, 0)}},
				phone.IconButton{TestID: "scripts-reload", Icon: lucide.RefreshCw, Label: reviewdata.Saying(cx, locales.FileReload), Disabled: func() bool { return !phone.Online(app) }, OnPress: app.ReloadScripts},
			}},
			phone.Pad(0, phone.MonoBox(cx, "scripts-config-error-detail", app.ScriptsError.Get)),
		}}
	}}, core.Show{When: func() bool { return len(app.WorkspaceScripts.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return !broken() }, Then: func(cx *core.Scope) core.Node {
			return phone.Pad(0, core.View{Style: core.Style{Padding: core.Symmetric(20, 0), Gap: 14}, Children: []core.Node{
				phone.Label(reviewdata.Saying(cx, locales.ScriptsEmpty), phone.TypeBody, colors.Muted, 0),
				phone.Button{TestID: "btn-scripts-configure", Icon: lucide.Sparkles, Text: reviewdata.Saying(cx, locales.ScriptsConfigure), Disabled: func() bool { return !phone.Online(app) }, OnPress: app.ConfigureScripts},
			}})
		}}
	}, Else: func(cx *core.Scope) core.Node {
		return core.EachFunc(app.WorkspaceScripts.Get, func(sc protocol.ScriptStatus) string {
			key := sc.WorkspaceID + "/" + sc.ScriptID
			if sc.StartedAt != nil {
				key += sc.StartedAt.Format(time.RFC3339Nano)
			}
			return key
		}, workspace.EqualScriptStatus, func(cx *core.Scope, sc func() protocol.ScriptStatus, _ func() int) core.Node {
			run := core.Untracked(cx, sc)
			lamp := core.View{Style: core.Style{Width: core.Pt(18), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{phone.Swatch(func() core.Color {
				switch {
				case !sc().Running:
					return colors.Faint()
				case sc().Health == protocol.ScriptHealthPending:
					return colors.Waiting()
				case sc().Health == protocol.ScriptHealthUnhealthy:
					return colors.Danger()
				}
				return colors.Up()
			})}}
			return core.Group{
				s.logged(cx, loggedRow{id: "script-" + run.ScriptID, toggle: "toggle-script-log-" + run.ScriptID, lead: lamp, name: func() string { return sc().Name }, detail: func() string { return sc().Command }, value: func() string { return s.health(cx, sc()) }, log: func() string { return sc().OutputTail }, end: core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 4}, FlexShrink: core.NoShrink}, Children: []core.Node{
					core.Show{When: func() bool { return sc().Running && sc().Port > 0 }, Then: func(cx *core.Scope) core.Node {
						return phone.TextAction(cx, "script-port-"+run.ScriptID, func() string { return fmt.Sprintf(":%d", sc().Port) }, func() { app.OpenURLInBrowser(fmt.Sprintf("http://127.0.0.1:%d", core.Untracked(cx, sc).Port)) })
					}},
					core.Show{When: func() bool { return sc().Running }, Then: func(cx *core.Scope) core.Node {
						return phone.IconButton{TestID: "script-stop-" + run.ScriptID, Icon: lucide.Square, Label: reviewdata.Saying(cx, locales.ScriptsStop), Tint: colors.Danger, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { app.StopScript(run) }}
					}, Else: func(cx *core.Scope) core.Node {
						return phone.IconButton{TestID: "script-run-" + run.ScriptID, Icon: lucide.Play, Label: reviewdata.Saying(cx, locales.ScriptsRun), Tint: colors.Text, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { app.StartScript(run.ScriptID) }}
					}},
				}}}),
				phone.Hairline(cx, phone.Inset+30),
			}
		})
	}}}
}

// health says how a running service answers, unless it does.
func (s *phoneScripts) health(cx *core.Scope, sc protocol.ScriptStatus) string {
	switch {
	case !sc.Running:
		return ""
	case sc.Health == protocol.ScriptHealthPending:
		return locales.ScriptsHealthPending(cx)
	case sc.Health == protocol.ScriptHealthUnhealthy:
		return locales.ScriptsHealthUnhealthy(cx)
	}
	return ""
}

// env are the workspace's variables, whose values stay covered until the user asks for them.
func (s *phoneScripts) env(cx *core.Scope) core.Node {
	app := s.app
	entries := core.NewMemoFunc(cx, func() []workspace.EnvEntry { return workspace.EnvEntries(app.WorkspaceEnv.Get()) }, nil).Get
	return core.View{TestID: "ws-env-section", Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Top: 10, Right: 4}}, Children: []core.Node{
			core.View{Style: phone.Grow, Children: []core.Node{phone.SectionHeader(cx, reviewdata.Saying(cx, locales.WsEnvTitle), nil)}},
			phone.IconButton{TestID: "btn-ws-env-reveal", Icon: func() *core.SVG {
				if s.reveal.Get() {
					return lucide.EyeOff()
				}
				return lucide.Eye()
			}, Label: reviewdata.Saying(cx, locales.ScriptsToggleValues), OnPress: func() { s.reveal.Set(!s.reveal.GetUntracked()) }},
		}},
		core.Each(entries, func(e workspace.EnvEntry) string { return e.Key }, func(cx *core.Scope, e func() workspace.EnvEntry, _ func() int) core.Node {
			key := core.Untracked(cx, e).Key
			return core.Group{phone.ActionRow{TestID: "ws-env-row-" + key, Text: func() string { return key }, ValueMono: true, Value: func() string {
				if s.reveal.Get() {
					return e().Value
				}
				return "••••••••"
			}, OnPress: func() { s.write(core.Untracked(cx, e), true) }}, phone.Hairline(cx, phone.Inset)}
		}),
		phone.ActionRow{TestID: "btn-ws-env-new", Icon: lucide.Plus, Text: reviewdata.Saying(cx, locales.WsEnvAddVar), Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { s.write(workspace.EnvEntry{}, false) }},
		phone.Hairline(cx, phone.Inset),
		switchRow(cx, "ws-env-sync", reviewdata.Saying(cx, locales.WsEnvSyncDisk), s.sync.Get, s.sync.Set),
	}}
}

func (s *phoneScripts) write(e workspace.EnvEntry, known bool) {
	s.key.Set(e.Key)
	s.value.Set(e.Value)
	s.known.Set(known)
	s.editing.Set(true)
}

func (s *phoneScripts) scopeID() string {
	if ws := s.app.SelectedWorkspace(); ws != nil {
		return ws.ID
	}
	return ""
}

// secrets are the names in effect. Only the workspace's own can be replaced, and no value ever shows again.
func (s *phoneScripts) secrets(cx *core.Scope) core.Node {
	app := s.app
	manage := func() bool { return app.CanManageSecrets(protocol.SecretScopeWorkspace) }
	return core.Show{When: func() bool { return len(app.WorkspaceSecrets.Get()) > 0 || manage() }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "ws-secrets", Style: core.Style{Padding: core.Edges{Top: 10, Bottom: 24}}, Children: []core.Node{
			phone.SectionHeader(cx, reviewdata.Saying(cx, locales.SecretsTitle), nil),
			core.Each(app.WorkspaceSecrets.Get, func(i protocol.SecretInfo) string { return string(i.Scope) + "/" + i.Name }, func(cx *core.Scope, i func() protocol.SecretInfo, _ func() int) core.Node {
				first := core.Untracked(cx, i)
				scope := func() string {
					switch i().Scope {
					case protocol.SecretScopeDaemon:
						return locales.SecretsScopeDaemon(cx)
					case protocol.SecretScopeProject:
						return locales.SecretsScopeProject(cx)
					}
					return locales.SecretsScopeWorkspace(cx)
				}
				return core.Group{phone.ActionRow{TestID: "ws-secrets-row-" + first.Name, Icon: lucide.Lock, Text: func() string { return first.Name }, Value: scope,
					Disabled: func() bool {
						return i().Scope != protocol.SecretScopeWorkspace || i().ScopeID != s.scopeID() || !manage()
					}, OnPress: func() { s.keep(first.Name, true) }}, phone.Hairline(cx, 50)}
			}),
			core.Show{When: manage, Then: func(cx *core.Scope) core.Node {
				return phone.ActionRow{TestID: "ws-secrets-add", Icon: lucide.Plus, Text: reviewdata.Saying(cx, locales.SecretsAdd), Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { s.keep("", false) }}
			}},
		}}
	}}
}

func (s *phoneScripts) keep(name string, replaces bool) {
	s.secret.Set(name)
	s.secretValue.Set("")
	s.visible.Set(false)
	s.replaces.Set(replaces)
	s.secreting.Set(true)
}

func (s *phoneScripts) sheets(cx *core.Scope) core.Node {
	app := s.app
	blank := func() bool { return strings.TrimSpace(s.key.Get()) == "" }
	save := func() {
		if core.Untracked(cx, blank) {
			return
		}
		v := s.value.GetUntracked()
		s.editing.Set(false)
		workspace.SetWorkspaceEnv(app, strings.TrimSpace(s.key.GetUntracked()), &v, s.sync.GetUntracked())
	}
	// A name or a value the host would refuse says why.
	refused := func() string {
		name, v := s.secret.Get(), s.secretValue.Get()
		switch {
		case name != "" && !protocol.ValidSecretName(name):
			return locales.SecretsNameHint(cx)
		case v != "" && len(v) < protocol.MinSecretValueLen:
			return locales.SecretsTooShort(cx, strconv.Itoa(protocol.MinSecretValueLen))
		case v != "" && len(v) < protocol.ShortSecretValueLen:
			return locales.SecretsShortWarning(cx)
		}
		return ""
	}
	ready := func() bool {
		return protocol.ValidSecretName(s.secret.Get()) && len(s.secretValue.Get()) >= protocol.MinSecretValueLen
	}
	keep := func() {
		if !core.Untracked(cx, ready) {
			return
		}
		app.SaveSecret(protocol.SecretSetRequest{Scope: protocol.SecretScopeWorkspace, ScopeID: core.Untracked(cx, s.scopeID), Name: s.secret.GetUntracked(), Value: s.secretValue.GetUntracked()}, func() {
			s.secretValue.Set("")
			s.secreting.Set(false)
		})
	}
	asks := func(name *core.Signal[string]) func(*core.Scope) string {
		return func(cx *core.Scope) string { return locales.PhThreadDeleteAsk(cx, name.Get()) }
	}
	return core.Group{
		phone.Sheet{TestID: "ws-env-sheet", Open: s.editing.Get, OnClose: func() { s.editing.Set(false) }, Title: reviewdata.Saying(cx, locales.WsEnvAddVar), NoTitle: true, Children: []core.Node{phone.Pad(10,
			phone.Field{TestID: "ws-env-key-input", Exact: true, Value: s.key.Get, OnChange: s.key.Set, Placeholder: reviewdata.Saying(cx, locales.WsEnvKeyPlaceholder), Disabled: s.known.Get, Mono: true},
			phone.Field{TestID: "ws-env-val-input", Exact: true, Value: s.value.Get, OnChange: s.value.Set, OnSubmit: save, Placeholder: reviewdata.Saying(cx, locales.WsEnvValPlaceholder), Mono: true},
			phone.Button{TestID: "btn-ws-env-add", Kind: phone.Primary, Text: reviewdata.Saying(cx, locales.ActionSave), Disabled: func() bool { return blank() || !phone.Online(app) }, OnPress: save},
			core.Show{When: s.known.Get, Then: func(cx *core.Scope) core.Node {
				return phone.DangerAction(cx, "btn-ws-env-delete", reviewdata.Saying(cx, locales.ActionDelete), func() bool { return !phone.Online(app) }, func() {
					s.editing.Set(false)
					s.dropping.Set(true)
				})
			}},
		)}},
		phone.Sheet{TestID: "ws-secrets-form", Open: s.secreting.Get, OnClose: func() { s.secreting.Set(false) }, Title: reviewdata.Saying(cx, locales.SecretsAdd), NoTitle: true, Children: []core.Node{phone.Pad(10,
			phone.Field{TestID: "ws-secrets-name", Exact: true, Value: s.secret.Get, OnChange: func(v string) { s.secret.Set(strings.ToUpper(v)) }, Placeholder: reviewdata.Saying(cx, locales.SecretsNamePlaceholder), Disabled: s.replaces.Get, Mono: true},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: []core.Node{
				core.Each(func() []bool { return []bool{!s.visible.Get()} }, func(masked bool) bool { return masked }, func(cx *core.Scope, masked func() bool, _ func() int) core.Node {
					return ui.Input{TestID: "ws-secrets-value", Value: s.secretValue.Get, OnChange: s.secretValue.Set, OnSubmit: func(string) { keep() }, Masked: core.Untracked(cx, masked), NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
						PlaceholderFunc: reviewdata.Saying(cx, locales.SecretsValuePlaceholder), LabelFunc: reviewdata.Saying(cx, locales.SecretsValuePlaceholder), Style: phone.Grow.Merge(core.Style{MinHeight: core.Pt(phone.Target), FontSize: 16}).Merge(phone.Rounded(phone.RadiusButton))}
				}),
				phone.IconButton{TestID: "ws-secrets-reveal", Icon: func() *core.SVG {
					if s.visible.Get() {
						return lucide.EyeOff()
					}
					return lucide.Eye()
				}, Label: reviewdata.Saying(cx, locales.SecretsShowValue), OnPress: func() { s.visible.Set(!s.visible.GetUntracked()) }},
			}},
			core.Show{When: func() bool { return refused() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(refused, phone.TypeMeta, s.colors.Waiting, 0) }},
			phone.Button{TestID: "ws-secrets-save", Kind: phone.Primary, Text: reviewdata.Saying(cx, locales.ActionSave), Disabled: func() bool { return !ready() || !phone.Online(app) }, OnPress: keep},
			core.Show{When: s.replaces.Get, Then: func(cx *core.Scope) core.Node {
				return phone.DangerAction(cx, "ws-secrets-delete", reviewdata.Saying(cx, locales.ActionDelete), func() bool { return !phone.Online(app) }, func() {
					s.secreting.Set(false)
					s.burning.Set(true)
				})
			}},
		)}},
		phoneConfirm(cx, "ws-env-delete", s.dropping, asks(s.key), locales.ActionDelete, func() {
			workspace.SetWorkspaceEnv(app, s.key.GetUntracked(), nil, s.sync.GetUntracked())
		}),
		phoneConfirm(cx, "ws-secrets-delete", s.burning, asks(s.secret), locales.ActionDelete, func() {
			app.DeleteSecret(protocol.SecretScopeWorkspace, core.Untracked(cx, s.scopeID), s.secret.GetUntracked(), func() {})
		}),
	}
}
