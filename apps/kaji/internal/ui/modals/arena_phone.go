package modals

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// arenaForm is what the arena launcher and its phone sheet share.
type arenaForm struct {
	base, prompt *core.Signal[string]
	check        *core.Signal[string]
	checks       func() bool
	slots        func() []arenaSlotDraft
	workspaces   func() []protocol.Workspace
	providers    func() []protocol.ProviderSnapshotEntry
	setProvider  func(slotID string, p protocol.ProviderSnapshotEntry)
	add, launch  func()
	remove       func(slotID string)
}

// arenaSheet is arenaLauncherDialog on a phone.
func arenaSheet(cx *core.Scope, app *state.AppState, f arenaForm) core.Node {
	bases := func() []ui.Option[string] {
		var out []ui.Option[string]
		for _, w := range f.workspaces() {
			out = append(out, ui.Option[string]{Value: w.ID, Label: w.Title, TestID: "arena-base-" + w.ID})
		}
		return out
	}
	providers := func() []ui.Option[string] {
		// The list is read untracked in the dialog, where a press asks for it.
		app.Providers.Get()
		var out []ui.Option[string]
		for _, p := range f.providers() {
			label := p.Label
			if label == "" {
				label = p.Provider
			}
			out = append(out, ui.Option[string]{Value: p.Provider, Label: label, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 20}})
		}
		return out
	}
	return phone.Sheet{TestID: "arena-launcher-dialog", Open: app.ArenaLauncherOpen.Get, OnClose: func() { app.ArenaLauncherOpen.Set(false) }, Title: func() string { return locales.ArenaTitle(cx) }, Children: []core.Node{
		sheetPart(phone.Field{TestID: "arena-prompt-input", Multiline: true, Value: f.prompt.Get, OnChange: f.prompt.Set, Placeholder: func() string { return locales.ArenaPromptPlaceholder(cx) }}),
		core.Show{When: f.checks, Then: func(cx *core.Scope) core.Node {
			return sheetPart(phone.Field{TestID: "arena-check-input", Exact: true, Value: f.check.Get, OnChange: f.check.Set, Placeholder: func() string { return locales.ArenaCheckPlaceholder(cx) }})
		}},
		sheetPick{TestID: "arena-base", Icon: lucide.FolderGit2, Text: func() string { return locales.ShareWorkspace(cx) }, Options: bases, Value: f.base.Get, OnChange: f.base.Set},
		phone.Hairline(cx, phone.LabelEdge),
		core.Each(f.slots, func(s arenaSlotDraft) string { return s.ID }, func(cx *core.Scope, s func() arenaSlotDraft, _ func() int) core.Node {
			id := core.Untracked(cx, s).ID
			mark := core.Dynamic(func(*core.Scope) core.Node {
				return theme.ProviderMark{Provider: s().Provider, Extends: app.ProviderExtends(s().Provider), Size: 20}
			})
			return core.Group{
				core.View{TestID: "arena-slot-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 4}}, Children: []core.Node{
					core.View{Style: phone.Grow, Children: []core.Node{
						sheetPick{TestID: "arena-slot-provider-" + id, Leading: mark, Text: func() string { return s().Label }, Options: providers, Value: func() string { return s().Provider }, OnChange: func(provider string) {
							for _, p := range f.providers() {
								if p.Provider == provider {
									f.setProvider(id, p)
								}
							}
						}},
					}},
					phone.IconButton{TestID: "arena-slot-remove-" + id, Icon: lucide.X, Size: 20, Label: func() string { return locales.ArenaRemoveLane(cx) }, Disabled: func() bool { return len(f.slots()) < 2 }, OnPress: func() { f.remove(id) }},
				}},
				phone.Hairline(cx, phone.LabelEdge),
			}
		}),
		phone.ActionRow{TestID: "btn-arena-add-slot", Icon: lucide.Plus, Text: func() string { return locales.ArenaAddSlot(cx) }, Disabled: func() bool { return len(f.slots()) >= 4 }, OnPress: f.add},
		sheetEnd(phone.Button{TestID: "arena-launch-submit", Kind: phone.Primary, Text: func() string { return locales.ArenaLaunchBtn(cx) }, Disabled: func() bool {
			return strings.TrimSpace(f.prompt.Get()) == "" || f.base.Get() == "" || !phone.Online(app)
		}, OnPress: f.launch}),
	}}
}
