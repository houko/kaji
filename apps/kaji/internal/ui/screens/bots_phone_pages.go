package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneFile is a text file a bot or group keeps, by the name it saves under and the path it shows.
type phoneFile struct{ name, path, body string }

// phoneFiles lists such files, each opening in a sheet that edits or deletes it.
type phoneFiles struct {
	title, name, body, save, add string // testIDs of the list, the sheet's fields and buttons
	edit, remove                 func(name string) string
	label, nameHint, bodyHint    func() string
	empty                        func() string
	files                        func() []phoneFile
	write                        func(name, body string)
	delete                       func(name string)
}

func (f phoneFiles) Render(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	open, name, body := core.NewSignal(cx, false), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	// The file being edited, whose name stays; empty for a new one.
	editing := core.NewSignal(cx, "")
	show := func(file phoneFile) {
		editing.Set(file.name)
		name.Set(file.name)
		body.Set(file.body)
		open.Set(true)
	}
	shut := func() { open.Set(false) }
	offline := func() bool { return !phone.Online(app) }
	off := func() bool { return offline() || strings.TrimSpace(name.Get()) == "" }
	return core.View{TestID: f.title, Children: []core.Node{
		phone.SectionHeader(cx, f.label, nil),
		core.Show{When: func() bool { return f.empty != nil && len(f.files()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Pad(0, phone.Label(f.empty, phone.TypeBody, colors.Muted, 0))
		}},
		core.View{Children: []core.Node{
			core.Each(f.files, func(file phoneFile) string { return file.name }, func(cx *core.Scope, item func() phoneFile, _ func() int) core.Node {
				return core.Group{phone.ActionRow{TestID: f.edit(item().name), Icon: lucide.FileText, Text: func() string { return item().path }, Push: true, OnPress: func() { show(item()) }}, phone.Hairline(cx, 50)}
			}),
			phone.ActionRow{TestID: f.add, Icon: lucide.Plus, Text: func() string { return locales.AcpCatalogAdd(cx) }, Disabled: offline, OnPress: func() { show(phoneFile{}) }},
		}},
		phone.Sheet{TestID: f.title + "-sheet", Open: open.Get, OnClose: shut, Title: f.label, Children: []core.Node{phone.Pad(10,
			phone.Field{TestID: f.name, Value: name.Get, OnChange: name.Set, Mono: true, Placeholder: f.nameHint, Disabled: func() bool { return editing.Get() != "" }},
			phone.Editor{TestID: f.body, Value: body.Get, OnChange: body.Set, Label: f.bodyHint, Placeholder: f.bodyHint},
			phone.Button{TestID: f.save, Kind: phone.Primary, Text: func() string { return locales.ActionSave(cx) }, Disabled: off, OnPress: func() {
				f.write(strings.TrimSpace(name.GetUntracked()), body.GetUntracked())
				shut()
			}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				file := editing.Get()
				if file == "" {
					return nil
				}
				return core.View{Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{phone.DangerAction(cx, f.remove(file), func() string { return locales.ActionDelete(cx) }, offline, func() {
					f.delete(file)
					shut()
				})}}
			}),
		)}},
	}}
}

// phoneDraft is a whole file edited on its page, and what can be done with it.
func phoneDraft(cx *core.Scope, title func() string, editor phone.Editor, actions ...core.Node) core.Node {
	editor.Label = title
	return core.View{Children: []core.Node{
		phone.SectionHeader(cx, title, nil),
		phone.Pad(8, editor, phone.Buttons(actions...)),
	}}
}

