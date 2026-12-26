package sheets

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// OnboardingForm is what the wizard and its phone sheet share.
type OnboardingForm struct {
	Title, Failure, NextLabel  func() string
	Busy                       func() bool
	Next, Back, RunDemo, Close func()
}

// OnboardingSheet is onboardingDialog on a phone. A phone joins a computer that is set up already, so it only ever shows the tour Settings replays: the theme, the default agent, the project and what was chosen.
func OnboardingSheet(cx *core.Scope, app *state.AppState, f OnboardingForm) core.Node {
	sh := app.Shell
	step := whileOpen(cx, sh.OnboardingOpen.Get, sh.OnboardingStep.Get)
	position := whileOpen(cx, sh.OnboardingOpen.Get, sh.OnboardingPosition)
	page := func(n int, build func(cx *core.Scope) core.Node) core.Node {
		return core.Show{When: func() bool { return step() == n }, Then: build}
	}
	return phone.Sheet{TestID: "onboarding-dialog", Open: sh.OnboardingOpen.Get, OnClose: f.Close, Title: whileOpen(cx, sh.OnboardingOpen.Get, f.Title), Children: []core.Node{
		page(state.OnboardingAppearance, func(cx *core.Scope) core.Node {
			// With any look the picker lays its cards out as on the phone's settings page.
			motion.Look.Provide(cx, &motion.FormLook{})
			return sheetPart(shellkit.ThemePicker(cx, app))
		}),
		page(state.OnboardingProviders, func(cx *core.Scope) core.Node { return onboardingAgents(cx, app, f.Close) }),
		page(state.OnboardingProjects, func(cx *core.Scope) core.Node { return onboardingProject(cx, app) }),
		page(state.OnboardingPhone, func(cx *core.Scope) core.Node { return onboardingReview(cx, app, f) }),
		sheetError(cx, f.Failure),
		sheetEnd(
			phone.Button{TestID: "onboarding-next", Kind: phone.Primary, Text: whileOpen(cx, sh.OnboardingOpen.Get, f.NextLabel), Busy: f.Busy, OnPress: f.Next},
			core.Show{When: func() bool { return position() > 0 }, Then: func(cx *core.Scope) core.Node {
				return phone.Button{TestID: "onboarding-back", Kind: phone.Plain, Text: func() string { return locales.ShellBack(cx) }, Disabled: f.Busy, OnPress: f.Back}
			}},
		),
	}}
}

// onboardingAgents chooses the default agent among the ones that are ready. Settings installs the others and signs them in.
func onboardingAgents(cx *core.Scope, app *state.AppState, close func()) core.Node {
	ready := func(p protocol.ProviderSnapshotEntry) bool {
		return p.Enabled && p.Status == protocol.ProviderStatusReady
	}
	return core.View{TestID: "onboarding-providers", Children: []core.Node{
		core.Show{When: func() bool { return len(app.Providers.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return sheetPart(phone.Label(func() string { return locales.ShellOnboardNoAgents(cx) }, phone.TypeBody, phone.ColorsOf(cx).Muted, 0))
		}},
		core.Each(app.Providers.Get, func(p protocol.ProviderSnapshotEntry) string { return p.Provider }, func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
			p := core.Untracked(cx, item)
			return core.Group{
				phone.ActionRow{TestID: "onboarding-provider-" + p.Provider, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 20}, Text: func() string { return formdata.ProviderTitle(item()) },
					Value: func() string {
						if ready(item()) {
							return ""
						}
						return formdata.ProviderStatusText(cx, item())
					},
					Checked:  func() bool { return ready(item()) && app.Home.Config.Get().Provider == p.Provider },
					Disabled: func() bool { return !ready(item()) },
					OnPress:  func() { app.Home.SetDefaultProvider(p.Provider) }},
				phone.Hairline(cx, phone.LabelEdge),
			}
		}),
		core.Show{When: func() bool { return app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage) }, Then: func(cx *core.Scope) core.Node {
			return phone.ActionRow{TestID: "onboarding-open-providers", Icon: lucide.Settings2, Text: func() string { return locales.ShellProviderSettings(cx) }, Push: true, OnPress: func() {
				close()
				app.OpenSetting(state.SettingsProviders)
			}}
		}},
	}}
}

