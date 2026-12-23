package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsBundledSkills manages the orchestration skills the daemon installs into agent provider skill folders (Paseo's Settings > Skills).
func settingsBundledSkills(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	// The snapshot is not comparable, so the signal holds a pointer; every update stores a fresh copy.
	snap := core.NewSignal(cx, (*protocol.AgentSkillsSnapshot)(nil))
	current := func() protocol.AgentSkillsSnapshot {
		if p := snap.Get(); p != nil {
			return *p
		}
		return protocol.AgentSkillsSnapshot{}
	}
	currentUntracked := func() protocol.AgentSkillsSnapshot {
		if p := snap.GetUntracked(); p != nil {
			return *p
		}
		return protocol.AgentSkillsSnapshot{}
	}
	busy := core.NewSignal(cx, false)
	// pending holds a selection whose save would delete installed skills until the user confirms it.
	type pendingSave struct {
		selection protocol.AgentSkillSelection
		removals  []string
	}
	pending := core.NewSignal(cx, (*pendingSave)(nil))

	run := func(op func(ctx context.Context) (protocol.AgentSkillsSnapshot, error), onDone func(protocol.AgentSkillsSnapshot)) {
		if app.Client() == nil || busy.GetUntracked() {
			return
		}
		busy.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			res, err := op(ctx)
			app.Scope.Post(func() {
				busy.Set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				snap.Set(&res)
				if onDone != nil {
					onDone(res)
				}
			})
		}()
	}
	// Load the current status once when the section is shown; this runs during construction, so it posts the result instead of toggling busy.
	if cl := app.Client(); cl != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			res, err := cl.AgentSkillsStatus(ctx)
			app.Scope.Post(func() {
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				snap.Set(&res)
			})
		}()
	}
	save := func(sel protocol.AgentSkillSelection, confirmed []string) {
		cl := app.Client()
		if cl == nil {
			return
		}
		run(func(ctx context.Context) (protocol.AgentSkillsSnapshot, error) {
			return cl.SaveAgentSkillSelection(ctx, sel, confirmed)
		}, func(res protocol.AgentSkillsSnapshot) {
			if res.ConfirmationRequired != nil {
				pending.Set(&pendingSave{selection: sel, removals: res.ConfirmationRequired.Removals})
				return
			}
			pending.Set(nil)
		})
	}

	selected := func(name string) bool {
		s := current().Selection
		if s.Mode != protocol.SkillSelectionCustom {
			return true
		}
		for _, n := range s.Skills {
			if n == name {
				return true
			}
		}
		return false
	}
	toggle := func(name string, on bool) {
		cur := currentUntracked()
		var names []string
		for _, n := range cur.Available {
			keep := n == name && on
			if n != name {
				keep = cur.Selection.Mode != protocol.SkillSelectionCustom || containsString(cur.Selection.Skills, n)
			}
			if keep {
				names = append(names, n)
			}
		}
		sel := protocol.AgentSkillSelection{Mode: protocol.SkillSelectionCustom, Skills: names}
		if len(names) == len(cur.Available) {
			sel = protocol.AgentSkillSelection{Mode: protocol.SkillSelectionAll}
		}
		save(sel, nil)
	}
	stateText := func() string {
		switch current().State {
		case protocol.SkillsStateUpToDate:
			return locales.SkillsBundleUpToDate(cx)
		case protocol.SkillsStateDrift:
			return locales.SkillsBundleDrift(cx)
		default:
			return locales.SkillsBundleNotInstalled(cx)
		}
	}
	stateVariant := func() ui.BadgeVariant {
		switch current().State {
		case protocol.SkillsStateUpToDate:
			return ui.BadgeSuccess
		case protocol.SkillsStateDrift:
			return ui.BadgeWarn
		default:
			return ui.BadgeNeutral
		}
	}

	return motion.FormSection{
		TitleFunc: func() string { return locales.SkillsBundleTitle(cx) },
		Children: []core.Node{
			settingItem(cx, app, "skills.bundle", core.View{
				TestID: "settings-bundled-skills",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(10, 12), Gap: 8},
				Children: []core.Node{
					motion.Badge{TextFunc: stateText, VariantFunc: stateVariant},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 6},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(current().Installed) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:   "skills-bundle-uninstall",
										TextFunc: func() string { return locales.SkillsBundleUninstall(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										Disabled: busy.Get,
										OnPress: func() {
											if cl := app.Client(); cl != nil {
												run(cl.UninstallAgentSkills, nil)
											}
										},
									}
								},
							},
							core.Show{
								When: func() bool { return len(current().Ops) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID: "skills-bundle-install",
										TextFunc: func() string {
											if current().State == protocol.SkillsStateNotInstalled {
												return locales.SkillsBundleInstall(cx)
											}
											return locales.SkillsBundleUpdate(cx)
										},
										Icon:     lucide.Download,
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										Disabled: busy.Get,
										OnPress: func() {
											if cl := app.Client(); cl != nil {
												run(cl.ReconcileAgentSkills, nil)
											}
										},
									}
								},
							},
						},
					},
				},
			}),
			core.Show{
				When: func() bool { return pending.Get() != nil },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "skills-bundle-confirm",
						Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 12), Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{theme.Textf(func() string {
									if p := pending.Get(); p != nil {
										return locales.SkillsBundleConfirmRemove(cx, strings.Join(p.removals, ", "))
									}
									return ""
								}, 12.5, ui.Medium, colors.Text)},
							},
							motion.Action{
								TextFunc: func() string { return locales.SkillsBundleKeep(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { pending.Set(nil) },
							},
							motion.Action{
								TestID:   "skills-bundle-confirm-remove",
								TextFunc: func() string { return locales.SkillsBundleRemove(cx) },
								Variant:  ui.ButtonDanger,
								Size:     ui.SizeSmall,
								OnPress: func() {
									if p := pending.GetUntracked(); p != nil {
										save(p.selection, p.removals)
									}
								},
							},
						},
					}
				},
			},
			core.Each(func() []protocol.BundledSkill { return current().Catalog }, func(sk protocol.BundledSkill) string { return sk.Name },
				func(cx *core.Scope, item func() protocol.BundledSkill, _ func() int) core.Node {
					name := item().Name
					return motion.FormRow{
						TitleFunc:  func() string { return item().Name },
						DetailFunc: func() string { return item().Description },
						Control: motion.Switch{
							TestID:   "skills-bundle-toggle-" + name,
							Label:    name,
							Checked:  func() bool { return selected(name) },
							Disabled: busy.Get,
							OnChange: func(on bool) { toggle(name, on) },
						},
					}
				}),
			core.Show{
				When: func() bool { return len(current().InstallDirs) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(8, 12)},
						Children: []core.Node{theme.Textf(func() string {
							dirs := make([]string, 0, len(current().InstallDirs))
							for _, d := range current().InstallDirs {
								dirs = append(dirs, homeRelative(d))
							}
							return locales.SkillsBundleFolders(cx, strings.Join(dirs, ", "))
						}, 11.5, ui.Regular, colors.Muted)},
					}
				},
			},
		},
	}
}

// homeRelative shortens a provider skill root to its dot-directory form (~/.claude/skills); the daemon may run on another machine, so the client cannot know its home.
func homeRelative(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.Index(p, "/."); i >= 0 {
		return "~" + p[i:]
	}
	return p
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