// botPhoneMemory is what a bot reads before every task: its soul, its memory, topics and skills.
func botPhoneMemory(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	soul, memory := botMemoryDrafts(cx, app)
	id := func() string {
		if b := app.Bots.SelectedBot(); b != nil {
			return b.ID
		}
		return ""
	}
	bot := func() string { return core.Untracked(cx, id) }
	snapshot := func() protocol.BotMemorySnapshot {
		if s := app.Bots.Memory.Get(); s != nil {
			return *s
		}
		return protocol.BotMemorySnapshot{}
	}
	offline := func() bool { return !phone.Online(app) }
	save := func(testID string, same func() bool, press func()) core.Node {
		return phone.Button{TestID: testID, Text: func() string { return locales.ActionSave(cx) }, Disabled: func() bool { return offline() || same() }, OnPress: press}
	}
	return phone.Column("bot-memory-tab",
		phoneDraft(cx, func() string { return locales.BotsSoulTitle(cx) }, phone.Editor{TestID: "bot-soul-editor", Value: soul.Get, OnChange: soul.Set},
			save("bot-soul-save-btn", func() bool { return soul.Get() == snapshot().Soul }, func() { app.Bots.SaveSoul(bot(), soul.GetUntracked()) })),
		phoneDraft(cx, func() string { return locales.BotsMemoryTitle(cx) }, phone.Editor{TestID: "bot-memory-editor", Value: memory.Get, OnChange: memory.Set},
			save("bot-memory-save-btn", func() bool { return memory.Get() == snapshot().Memory }, func() { app.Bots.SaveMemory(bot(), memory.GetUntracked()) }),
			phone.Button{TestID: "bot-memory-upkeep-btn", Text: func() string { return locales.BotsMemoryUpkeep(cx) }, Busy: app.Bots.UpkeepBusy.Get, Disabled: offline, OnPress: func() { app.Bots.RunMemoryUpkeep(bot()) }},
			core.Show{When: func() bool { return snapshot().CanUndoMemory }, Then: func(cx *core.Scope) core.Node {
				return phone.Button{TestID: "bot-memory-undo-btn", Text: func() string { return locales.BotsMemoryUndo(cx) }, Disabled: offline, OnPress: func() { app.Bots.UndoMemory(bot()) }}
			}}),
		core.Show{When: func() bool { return strings.TrimSpace(snapshot().LastMemoryDiff) != "" }, Then: func(cx *core.Scope) core.Node {
			diff := phone.Label(func() string { return snapshot().LastMemoryDiff }, phone.TypeMeta.Merge(core.Style{Padding: core.Edges{Top: 8}}), colors.Faint, 0)
			diff.TestID = "bot-memory-diff"
			return phone.Pad(0, diff)
		}},
		phoneFiles{
			title: "bot-topics-list", name: "bot-topic-slug", body: "bot-topic-content", save: "bot-topic-save-btn", add: "bot-topic-add",
			edit: func(n string) string { return "bot-topic-edit-" + n }, remove: func(n string) string { return "bot-topic-delete-" + n },
			label: func() string { return locales.BotsTopicsTitle(cx) }, nameHint: func() string { return locales.BotsTopicSlugPlaceholder(cx) }, bodyHint: func() string { return locales.BotsTopicContentPlaceholder(cx) },
			files: func() []phoneFile {
				var out []phoneFile
				for _, t := range snapshot().Topics {
					out = append(out, phoneFile{t.Slug, "memory/" + t.Slug + ".md", t.Content})
				}
				return out
			},
			write: func(n, body string) { app.Bots.SaveTopic(bot(), n, body) }, delete: func(n string) { app.Bots.SaveTopic(bot(), n, "") },
		}.Render(cx, app),
		phoneFiles{
			title: "bot-skills-list", name: "bot-skill-slug", body: "bot-skill-content", save: "bot-skill-save-btn", add: "bot-skill-add",
			edit: func(n string) string { return "bot-skill-edit-" + n }, remove: func(n string) string { return "bot-skill-delete-" + n },
			label: func() string { return locales.BotsSkillsTitle(cx) }, nameHint: func() string { return locales.BotsSkillSlugPlaceholder(cx) }, bodyHint: func() string { return locales.BotsSkillContentPlaceholder(cx) },
			files: func() []phoneFile {
				var out []phoneFile
				for _, s := range snapshot().Skills {
					out = append(out, phoneFile{s.Slug, "skills/" + s.Slug + "/SKILL.md", s.Content})
				}
				return out
			},
			write: func(n, body string) { app.Bots.SaveSkill(bot(), n, body) }, delete: func(n string) { app.Bots.SaveSkill(bot(), n, "") },
		}.Render(cx, app),
	)
}

