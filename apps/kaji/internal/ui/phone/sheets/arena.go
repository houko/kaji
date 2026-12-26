package sheets

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ArenaForm is what the arena launcher and its phone sheet share.
type ArenaForm struct {
	Base, Prompt, Check *core.Signal[string]
	Checks              func() bool
	Slots               func() []formdata.ArenaSlotDraft
	Workspaces          func() []protocol.Workspace
	Providers           func() []protocol.ProviderSnapshotEntry
	SetProvider         func(slotID string, p protocol.ProviderSnapshotEntry)
	Add, Launch         func()
	Remove              func(slotID string)
}

// ArenaSheet is arenaLauncherDialog on a phone.
func ArenaSheet(cx *core.Scope, app *state.AppState, f ArenaForm) core.Node {
	bases := func() []ui.Option[string] {
		var out []ui.Option[string]
		for _, w := range f.Workspaces() {
			out = append(out, ui.Option[string]{Value: w.ID, Label: w.Title, TestID: "arena-base-" + w.ID})
		}
		return out
	}
	providers := func() []ui.Option[string] {
		// The list is read untracked in the dialog, where a press asks for it.
		app.Providers.Get()
		var out []ui.Option[string]
		for _, p := range f.Providers() {
			label := p.Label
			if label == "" {
				label = p.Provider
			}
			out = append(out, ui.Option[string]{Value: p.Provider, Label: label, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 20}})
		}
		return out
	}
	return phone.Sheet{TestID: "arena-launcher-dialog", Open: app.ArenaLauncherOpen.Get, OnClose: func() { app.ArenaLauncherOpen.Set(false) }, Title: func() string { return locales.ArenaTitle(cx) }, Children: []core.Node{
		sheetPart(phone.Field{TestID: "arena-prompt-input", Multiline: true, Value: f.Prompt.Get, OnChange: f.Prompt.Set, Placeholder: func() string { return locales.ArenaPromptPlaceholder(cx) }}),
		core.Show{When: f.Checks, Then: func(cx *core.Scope) core.Node {
			return sheetPart(phone.Field{TestID: "arena-check-input", Exact: true, Value: f.Check.Get, OnChange: f.Check.Set, Placeholder: func() string { return locales.ArenaCheckPlaceholder(cx) }})
		}},
		sheetPick{TestID: "arena-base", Icon: lucide.FolderGit2, Text: func() string { return locales.ShareWorkspace(cx) }, Options: bases, Value: f.Base.Get, OnChange: f.Base.Set},
		phone.Hairline(cx, phone.LabelEdge),
		core.Each(f.Slots, func(s formdata.ArenaSlotDraft) string { return s.ID }, func(cx *core.Scope, s func() formdata.ArenaSlotDraft, _ func() int) core.Node {
			id := core.Untracked(cx, s).ID
			mark := core.Dynamic(func(*core.Scope) core.Node {
				return theme.ProviderMark{Provider: s().Provider, Extends: app.ProviderExtends(s().Provider), Size: 20}
			})
			return core.Group{
				core.View{TestID: "arena-slot-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 4}}, Children: []core.Node{
					core.View{Style: phone.Grow, Children: []core.Node{
						sheetPick{TestID: "arena-slot-provider-" + id, Leading: mark, Text: func() string { return s().Label }, Options: providers, Value: func() string { return s().Provider }, OnChange: func(provider string) {
							for _, p := range f.Providers() {
								if p.Provider == provider {
									f.SetProvider(id, p)
								}
							}
						}},
					}},
					phone.IconButton{TestID: "arena-slot-remove-" + id, Icon: lucide.X, Size: 20, Label: func() string { return locales.ArenaRemoveLane(cx) }, Disabled: func() bool { return len(f.Slots()) < 2 }, OnPress: func() { f.Remove(id) }},
				}},
				phone.Hairline(cx, phone.LabelEdge),
			}
		}),
		phone.ActionRow{TestID: "btn-arena-add-slot", Icon: lucide.Plus, Text: func() string { return locales.ArenaAddSlot(cx) }, Disabled: func() bool { return len(f.Slots()) >= 4 }, OnPress: f.Add},
		sheetEnd(phone.Button{TestID: "arena-launch-submit", Kind: phone.Primary, Text: func() string { return locales.ArenaLaunchBtn(cx) }, Disabled: func() bool {
			return strings.TrimSpace(f.Prompt.Get()) == "" || f.Base.Get() == "" || !phone.Online(app)
		}, OnPress: f.Launch}),
	}}
}