// onboardingProject chooses the project work starts in, or adds the first.
func onboardingProject(cx *core.Scope, app *state.AppState) core.Node {
	canAdd := func() bool { return app.ServerInfo.Get().Access.Allows(protocol.PermWorkspaceManage) }
	return core.View{TestID: "onboarding-projects", Children: []core.Node{
		core.Show{When: func() bool { return len(app.Projects.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return sheetPart(phone.Label(func() string { return locales.ProjectsEmpty(cx) }, phone.TypeBody, phone.ColorsOf(cx).Muted, 0))
		}},
		core.Each(app.Projects.Get, func(p protocol.Project) string { return p.ID }, func(cx *core.Scope, item func() protocol.Project, _ func() int) core.Node {
			id := core.Untracked(cx, item).ID
			return core.Group{
				phone.ActionRow{TestID: "onboarding-project-" + id, Icon: lucide.Folder, Text: func() string { return item().Name }, Checked: func() bool { p := app.Home.Project(); return p != nil && p.ID == id }, OnPress: func() { app.Home.SetProject(id) }},
				phone.Hairline(cx, phone.LabelEdge),
			}
		}),
		core.Show{When: canAdd, Then: func(cx *core.Scope) core.Node {
			return phone.ActionRow{TestID: "onboarding-add-project", Icon: lucide.FolderPlus, Text: func() string { return locales.ShellAddProject(cx) }, Push: true, OnPress: func() {
				app.Shell.AddProjectTab.Set(state.AddProjectFolder)
				app.Shell.AddProjectOpen.Set(true)
			}}
		}},
	}}
}

// onboardingReview shows what was chosen, and leads to a sample task and to pairing another device. The first task is written where the wizard ends, in the phone's own composer.
func onboardingReview(cx *core.Scope, app *state.AppState, f OnboardingForm) core.Node {
	allows := func(p protocol.DaemonPermission) func() bool {
		return func() bool { return phone.Online(app) && app.ServerInfo.Get().Access.Allows(p) }
	}
	return core.View{TestID: "onboarding-summary", Children: []core.Node{
		phone.OrderFact(cx, "onboarding-summary-agent", func() string { return locales.ShellOnboardDefaultAgent(cx) }, func() string {
			if p := app.ProviderByID(app.Home.Config.Get().Provider); p != nil && p.Enabled && p.Status == protocol.ProviderStatusReady {
				return formdata.ProviderTitle(*p)
			}
			return locales.ShellOnboardNoAgents(cx)
		}),
		phone.Hairline(cx, phone.Inset),
		phone.OrderFact(cx, "onboarding-summary-project", func() string { return locales.HomeProject(cx) }, func() string {
			if p := app.Home.Project(); p != nil {
				return p.Name
			}
			return locales.ShellNoProject(cx)
		}),
		phone.Hairline(cx, phone.Inset),
		core.Show{When: allows(protocol.PermWorkspaceManage), Then: func(cx *core.Scope) core.Node {
			return core.Group{phone.ActionRow{TestID: "onboarding-run-demo", Icon: lucide.Play, Text: func() string { return locales.ShellOnboardRunDemo(cx) }, Disabled: f.Busy, OnPress: f.RunDemo}, phone.Hairline(cx, phone.LabelEdge)}
		}},
		core.Show{When: allows(protocol.PermAccessManage), Then: func(cx *core.Scope) core.Node {
			return phone.ActionRow{TestID: "onboarding-pair", Icon: lucide.QrCode, Text: func() string { return locales.HostPair(cx) }, Push: true, Disabled: f.Busy, OnPress: func() { app.PairDialogOpen.Set(true) }}
		}},
	}}
}