// connectorKinds are the services a bot can be asked from or use.
var connectorKinds = []ui.Option[string]{
	{Value: string(protocol.BotConnectorSlack), Label: "Slack"},
	{Value: string(protocol.BotConnectorGitHub), Label: "GitHub"},
	{Value: string(protocol.BotConnectorLinear), Label: "Linear"},
	{Value: string(protocol.BotConnectorGoogle), Label: "Google"},
	{Value: string(protocol.BotConnectorWebhook), Label: "Webhook"},
	{Value: string(protocol.BotConnectorMCP), Label: "MCP"},
}

// connectorKindsOf adds the services only newer daemons connect to.
func connectorKindsOf(cx *core.Scope, app *state.AppState) []ui.Option[string] {
	if core.Untracked(cx, app.Bots.HasChatServices) {
		return append(chatKinds[:len(chatKinds):len(chatKinds)], connectorKinds...)
	}
	return connectorKinds
}

// accessSourcesOf are the services in which people have a name that Who can ask can hold.
func accessSourcesOf(cx *core.Scope, app *state.AppState) []ui.Option[string] {
	if core.Untracked(cx, app.Bots.HasChatServices) {
		return append(chatKinds[:len(chatKinds):len(chatKinds)], connectorKinds[:3]...)
	}
	return connectorKinds[:3]
}

func connectorName(kind protocol.BotConnectorKind) string {
	for _, k := range append(chatKinds[:len(chatKinds):len(chatKinds)], connectorKinds...) {
		if k.Value == string(kind) {
			return k.Label
		}
	}
	return string(kind)
}

