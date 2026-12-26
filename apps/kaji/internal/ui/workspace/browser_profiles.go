package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// ProfileStep is what the user is asked about a browser profile.
type ProfileStep int

const (
	profileNone ProfileStep = iota
	ProfileNew
	ProfileRename
	ProfileSignOut
	ProfileDelete
)

// BrowserProfiles chooses the sign-ins of the shown tab, and makes, renames, signs out and deletes profiles.
type BrowserProfiles struct {
	App       *state.AppState
	activeTab func() (state.BrowserTab, bool)
	MenuOpen  *core.Signal[bool]
	step      *core.Signal[ProfileStep]
	// about is the profile the step is about and aboutName its name, which the dialog still shows while it goes.
	about, aboutName, Name *core.Signal[string]
}

func NewBrowserProfiles(cx *core.Scope, b *BrowserModel) *BrowserProfiles {
	return &BrowserProfiles{App: b.App, activeTab: b.ActiveTab, MenuOpen: core.NewSignal(cx, false), step: core.NewSignal(cx, profileNone), about: core.NewSignal(cx, ""), aboutName: core.NewSignal(cx, ""), Name: core.NewSignal(cx, "")}
}

// possible reports whether the web view of this device keeps profiles apart.
func (p *BrowserProfiles) Possible(cx *core.Scope) func() bool {
	return func() bool { return cx.Env().HasWebView() && cx.Env().HasIsolatedWebDataStore() }
}

// current is the profile of the shown tab (tracked).
func (p *BrowserProfiles) Current() string {
	t, _ := p.activeTab()
	return t.Profile
}

func (p *BrowserProfiles) CurrentName() string { return p.App.Browser.ProfileName(p.Current()) }

func (p *BrowserProfiles) Use(cx *core.Scope, profile string) {
	p.App.Browser.UseProfile(core.Untracked(cx, func() string { t, _ := p.activeTab(); return t.ID }), profile)
}

// ask opens the dialog of step for the profile of the shown tab.
func (p *BrowserProfiles) Ask(cx *core.Scope, step ProfileStep) {
	about, name := "", ""
	if step != ProfileNew {
		about = core.Untracked(cx, p.Current)
	}
	if step == ProfileRename {
		name = core.Untracked(cx, p.CurrentName)
	}
	p.about.Set(about)
	p.aboutName.Set(core.Untracked(cx, p.CurrentName))
	p.Name.Set(name)
	p.step.Set(step)
}

func (p *BrowserProfiles) End() { p.step.Set(profileNone) }

func (p *BrowserProfiles) Is(steps ...ProfileStep) func() bool {
	return func() bool {
		for _, s := range steps {
			if p.step.Get() == s {
				return true
			}
		}
		return false
	}
}

func (p *BrowserProfiles) NameFits() bool {
	return p.App.Browser.ProfileNameFits(p.about.Get(), p.Name.Get())
}

// saveName makes the profile, which the shown tab then uses, or renames it.
func (p *BrowserProfiles) SaveName(cx *core.Scope) {
	if !core.Untracked(cx, p.NameFits) {
		return
	}
	if about := p.about.GetUntracked(); about != "" {
		p.App.Browser.RenameProfile(about, p.Name.GetUntracked())
	} else {
		p.Use(cx, p.App.Browser.AddProfile(p.Name.GetUntracked()))
	}
	p.End()
}

func (p *BrowserProfiles) SignOut() {
	p.End()
	p.App.Browser.SignOut(p.about.GetUntracked())
}

func (p *BrowserProfiles) Remove() {
	p.End()
	p.App.Browser.DeleteProfile(p.about.GetUntracked())
}

func (p *BrowserProfiles) NameTitle(cx *core.Scope) string {
	if p.about.Get() != "" {
		return locales.BrowserProfileRename(cx)
	}
	return locales.BrowserProfileNew(cx)
}

func (p *BrowserProfiles) NameAction(cx *core.Scope) string {
	if p.about.Get() != "" {
		return locales.ActionRename(cx)
	}
	return locales.ActionCreate(cx)
}

