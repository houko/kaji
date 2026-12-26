package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// profileStep is what the user is asked about a browser profile.
type profileStep int

const (
	profileNone profileStep = iota
	profileNew
	profileRename
	profileSignOut
	profileDelete
)

// browserProfiles chooses the sign-ins of the shown tab, and makes, renames, signs out and deletes profiles.
type browserProfiles struct {
	app       *state.AppState
	activeTab func() (state.BrowserTab, bool)
	menuOpen  *core.Signal[bool]
	step      *core.Signal[profileStep]
	// about is the profile the step is about and aboutName its name, which the dialog still shows while it goes.
	about, aboutName, name *core.Signal[string]
}

func newBrowserProfiles(cx *core.Scope, b *browserModel) *browserProfiles {
	return &browserProfiles{app: b.app, activeTab: b.activeTab, menuOpen: core.NewSignal(cx, false), step: core.NewSignal(cx, profileNone), about: core.NewSignal(cx, ""), aboutName: core.NewSignal(cx, ""), name: core.NewSignal(cx, "")}
}

// possible reports whether the web view of this device keeps profiles apart.
func (p *browserProfiles) possible(cx *core.Scope) func() bool {
	return func() bool { return cx.Env().HasWebView() && cx.Env().HasIsolatedWebDataStore() }
}

// current is the profile of the shown tab (tracked).
func (p *browserProfiles) current() string {
	t, _ := p.activeTab()
	return t.Profile
}

func (p *browserProfiles) currentName() string { return p.app.Browser.ProfileName(p.current()) }

func (p *browserProfiles) use(cx *core.Scope, profile string) {
	p.app.Browser.UseProfile(core.Untracked(cx, func() string { t, _ := p.activeTab(); return t.ID }), profile)
}

// ask opens the dialog of step for the profile of the shown tab.
func (p *browserProfiles) ask(cx *core.Scope, step profileStep) {
	about, name := "", ""
	if step != profileNew {
		about = core.Untracked(cx, p.current)
	}
	if step == profileRename {
		name = core.Untracked(cx, p.currentName)
	}
	p.about.Set(about)
	p.aboutName.Set(core.Untracked(cx, p.currentName))
	p.name.Set(name)
	p.step.Set(step)
}

func (p *browserProfiles) end() { p.step.Set(profileNone) }

func (p *browserProfiles) is(steps ...profileStep) func() bool {
	return func() bool {
		for _, s := range steps {
			if p.step.Get() == s {
				return true
			}
		}
		return false
	}
}

func (p *browserProfiles) nameFits() bool {
	return p.app.Browser.ProfileNameFits(p.about.Get(), p.name.Get())
}

// saveName makes the profile, which the shown tab then uses, or renames it.
func (p *browserProfiles) saveName(cx *core.Scope) {
	if !core.Untracked(cx, p.nameFits) {
		return
	}
	if about := p.about.GetUntracked(); about != "" {
		p.app.Browser.RenameProfile(about, p.name.GetUntracked())
	} else {
		p.use(cx, p.app.Browser.AddProfile(p.name.GetUntracked()))
	}
	p.end()
}

func (p *browserProfiles) signOut() {
	p.end()
	p.app.Browser.SignOut(p.about.GetUntracked())
}

func (p *browserProfiles) remove() {
	p.end()
	p.app.Browser.DeleteProfile(p.about.GetUntracked())
}

func (p *browserProfiles) nameTitle(cx *core.Scope) string {
	if p.about.Get() != "" {
		return locales.BrowserProfileRename(cx)
	}
	return locales.BrowserProfileNew(cx)
}

func (p *browserProfiles) nameAction(cx *core.Scope) string {
	if p.about.Get() != "" {
		return locales.ActionRename(cx)
	}
	return locales.ActionCreate(cx)
}