// botPhoneAccess is a bot's settings, what it is connected to and who may ask it.
func botPhoneAccess(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	bot := func() *protocol.Bot { return core.Untracked(cx, app.Bots.SelectedBot) }
	offline := func() bool { return !phone.Online(app) }
	addConnector, kind, target := core.NewSignal(cx, false), core.NewSignal(cx, string(protocol.BotConnectorSlack)), core.NewSignal(cx, "")
	token := core.NewSignal(cx, "")
	addRule, source, principal, name := core.NewSignal(cx, false), core.NewSignal(cx, string(protocol.BotConnectorSlack)), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	return phone.Column("bot-access-tab",
		core.View{Style: core.Style{Padding: core.Edges{Top: 4, Right: phone.Inset, Left: phone.Inset}}, Children: []core.Node{botProfileSection(cx, app)}},

		phone.SectionHeader(cx, func() string { return locales.BotsConnectorsTitle(cx) }, nil),
		core.Show{When: func() bool { return app.Bots.RotatedWebhookSecret.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "bot-rotated-secret-banner", Style: core.Style{Gap: 8, Padding: core.Edges{Right: phone.Inset, Bottom: 8, Left: phone.Inset}}, Children: []core.Node{
				phone.Label(func() string { return locales.BotsConnectorNewSecret(cx) }, phone.TypeBody, colors.Waiting, 0),
				phone.MonoBox(cx, "bot-rotated-secret", app.Bots.RotatedWebhookSecret.Get),
				phone.Buttons(
					phone.Button{TestID: "bot-secret-dismiss-btn", Grow: true, Text: func() string { return locales.BotsDismissBanner(cx) }, OnPress: func() { app.Bots.RotatedWebhookSecret.Set("") }},
					phone.Button{TestID: "bot-secret-copy-btn", Grow: true, Text: func() string { return locales.BotsCopySecret(cx) }, OnPress: func() { cx.SetClipboard(app.Bots.RotatedWebhookSecret.GetUntracked()) }},
				),
			}}
		}},
		core.View{Children: []core.Node{
			core.EachFunc(app.Bots.Connectors.Get, func(c protocol.BotConnector) string { return c.ID }, equalBotConnector, func(cx *core.Scope, item func() protocol.BotConnector, _ func() int) core.Node {
				return botPhoneConnector(cx, app, item)
			}),
			phone.ActionRow{TestID: "bot-connector-add-row", Icon: lucide.Plus, Text: func() string { return locales.BotsConnectorAdd(cx) }, Disabled: offline, OnPress: func() { addConnector.Set(true) }},
		}},

		core.View{TestID: "bot-who-can-ask-section", Children: []core.Node{
			phone.SectionHeader(cx, func() string { return locales.BotsWhoCanAskTitle(cx) }, nil),
			core.Show{When: func() bool { return len(app.Bots.AccessRules.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
				empty := phone.Label(func() string { return locales.BotsWhoCanAskEmpty(cx) }, phone.TypeBody, colors.Muted, 0)
				empty.TestID = "bot-who-can-ask-empty"
				return phone.Pad(0, empty)
			}},
			core.View{Children: []core.Node{
				core.EachFunc(app.Bots.AccessRules.Get, func(r protocol.BotAccessRule) string { return r.ID }, equalBotAccessRule, func(cx *core.Scope, item func() protocol.BotAccessRule, _ func() int) core.Node {
					id := item().ID
					return core.Group{core.View{TestID: "bot-access-rule-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(48), Padding: core.Edges{Left: phone.Inset, Right: 4}}, Children: []core.Node{
						core.View{Style: core.Style{Width: core.Pt(23)}, Children: []core.Node{theme.Icon(lucide.UserRound, 21, colors.Muted)}},
						phone.Label(func() string {
							if n := strings.TrimSpace(item().DisplayName); n != "" {
								return n
							}
							return item().Principal
						}, phone.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Text, 1),
						phone.Label(func() string {
							if strings.TrimSpace(item().DisplayName) != "" {
								return connectorName(item().Source) + " · " + item().Principal
							}
							return connectorName(item().Source)
						}, phone.TypeMeta.Merge(core.Style{FlexShrink: core.Shrink(1), MaxWidth: core.Pct(50)}), colors.Faint, 1),
						phone.IconButton{TestID: "bot-access-rule-delete-" + id, Icon: lucide.Trash, Size: 20, Label: func() string { return locales.ActionDelete(cx) + ", " + item().Principal }, Disabled: offline, OnPress: func() { r := item(); app.Bots.RemoveAccessRule(r.BotID, r.ID) }},
					}}, phone.Hairline(cx, 50)}
				}),
				phone.ActionRow{TestID: "bot-access-add-row", Icon: lucide.UserRoundPlus, Text: func() string { return locales.BotsWhoCanAskAdd(cx) }, Disabled: offline, OnPress: func() { addRule.Set(true) }},
				core.Show{When: func() bool { return len(app.Bots.AccessRules.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
					return core.Group{phone.Hairline(cx, 50), phone.ActionRow{TestID: "bot-keep-only-me-btn", Icon: lucide.Lock, Text: func() string { return locales.BotsKeepOnlyMe(cx) }, Disabled: offline, OnPress: func() {
						if b := bot(); b != nil {
							app.Bots.KeepOnlyMe(b.ID)
						}
					}}}
				}},
			}},
		}},

		phone.Sheet{TestID: "bot-connector-sheet", Open: addConnector.Get, OnClose: func() { addConnector.Set(false) }, Title: func() string { return locales.BotsConnectorAdd(cx) }, Children: []core.Node{phone.Pad(10,
			motion.Select[string]{TestID: "bot-connector-kind", LabelFunc: func() string { return locales.BotsConnectorsTitle(cx) }, Value: kind.Get, OnChange: kind.Set, Options: connectorKindsOf(cx, app), Style: phoneSelect},
			chatToken(kind, token, core.Style{}),
			phone.Field{TestID: "bot-connector-target", Exact: true, Value: target.Get, OnChange: target.Set, Placeholder: func() string { return connectorTargetHint(cx, kind.Get()) }},
			phone.Button{TestID: "bot-connector-add-btn", Kind: phone.Primary, Text: func() string { return locales.BotsConnectorAdd(cx) }, Disabled: func() bool { return offline() || tokenMissing(kind.Get(), token.Get()) }, OnPress: func() {
				b := bot()
				if b == nil {
					return
				}
				app.Bots.UpsertConnector(protocol.BotConnector{BotID: b.ID, Kind: protocol.BotConnectorKind(kind.GetUntracked()), Enabled: true, ChannelOrRepo: strings.TrimSpace(target.GetUntracked()), SigningSecret: connectorToken(kind.GetUntracked(), token.GetUntracked())}, nil)
				target.Set("")
				token.Set("")
				addConnector.Set(false)
			}},
		)}},
		phone.Sheet{TestID: "bot-access-sheet", Open: addRule.Get, OnClose: func() { addRule.Set(false) }, Title: func() string { return locales.BotsWhoCanAskAdd(cx) }, Children: []core.Node{phone.Pad(10,
			motion.Select[string]{TestID: "bot-access-source", LabelFunc: func() string { return locales.BotsConnectorsTitle(cx) }, Value: source.Get, OnChange: source.Set, Options: accessSourcesOf(cx, app), Style: phoneSelect},
			phone.Field{TestID: "bot-access-principal", Exact: true, Value: principal.Get, OnChange: principal.Set, Placeholder: func() string { return locales.BotsAccessPrincipalPlaceholder(cx) }},
			phone.Field{TestID: "bot-access-name", Value: name.Get, OnChange: name.Set, Placeholder: func() string { return locales.BotsAccessNamePlaceholder(cx) }},
			phone.Button{TestID: "bot-access-add-btn", Kind: phone.Primary, Text: func() string { return locales.BotsWhoCanAskAdd(cx) }, Disabled: func() bool { return offline() || strings.TrimSpace(principal.Get()) == "" }, OnPress: func() {
				b := bot()
				if b == nil {
					return
				}
				app.Bots.AddAccessRule(protocol.BotAccessRule{BotID: b.ID, Source: protocol.BotConnectorKind(source.GetUntracked()), Principal: strings.TrimSpace(principal.GetUntracked()), DisplayName: strings.TrimSpace(name.GetUntracked())})
				principal.Set("")
				name.Set("")
				addRule.Set(false)
			}},
		)}},
	)
}

