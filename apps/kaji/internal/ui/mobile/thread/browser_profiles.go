package thread

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// phoneRow opens the profiles on a phone, from the browser's menu.
func profileRow(p *workspace.BrowserProfiles, cx *core.Scope, menu *core.Signal[bool]) core.Node {
	return core.Show{When: p.Possible(cx), Then: func(cx *core.Scope) core.Node {
		return closing(menu, phone.ActionRow{TestID: "browser-profile", Icon: lucide.CircleUserRound, Text: reviewdata.Saying(cx, locales.BrowserProfile), Value: p.CurrentName, Push: true, OnPress: func() { p.MenuOpen.Set(true) }})
	}}
}

// phoneSheets are the menu and its questions on a phone.
func profileSheets(p *workspace.BrowserProfiles, cx *core.Scope) core.Node {
	row := func(id string, icon phone.Icon, text func(*core.Scope) string, step workspace.ProfileStep) core.Node {
		return closing(p.MenuOpen, phone.ActionRow{TestID: id, Icon: icon, Text: reviewdata.Saying(cx, text), OnPress: func() { p.Ask(cx, step) }})
	}
	own := func(node core.Node) core.Node {
		return core.Show{When: func() bool { return p.Current() != "" }, Then: func(*core.Scope) core.Node { return node }}
	}
	question := func(id string, step workspace.ProfileStep, title, text, action func() string, run func()) core.Node {
		return phone.Sheet{TestID: id, Open: p.Is(step), OnClose: p.End, Title: title, Children: []core.Node{phone.Pad(12,
			phone.Label(text, phone.TypeBody, phone.ColorsOf(cx).Muted, 0),
			phone.DangerAction(cx, id+"-run", action, nil, run),
		)}}
	}
	return core.Group{
		phone.Sheet{TestID: "browser-profiles", Open: p.MenuOpen.Get, OnClose: func() { p.MenuOpen.Set(false) }, Title: reviewdata.Saying(cx, locales.BrowserProfile), Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
			return core.Group{
				phone.Actions(cx,
					closing(p.MenuOpen, phone.ActionRow{TestID: "browser-profile-default", Text: reviewdata.Saying(cx, locales.BrowserProfileDefault), Checked: func() bool { return p.Current() == "" }, OnPress: func() { p.Use(cx, "") }}),
					core.Each(p.App.Browser.Profiles, func(b state.BrowserProfile) string { return b.ID }, func(cx *core.Scope, item func() state.BrowserProfile, _ func() int) core.Node {
						id := core.Untracked(cx, item).ID
						return closing(p.MenuOpen, phone.ActionRow{TestID: "browser-profile-" + id, Text: func() string { return item().Name }, Checked: func() bool { return p.Current() == id }, OnPress: func() { p.Use(cx, id) }})
					}),
					row("browser-profile-new", lucide.Plus, locales.BrowserProfileNew, workspace.ProfileNew),
					own(row("browser-profile-rename", lucide.Pencil, locales.BrowserProfileRename, workspace.ProfileRename)),
					row("browser-profile-sign-out", lucide.LogOut, locales.BrowserProfileSignOut, workspace.ProfileSignOut),
					own(row("browser-profile-delete", lucide.Trash, locales.BrowserProfileDelete, workspace.ProfileDelete)),
				),
			}
		})}},
		phone.Sheet{TestID: "browser-profile-name", Open: p.Is(workspace.ProfileNew, workspace.ProfileRename), OnClose: p.End, Title: func() string { return p.NameTitle(cx) }, Children: []core.Node{phone.Pad(10,
			phone.Field{TestID: "browser-profile-name-input", Value: p.Name.Get, OnChange: p.Name.Set, Placeholder: reviewdata.Saying(cx, locales.BrowserProfileName), OnSubmit: func() { p.SaveName(cx) }},
			phone.Label(reviewdata.Saying(cx, locales.BrowserProfileAbout), phone.TypeBody, phone.ColorsOf(cx).Muted, 0),
			phone.Button{TestID: "browser-profile-name-submit", Kind: phone.Primary, Text: func() string { return p.NameAction(cx) }, Disabled: func() bool { return !p.NameFits() }, OnPress: func() { p.SaveName(cx) }},
		)}},
		question("browser-profile-sign-out-confirm", workspace.ProfileSignOut, p.SignOutTitle(cx), reviewdata.Saying(cx, locales.BrowserProfileSignOutText), reviewdata.Saying(cx, locales.BrowserProfileSignOutRun), p.SignOut),
		question("browser-profile-delete-confirm", workspace.ProfileDelete, p.DeleteTitle(cx), reviewdata.Saying(cx, locales.BrowserProfileDeleteText), reviewdata.Saying(cx, locales.ActionDelete), p.Remove),
	}
}