// menu chooses the profile of the shown tab. Its button stands beside the address, where the tabs name their profiles, or named on the start page, which has no tabs.
func (p *browserProfiles) menu(cx *core.Scope, named bool) core.Node {
	colors := ui.ColorsOf(cx)
	trigger := ui.Button{Icon: lucide.CircleUserRound, Variant: ui.ButtonGhost, Size: ui.SizeSmall, Side: 26, Tint: func() core.Color {
		if p.current() != "" {
			return colors.Accent()
		}
		return colors.Muted()
	}}
	if named {
		trigger = ui.Button{Icon: lucide.CircleUserRound, Variant: ui.ButtonOutline, Style: core.Style{MaxWidth: core.Pt(180)}, TextFunc: p.currentName}
	}
	return core.Show{When: p.possible(cx), Then: func(cx *core.Scope) core.Node {
		choose := func(act func()) func() { return func() { p.menuOpen.Set(false); act() } }
		return motion.Menu{
			TestID:       "browser-profile",
			Open:         p.menuOpen.Get,
			OnOpenChange: func(o bool, _ base.Reason) { p.menuOpen.Set(o) },
			LabelFunc:    func() string { return locales.BrowserProfileOf(cx, p.currentName()) },
			Trigger:      trigger,
			Children: []core.Node{
				motion.MenuItem{TestID: "browser-profile-default", TextFunc: func() string { return locales.BrowserProfileDefault(cx) }, Checked: func() bool { return p.current() == "" }, OnSelect: choose(func() { p.use(cx, "") })},
				core.Each(p.app.Browser.Profiles, func(b state.BrowserProfile) string { return b.ID }, func(cx *core.Scope, item func() state.BrowserProfile, _ func() int) core.Node {
					id := core.Untracked(cx, item).ID
					return motion.MenuItem{TestID: "browser-profile-" + id, TextFunc: func() string { return item().Name }, Checked: func() bool { return p.current() == id }, OnSelect: choose(func() { p.use(cx, id) })}
				}),
				ui.MenuSeparator{},
				motion.MenuItem{TestID: "browser-profile-new", Icon: lucide.Plus, TextFunc: func() string { return locales.BrowserProfileNew(cx) + "…" }, OnSelect: choose(func() { p.ask(cx, profileNew) })},
				core.Show{When: func() bool { return p.current() != "" }, Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{TestID: "browser-profile-rename", Icon: lucide.Pencil, TextFunc: func() string { return locales.BrowserProfileRename(cx) + "…" }, OnSelect: choose(func() { p.ask(cx, profileRename) })}
				}},
				motion.MenuItem{TestID: "browser-profile-sign-out", Icon: lucide.LogOut, TextFunc: func() string { return locales.BrowserProfileSignOut(cx) + "…" }, OnSelect: choose(func() { p.ask(cx, profileSignOut) })},
				core.Show{When: func() bool { return p.current() != "" }, Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{TestID: "browser-profile-delete", Icon: lucide.Trash2, Variant: ui.MenuItemDanger, TextFunc: func() string { return locales.BrowserProfileDelete(cx) + "…" }, OnSelect: choose(func() { p.ask(cx, profileDelete) })}
				}},
			},
		}
	}}
}

// dialogs are the questions of the menu.
func (p *browserProfiles) dialogs(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	closed := func(open bool, _ base.Reason) {
		if !open {
			p.end()
		}
	}
	confirm := func(id string, step profileStep, title, text, action func() string, run func()) core.Node {
		return motion.AlertDialog{TestID: id, Open: p.is(step), OnOpenChange: closed, TitleFunc: title, DescriptionFunc: text, Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: p.end},
			{TestID: id + "-run", TextFunc: action, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: run},
		}}
	}
	return core.Group{
		motion.Dialog{
			TestID: "browser-profile-name", Open: p.is(profileNew, profileRename), OnOpenChange: closed, OnConfirm: func() { p.saveName(cx) },
			TitleFunc: func() string { return p.nameTitle(cx) },
			Children: []core.Node{core.View{Style: core.Style{Gap: 12, Width: core.Pt(360), MaxWidth: core.Pct(100)}, Children: []core.Node{
				motion.Input{TestID: "browser-profile-name-input", Value: p.name.Get, OnChange: p.name.Set, OnSubmit: func(string) { p.saveName(cx) }, AutoFocus: true, LabelFunc: func() string { return locales.BrowserProfileName(cx) }, PlaceholderFunc: func() string { return locales.BrowserProfileName(cx) }},
				theme.Textf(func() string { return locales.BrowserProfileAbout(cx) }, 12.5, ui.Regular, colors.Muted),
			}}},
			Footer: []core.Node{
				motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonSecondary, OnPress: p.end},
				motion.Action{TestID: "browser-profile-name-submit", TextFunc: func() string { return p.nameAction(cx) }, Variant: ui.ButtonPrimary, Disabled: func() bool { return !p.nameFits() }, OnPress: func() { p.saveName(cx) }},
			},
		},
		confirm("browser-profile-sign-out-confirm", profileSignOut, p.signOutTitle(cx), saying(cx, locales.BrowserProfileSignOutText), saying(cx, locales.BrowserProfileSignOutRun), p.signOut),
		confirm("browser-profile-delete-confirm", profileDelete, p.deleteTitle(cx), saying(cx, locales.BrowserProfileDeleteText), saying(cx, locales.ActionDelete), p.remove),
	}
}