// botPhoneConnector is one service of a bot: how to reach it there, its switch, and its webhook's address and key.
func botPhoneConnector(cx *core.Scope, app *state.AppState, item func() protocol.BotConnector) core.Node {
	colors := phone.ColorsOf(cx)
	id := item().ID
	offline := func() bool { return !phone.Online(app) }
	checked, pressed, failed := pressedSwitch(cx, func() bool { return item().Enabled })
	return core.Group{core.View{TestID: "bot-connector-row-" + id, Style: core.Style{Padding: core.Edges{Top: 8, Bottom: 8, Left: phone.Inset, Right: 4}}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
				phone.Label(func() string { return connectorName(item().Kind) }, phone.TypeLabel, colors.Text, 1),
				phone.Label(func() string {
					handle := ""
					if b := app.Bots.SelectedBot(); b != nil {
						handle = b.Handle
					}
					return localizedConnectorHint(cx, item(), handle)
				}, phone.TypeMeta, colors.Faint, 0),
			}},
			motion.Switch{TestID: "bot-connector-enabled-" + id, LabelFunc: func() string { return connectorName(item().Kind) + " " + locales.ProviderEnabled(cx) }, Checked: checked, Disabled: offline, OnChange: func(v bool) {
				c := item()
				c.Enabled = v
				pressed(v)
				app.Bots.UpsertConnector(c, failed)
			}},
			phone.IconButton{TestID: "bot-connector-delete-" + id, Icon: lucide.Trash, Size: 20, Label: func() string { return locales.ActionDelete(cx) + ", " + connectorName(item().Kind) }, Disabled: offline, OnPress: func() { c := item(); app.Bots.DeleteConnector(c.BotID, c.ID) }},
		}},
		chatConnectorState(cx, app, item, func(id string, text func() string, press func()) core.Node {
			return phone.Button{TestID: id, Text: text, Disabled: offline, OnPress: press}
		}),
		core.Show{When: func() bool { return item().WebhookURL != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 6, Right: 12}}, Children: []core.Node{
				phone.Label(func() string {
					if c := item(); c.WebhookKeyHint != "" {
						return c.WebhookURL + " · " + c.WebhookKeyHint
					}
					return item().WebhookURL
				}, phone.TypeMono, colors.Muted, 2),
				phone.Buttons(
					phone.Button{TestID: "bot-connector-copy-url-" + id, Grow: true, Text: func() string { return locales.BotsCopyUrl(cx) }, OnPress: func() { cx.SetClipboard(item().WebhookURL) }},
					phone.Button{TestID: "bot-connector-rotate-" + id, Grow: true, Text: func() string { return locales.BotsConnectorRotateKey(cx) }, Disabled: offline, OnPress: func() { c := item(); app.Bots.RotateConnectorKey(c.BotID, c.ID) }},
				),
			}}
		}},
	}}, phone.Hairline(cx, phone.Inset)}
}
