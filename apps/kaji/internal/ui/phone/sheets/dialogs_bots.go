package sheets

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewBotForm is what the new bot dialog and its phone sheet share.
type NewBotForm struct {
	Name, Handle, Purpose, Provider, Permission, Category, ImportDir, ImportReply *core.Signal[string]

	Templates              func() []protocol.BotTemplate
	Providers, Permissions func() []ui.Option[string]
	Use                    func(protocol.BotTemplate)
	Create, Scan, Apply    func()
}

// NewBotSheet is newBotDialog on a phone. A template is taken by its row, as there is nothing more to say about it.
func NewBotSheet(cx *core.Scope, app *state.AppState, f NewBotForm) core.Node {
	bots := app.Bots
	offline := func() bool { return !phone.Online(app) }
	tabs := func() []ui.Option[string] {
		return []ui.Option[string]{
			{Value: "templates", Label: locales.BotsModalTabTemplates(cx), TestID: "new-bot-tab-templates"},
			{Value: "scratch", Label: locales.BotsModalTabScratch(cx), TestID: "new-bot-tab-scratch"},
			{Value: "import", Label: locales.BotsModalTabImport(cx), TestID: "new-bot-tab-import"},
		}
	}
	tab := func(id string, build func(cx *core.Scope) core.Node) core.Node {
		return core.Show{When: func() bool { return bots.NewBotTab.Get() == id }, Then: build}
	}
	return phone.Sheet{TestID: "new-bot-dialog", Open: bots.NewBotOpen.Get, OnClose: func() { bots.NewBotOpen.Set(false) }, Title: func() string { return locales.BotsNewBot(cx) }, Children: []core.Node{
		sheetPart(phone.TabStrip(cx, "new-bot-tabs", tabs, bots.NewBotTab.Get, bots.NewBotTab.Set)),
		core.Show{When: func() bool { return len(app.Providers.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return sheetPick{TestID: "new-bot-provider", Icon: lucide.Bot, Text: func() string { return locales.ComposerProvider(cx) }, Options: f.Providers, Value: f.Provider.Get, OnChange: f.Provider.Set}
		}},
		tab("templates", func(cx *core.Scope) core.Node { return botTemplates(cx, app, f) }),
		tab("scratch", func(cx *core.Scope) core.Node {
			return core.Group{
				phone.Hairline(cx, phone.LabelEdge),
				sheetPick{TestID: "new-bot-permission", Icon: lucide.ShieldCheck, Text: func() string { return locales.BotsPermissionMode(cx) }, Options: f.Permissions, Value: f.Permission.Get, OnChange: f.Permission.Set},
				sheetPart(
					phone.Field{TestID: "new-bot-name", Value: f.Name.Get, OnChange: f.Name.Set, Placeholder: func() string { return locales.BotsFieldName(cx) }},
					phone.Field{TestID: "new-bot-handle", Exact: true, Value: f.Handle.Get, OnChange: f.Handle.Set, Placeholder: func() string { return locales.BotsFieldHandle(cx) + " · " + locales.BotsHandlePlaceholder(cx) }},
					phone.Field{TestID: "new-bot-purpose", Multiline: true, Value: f.Purpose.Get, OnChange: f.Purpose.Set, Placeholder: func() string { return locales.BotsFieldPurpose(cx) }},
				),
				sheetEnd(phone.Button{TestID: "new-bot-create-submit", Kind: phone.Primary, Text: func() string { return locales.ActionCreate(cx) }, Busy: bots.Busy.Get, Disabled: func() bool { return strings.TrimSpace(f.Name.Get()) == "" || offline() }, OnPress: f.Create}),
			}
		}),
		tab("import", func(cx *core.Scope) core.Node {
			planned := func() bool { return bots.ImportPlan.Get() != nil }
			// A plan is about the folder and the reply it was made from, so a change of either asks for a new one.
			set := func(value *core.Signal[string]) func(string) {
				return func(v string) {
					value.Set(v)
					bots.ImportPlan.Set(nil)
				}
			}
			return core.Group{
				sheetPart(
					phone.Field{TestID: "bot-import-dir", Exact: true, Value: f.ImportDir.Get, OnChange: set(f.ImportDir), Placeholder: func() string { return locales.BotsFieldFolder(cx) }},
					phone.Field{TestID: "bot-import-reply", Multiline: true, Value: f.ImportReply.Get, OnChange: set(f.ImportReply), Placeholder: func() string { return locales.BotsImportReplyPlaceholder(cx) }},
				),
				core.Show{When: planned, Then: func(cx *core.Scope) core.Node { return botImportPlan(cx, app, f.Apply) }, Else: func(cx *core.Scope) core.Node {
					return sheetEnd(phone.Button{TestID: "bot-import-scan-btn", Kind: phone.Primary, Text: func() string { return locales.BotsImportScan(cx) }, Busy: bots.Busy.Get, OnPress: f.Scan, Disabled: func() bool {
						return strings.TrimSpace(f.ImportDir.Get()) == "" || offline()
					}})
				}},
			}
		}),
	}}
}

// botTemplates lists the templates of the chosen kind.
func botTemplates(cx *core.Scope, app *state.AppState, f NewBotForm) core.Node {
	kinds := func() []phone.Chip {
		return []phone.Chip{
			{ID: "all", Text: locales.BotsTemplateCatAll(cx)}, {ID: "coding", Text: locales.BotsTemplateCatCoding(cx)}, {ID: "releases", Text: locales.BotsTemplateCatReleases(cx)},
			{ID: "support", Text: locales.BotsTemplateCatSupport(cx)}, {ID: "planning", Text: locales.BotsTemplateCatPlanning(cx)}, {ID: "ops", Text: locales.BotsTemplateCatOps(cx)},
		}
	}
	off := func() bool { return app.Bots.Busy.Get() || !phone.Online(app) }
	return core.Group{
		phone.Chips(cx, "bot-template-cat", kinds, f.Category.Get, f.Category.Set),
		core.Each(f.Templates, func(t protocol.BotTemplate) string { return t.ID }, func(cx *core.Scope, t func() protocol.BotTemplate, _ func() int) core.Node {
			id := core.Untracked(cx, t).ID
			name := func() string { n, _, _ := formdata.LocalizedTemplateText(cx, t()); return n }
			line := func() string { _, l, _ := formdata.LocalizedTemplateText(cx, t()); return l }
			row := choiceRow(cx, "bot-template-use-"+id, nil, name, line, phone.TypeMeta, nil, func() { f.Use(core.Untracked(cx, t)) })
			row.Disabled = off
			row.StyleFunc = func() core.Style {
				if off() {
					return core.Style{Opacity: core.Alpha(.4)}
				}
				return phone.Pressed(cx)()
			}
			return core.View{TestID: "bot-template-card-" + id, Children: []core.Node{row, phone.Hairline(cx, phone.Inset)}}
		}),
	}
}

// botImportPlan is what an import brings over and leaves behind, and starts it.
func botImportPlan(cx *core.Scope, app *state.AppState, apply func()) core.Node {
	plan := func() protocol.BotImportPlan {
		if p := app.Bots.ImportPlan.Get(); p != nil {
			return *p
		}
		return protocol.BotImportPlan{}
	}
	count := func(label func() string, n func() int) core.Node {
		return core.Group{phone.OrderFact(cx, "", label, func() string { return fmt.Sprint(n()) }), phone.Hairline(cx, phone.Inset)}
	}
	return core.Group{
		core.View{TestID: "bot-import-preview", Children: []core.Node{
			phone.OrderFact(cx, "", func() string { return plan().SuggestedName }, func() string { return "@" + plan().SuggestedHandle }), phone.Hairline(cx, phone.Inset),
			count(func() string { return locales.BotsImportComesOver(cx) }, func() int { return len(plan().ComesOver) }),
			count(func() string { return locales.BotsImportStaysBehind(cx) }, func() int { return len(plan().StaysBehind) }),
			count(func() string { return locales.BotsImportSkippedSecrets(cx) }, func() int { return plan().SkippedSecrets }),
			count(func() string { return locales.BotsImportRedactedLines(cx) }, func() int { return plan().RedactedLines }),
		}},
		sheetEnd(phone.Button{TestID: "bot-import-apply-btn", Kind: phone.Primary, Text: func() string { return locales.BotsImportApply(cx) }, Busy: app.Bots.Busy.Get, Disabled: func() bool { return !phone.Online(app) }, OnPress: apply}),
	}
}

// NewBotGroupForm is what the new bot group dialog and its phone sheet share.
type NewBotGroupForm struct {
	Name, Purpose, Routing, Lead *core.Signal[string]
	Members                      func() []string
	Toggle                       func(botID string)
	Routings, LeadOptions        func() []ui.Option[string]
	Leads                        func() bool
	Create                       func()
}

// NewBotGroupSheet is newBotGroupDialog on a phone.
func NewBotGroupSheet(cx *core.Scope, app *state.AppState, f NewBotGroupForm) core.Node {
	bots, colors := app.Bots, phone.ColorsOf(cx)
	return phone.Sheet{TestID: "new-bot-group-dialog", Open: bots.NewBotGroupOpen.Get, OnClose: func() { bots.NewBotGroupOpen.Set(false) }, Title: func() string { return locales.BotsNewGroup(cx) }, Children: []core.Node{
		sheetPart(
			phone.Field{TestID: "new-bot-group-name", Value: f.Name.Get, OnChange: f.Name.Set, Placeholder: func() string { return locales.BotsFieldName(cx) }},
			phone.Field{TestID: "new-bot-group-desc", Multiline: true, Value: f.Purpose.Get, OnChange: f.Purpose.Set, Placeholder: func() string { return locales.BotsFieldPurpose(cx) }},
		),
		phone.SectionHeader(cx, func() string { return locales.BotsGroupMembers(cx) }, func() string {
			if n := len(f.Members()); n > 0 {
				return fmt.Sprint(n)
			}
			return ""
		}),
		core.Show{When: func() bool { return len(bots.Bots.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return sheetPart(phone.Label(func() string { return locales.BotsNoBotsYet(cx) }, phone.TypeBody, colors.Muted, 0))
		}},
		core.Each(bots.Bots.Get, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, b func() protocol.Bot, _ func() int) core.Node {
			bot := core.Untracked(cx, b)
			face := phone.FaceAvatar{Size: phone.AvatarQueue, Face: func() string { return phone.BotFace(app, b()) }}
			return core.Group{
				checkRow(cx, "bot-group-member-"+bot.Handle, face, func() string { return b().Name }, func() string { return b().Purpose }, phone.TypeMeta, func() bool { return slices.Contains(f.Members(), bot.ID) }, func(bool) { f.Toggle(bot.ID) }),
				phone.Hairline(cx, phone.LabelEdge),
			}
		}),
		sheetPick{TestID: "new-bot-group-routing", Icon: lucide.MessagesSquare, Text: func() string { return locales.BotsGroupRoutingLabel(cx) }, Options: f.Routings, Value: f.Routing.Get, OnChange: f.Routing.Set},
		core.Show{When: f.Leads, Then: func(cx *core.Scope) core.Node {
			return core.Group{phone.Hairline(cx, phone.LabelEdge), sheetPick{TestID: "new-bot-group-lead", Icon: lucide.Crown, Text: func() string { return locales.BotsGroupLeadLabel(cx) }, Options: f.LeadOptions, Value: f.Lead.Get, OnChange: f.Lead.Set}}
		}},
		sheetEnd(phone.Button{TestID: "new-bot-group-submit", Kind: phone.Primary, Text: func() string { return locales.ActionCreate(cx) }, Disabled: func() bool { return strings.TrimSpace(f.Name.Get()) == "" || !phone.Online(app) }, OnPress: f.Create}),
	}}
}