// Menu chooses the profile of the shown tab. Its button stands beside the address, where the tabs name their profiles, or named on the start page, which has no tabs.
func (p *BrowserProfiles) Menu(cx *core.Scope, named bool) core.Node {
	colors := ui.ColorsOf(cx)
	trigger := ui.Button{Icon: lucide.CircleUserRound, Variant: ui.ButtonGhost, Size: ui.SizeSmall, Side: 26, Tint: func() core.Color {
		if p.Current() != "" {
			return colors.Accent()
		}
		return colors.Muted()
	}}
	if named {
		trigger = ui.Button{Icon: lucide.CircleUserRound, Variant: ui.ButtonOutline, Style: core.Style{MaxWidth: core.Pt(180)}, TextFunc: p.CurrentName}
	}
	return core.Show{When: p.Possible(cx), Then: func(cx *core.Scope) core.Node {
		choose := func(act func()) func() { return func() { p.MenuOpen.Set(false); act() } }
		return motion.Menu{
			TestID:       "browser-profile",
			Open:         p.MenuOpen.Get,
			OnOpenChange: func(o bool, _ base.Reason) { p.MenuOpen.Set(o) },
			LabelFunc:    func() string { return locales.BrowserProfileOf(cx, p.CurrentName()) },
			Trigger:      trigger,
			Children: []core.Node{
				motion.MenuItem{TestID: "browser-profile-default", TextFunc: func() string { return locales.BrowserProfileDefault(cx) }, Checked: func() bool { return p.Current() == "" }, OnSelect: choose(func() { p.Use(cx, "") })},
				core.Each(p.App.Browser.Profiles, func(b state.BrowserProfile) string { return b.ID }, func(cx *core.Scope, item func() state.BrowserProfile, _ func() int) core.Node {
					id := core.Untracked(cx, item).ID
					return motion.MenuItem{TestID: "browser-profile-" + id, TextFunc: func() string { return item().Name }, Checked: func() bool { return p.Current() == id }, OnSelect: choose(func() { p.Use(cx, id) })}
				}),
				ui.MenuSeparator{},
				motion.MenuItem{TestID: "browser-profile-new", Icon: lucide.Plus, TextFunc: func() string { return locales.BrowserProfileNew(cx) + "…" }, OnSelect: choose(func() { p.Ask(cx, ProfileNew) })},
				core.Show{When: func() bool { return p.Current() != "" }, Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{TestID: "browser-profile-rename", Icon: lucide.Pencil, TextFunc: func() string { return locales.BrowserProfileRename(cx) + "…" }, OnSelect: choose(func() { p.Ask(cx, ProfileRename) })}
				}},
				motion.MenuItem{TestID: "browser-profile-sign-out", Icon: lucide.LogOut, TextFunc: func() string { return locales.BrowserProfileSignOut(cx) + "…" }, OnSelect: choose(func() { p.Ask(cx, ProfileSignOut) })},
				core.Show{When: func() bool { return p.Current() != "" }, Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{TestID: "browser-profile-delete", Icon: lucide.Trash, Variant: ui.MenuItemDanger, TextFunc: func() string { return locales.BrowserProfileDelete(cx) + "…" }, OnSelect: choose(func() { p.Ask(cx, ProfileDelete) })}
				}},
			},
		}
	}}
}

// Dialogs are the questions of the menu.
func (p *BrowserProfiles) Dialogs(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	closed := func(open bool, _ base.Reason) {
		if !open {
			p.End()
		}
	}
	confirm := func(id string, step ProfileStep, title, text, action func() string, run func()) core.Node {
		return motion.AlertDialog{TestID: id, Open: p.Is(step), OnOpenChange: closed, TitleFunc: title, DescriptionFunc: text, Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: p.End},
			{TestID: id + "-run", TextFunc: action, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: run},
		}}
	}
	return core.Group{
		motion.Dialog{
			TestID: "browser-profile-name", Open: p.Is(ProfileNew, ProfileRename), OnOpenChange: closed, OnConfirm: func() { p.SaveName(cx) },
			TitleFunc: func() string { return p.NameTitle(cx) },
			Children: []core.Node{core.View{Style: core.Style{Gap: 12, Width: core.Pt(360), MaxWidth: core.Pct(100)}, Children: []core.Node{
				motion.Input{TestID: "browser-profile-name-input", Value: p.Name.Get, OnChange: p.Name.Set, OnSubmit: func(string) { p.SaveName(cx) }, AutoFocus: true, LabelFunc: func() string { return locales.BrowserProfileName(cx) }, PlaceholderFunc: func() string { return locales.BrowserProfileName(cx) }},
				theme.Textf(func() string { return locales.BrowserProfileAbout(cx) }, 12.5, ui.Regular, colors.Muted),
			}}},
			Footer: []core.Node{
				motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonSecondary, OnPress: p.End},
				motion.Action{TestID: "browser-profile-name-submit", TextFunc: func() string { return p.NameAction(cx) }, Variant: ui.ButtonPrimary, Disabled: func() bool { return !p.NameFits() }, OnPress: func() { p.SaveName(cx) }},
			},
		},
		confirm("browser-profile-sign-out-confirm", ProfileSignOut, p.SignOutTitle(cx), reviewdata.Saying(cx, locales.BrowserProfileSignOutText), reviewdata.Saying(cx, locales.BrowserProfileSignOutRun), p.SignOut),
		confirm("browser-profile-delete-confirm", ProfileDelete, p.DeleteTitle(cx), reviewdata.Saying(cx, locales.BrowserProfileDeleteText), reviewdata.Saying(cx, locales.ActionDelete), p.Remove),
	}
}

func (p *BrowserProfiles) SignOutTitle(cx *core.Scope) func() string {
	return func() string { return locales.BrowserProfileSignOutTitle(cx, p.aboutName.Get()) }
}

func (p *BrowserProfiles) DeleteTitle(cx *core.Scope) func() string {
	return func() string { return locales.BrowserProfileDeleteTitle(cx, p.aboutName.Get()) }
}