func (p *browserProfiles) signOutTitle(cx *core.Scope) func() string {
	return func() string { return locales.BrowserProfileSignOutTitle(cx, p.aboutName.Get()) }
}

func (p *browserProfiles) deleteTitle(cx *core.Scope) func() string {
	return func() string { return locales.BrowserProfileDeleteTitle(cx, p.aboutName.Get()) }
}

// phoneRow opens the profiles on a phone, from the browser's menu.
func (p *browserProfiles) phoneRow(cx *core.Scope, menu *core.Signal[bool]) core.Node {
	return core.Show{When: p.possible(cx), Then: func(cx *core.Scope) core.Node {
		return closing(menu, phone.ActionRow{TestID: "browser-profile", Icon: lucide.CircleUserRound, Text: saying(cx, locales.BrowserProfile), Value: p.currentName, Push: true, OnPress: func() { p.menuOpen.Set(true) }})
	}}
}

// phoneSheets are the menu and its questions on a phone.
func (p *browserProfiles) phoneSheets(cx *core.Scope) core.Node {
	row := func(id string, icon phone.Icon, text func(*core.Scope) string, step profileStep) core.Node {
		return closing(p.menuOpen, phone.ActionRow{TestID: id, Icon: icon, Text: saying(cx, text), OnPress: func() { p.ask(cx, step) }})
	}
	own := func(node core.Node) core.Node {
		return core.Show{When: func() bool { return p.current() != "" }, Then: func(*core.Scope) core.Node { return node }}
	}
	question := func(id string, step profileStep, title, text, action func() string, run func()) core.Node {
		return phone.Sheet{TestID: id, Open: p.is(step), OnClose: p.end, Title: title, Children: []core.Node{phone.Pad(12,
			phone.Label(text, phone.TypeBody, phone.ColorsOf(cx).Muted, 0),
			phone.DangerAction(cx, id+"-run", action, nil, run),
		)}}
	}
	return core.Group{
		phone.Sheet{TestID: "browser-profiles", Open: p.menuOpen.Get, OnClose: func() { p.menuOpen.Set(false) }, Title: saying(cx, locales.BrowserProfile), Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
			return core.Group{
				phone.Actions(cx,
					closing(p.menuOpen, phone.ActionRow{TestID: "browser-profile-default", Text: saying(cx, locales.BrowserProfileDefault), Checked: func() bool { return p.current() == "" }, OnPress: func() { p.use(cx, "") }}),
					core.Each(p.app.Browser.Profiles, func(b state.BrowserProfile) string { return b.ID }, func(cx *core.Scope, item func() state.BrowserProfile, _ func() int) core.Node {
						id := core.Untracked(cx, item).ID
						return closing(p.menuOpen, phone.ActionRow{TestID: "browser-profile-" + id, Text: func() string { return item().Name }, Checked: func() bool { return p.current() == id }, OnPress: func() { p.use(cx, id) }})
					}),
					row("browser-profile-new", lucide.Plus, locales.BrowserProfileNew, profileNew),
					own(row("browser-profile-rename", lucide.Pencil, locales.BrowserProfileRename, profileRename)),
					row("browser-profile-sign-out", lucide.LogOut, locales.BrowserProfileSignOut, profileSignOut),
					own(row("browser-profile-delete", lucide.Trash2, locales.BrowserProfileDelete, profileDelete)),
				),
			}
		})}},
		phone.Sheet{TestID: "browser-profile-name", Open: p.is(profileNew, profileRename), OnClose: p.end, Title: func() string { return p.nameTitle(cx) }, Children: []core.Node{phone.Pad(10,
			phone.Field{TestID: "browser-profile-name-input", Value: p.name.Get, OnChange: p.name.Set, Placeholder: saying(cx, locales.BrowserProfileName), OnSubmit: func() { p.saveName(cx) }},
			phone.Label(saying(cx, locales.BrowserProfileAbout), phone.TypeBody, phone.ColorsOf(cx).Muted, 0),
			phone.Button{TestID: "browser-profile-name-submit", Kind: phone.Primary, Text: func() string { return p.nameAction(cx) }, Disabled: func() bool { return !p.nameFits() }, OnPress: func() { p.saveName(cx) }},
		)}},
		question("browser-profile-sign-out-confirm", profileSignOut, p.signOutTitle(cx), saying(cx, locales.BrowserProfileSignOutText), saying(cx, locales.BrowserProfileSignOutRun), p.signOut),
		question("browser-profile-delete-confirm", profileDelete, p.deleteTitle(cx), saying(cx, locales.BrowserProfileDeleteText), saying(cx, locales.ActionDelete), p.remove),
	}
}
