package screens

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// repositoryLabel is an address without what every address of GitHub starts with.
func repositoryLabel(repo string) string {
	return strings.TrimPrefix(strings.TrimPrefix(repo, "https://"), "github.com/")
}

func shortCommit(commit string) string { return commit[:min(7, len(commit))] }

func skillProblemText(cx *core.Scope, problem string) string {
	switch problem {
	case protocol.SkillProblemName:
		return locales.SkillsRepoProblemName(cx)
	case protocol.SkillProblemBundled:
		return locales.SkillsRepoProblemBundled(cx)
	case protocol.SkillProblemTaken:
		return locales.SkillsRepoProblemTaken(cx)
	case protocol.SkillProblemEdited:
		return locales.SkillsRepoProblemEdited(cx)
	case protocol.SkillProblemTwice:
		return locales.SkillsRepoProblemTwice(cx)
	case protocol.SkillProblemTooLarge:
		return locales.SkillsRepoProblemTooLarge(cx)
	}
	return problem
}

// settingsRepositorySkills installs skills of a repository after showing what is in them, and lists those that are installed.
func settingsRepositorySkills(cx *core.Scope, app *state.AppState) core.Node {
	source := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	installed := core.NewSignalFunc(cx, []protocol.RepositorySkill(nil), nil)
	review := core.NewSignal(cx, (*protocol.RepositorySkillReview)(nil))
	picked := core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string])
	removing := core.NewSignal(cx, "")

	// call runs op beside the page and hands its result to done.
	call := func(op func(ctx context.Context) (func(), error)) {
		if app.Client() == nil || busy.GetUntracked() {
			return
		}
		busy.Set(true)
		host := app.ActiveHostID.GetUntracked()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), protocol.RepositorySkillTimeout+10*time.Second)
			defer cancel()
			done, err := op(ctx)
			app.Scope.Post(func() {
				busy.Set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				if app.ActiveHostID.GetUntracked() == host {
					done()
				}
			})
		}()
	}
	hostLoad(cx, app, func() {
		source.Set("")
		installed.Set(nil)
		review.Set(nil)
		removing.Set("")
	}, func(ctx context.Context, cl *client.Client) ([]protocol.RepositorySkill, error) {
		return cl.RepositorySkills(ctx)
	}, installed.Set)
	// look shows the skills of a repository. The one named is picked, or the only one there is.
	look := func(source, ref, name string) {
		if source = strings.TrimSpace(source); source == "" {
			return
		}
		cl := app.Client()
		call(func(ctx context.Context) (func(), error) {
			r, err := cl.ReviewRepositorySkills(ctx, protocol.RepositorySkillReviewRequest{Source: source, Ref: ref})
			return func() {
				var pick []string
				for _, s := range r.Skills {
					if s.Problem == "" && (s.InstalledCommit == "" || len(s.Changes) > 0) && (s.Name == name || len(r.Skills) == 1) {
						pick = append(pick, s.Path)
					}
				}
				picked.Set(pick)
				review.Set(&r)
			}, err
		})
	}
	install := func() {
		r := review.GetUntracked()
		paths := picked.GetUntracked()
		if r == nil || len(paths) == 0 {
			return
		}
		cl := app.Client()
		call(func(ctx context.Context) (func(), error) {
			list, err := cl.AddRepositorySkills(ctx, protocol.RepositorySkillAddRequest{Repository: r.Repository, Folder: r.Folder, Ref: r.Ref, Commit: r.Commit, Paths: paths})
			return func() {
				installed.Set(list)
				review.Set(nil)
				source.Set("")
			}, err
		})
	}
	remove := func() {
		name := removing.GetUntracked()
		removing.Set("")
		cl := app.Client()
		call(func(ctx context.Context) (func(), error) {
			list, err := cl.RemoveRepositorySkill(ctx, name)
			return func() { installed.Set(list) }, err
		})
	}

	return core.Group{
		motion.FormSection{
			TitleFunc: func() string { return locales.SkillsRepoTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "skills.repository", core.View{
					TestID: "settings-repository-skills",
					Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(10, 12), Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{motion.Input{
								TestID:          "skill-repository-input",
								Value:           source.Get,
								OnChange:        source.Set,
								OnSubmit:        func(string) { look(source.GetUntracked(), "", "") },
								PlaceholderFunc: func() string { return locales.SkillsRepoPlaceholder(cx) },
								LabelFunc:       func() string { return locales.SkillsRepoTitle(cx) },
							}},
						},
						motion.Action{
							TestID:   "skill-repository-look",
							TextFunc: func() string { return locales.SkillsRepoLook(cx) },
							Icon:     lucide.Search,
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Disabled: func() bool { return busy.Get() || strings.TrimSpace(source.Get()) == "" },
							OnPress:  func() { look(source.GetUntracked(), "", "") },
						},
					},
				}),
				core.Each(installed.Get, func(s protocol.RepositorySkill) string { return s.Name },
					func(cx *core.Scope, item func() protocol.RepositorySkill, _ func() int) core.Node {
						name := item().Name
						return core.View{TestID: "repository-skill-" + name, Children: []core.Node{motion.FormRow{
							TitleFunc: func() string { return item().Name },
							DetailFunc: func() string {
								s := item()
								parts := []string{repositoryLabel(s.Repository), shortCommit(s.Commit), i18n.FormatDate(i18n.Language(cx), s.CommittedAt.Local(), i18n.DateOptions{Skeleton: "yMMMd"})}
								if s.Edited {
									parts = append(parts, locales.SkillsRepoEdited(cx))
								}
								return strings.Join(parts, " · ")
							},
							Control: core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									motion.Action{
										TestID:   "repository-skill-update-" + name,
										TextFunc: func() string { return locales.SkillsRepoUpdate(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										Disabled: busy.Get,
										OnPress: func() {
											s := item()
											look(s.Repository, s.Ref, s.Name)
										},
									},
									motion.Action{
										TestID:   "repository-skill-remove-" + name,
										TextFunc: func() string { return locales.SkillsBundleRemove(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										Disabled: busy.Get,
										OnPress:  func() { removing.Set(name) },
									},
								},
							},
						}}}
					}),
			},
		},
		skillReviewDialog(cx, review, picked, busy, install),
		motion.AlertDialog{
			TestID:          "repository-skill-remove-dialog",
			Open:            func() bool { return removing.Get() != "" },
			TitleFunc:       func() string { return locales.SkillsRepoRemoveTitle(cx, removing.Get()) },
			DescriptionFunc: func() string { return locales.SkillsRepoRemoveText(cx) },
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					removing.Set("")
				}
			},
			Actions: []ui.AlertAction{
				{TestID: "repository-skill-remove-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { removing.Set("") }},
				{TestID: "repository-skill-remove-go", TextFunc: func() string { return locales.SkillsBundleRemove(cx) }, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: remove},
			},
		},
	}
}

// skillReviewDialog shows every file of the skills of a repository and installs the picked ones.
func skillReviewDialog(cx *core.Scope, review *core.Signal[*protocol.RepositorySkillReview], picked *core.Signal[[]string], busy *core.Signal[bool], install func()) core.Node {
	colors := ui.ColorsOf(cx)
	// The words stay while the dialog closes.
	var last protocol.RepositorySkillReview
	current := func() protocol.RepositorySkillReview {
		if r := review.Get(); r != nil {
			last = *r
		}
		return last
	}
	// open is the file on show, as its skill's folder and its path. A new review starts with the instructions of the first picked skill.
	open := core.NewSignal(cx, "")
	fileKey := func(skill, file string) string { return skill + "\n" + file }
	cx.Effect(func() {
		first := ""
		if r := review.Get(); r != nil {
			if p := picked.GetUntracked(); len(p) > 0 {
				first = fileKey(p[0], "SKILL.md")
			}
		}
		open.Set(first)
	})
	toggle := func(path string, on bool) {
		next := slices.DeleteFunc(slices.Clone(picked.GetUntracked()), func(p string) bool { return p == path })
		if on {
			next = append(next, path)
		}
		picked.Set(next)
	}
	file := func(cx *core.Scope, skill string, item func() protocol.SkillFile) core.Node {
		key := fileKey(skill, item().Path)
		return core.View{Children: []core.Node{
			motion.Button{
				TestID:    "skill-review-file-" + strings.ReplaceAll(key, "\n", "/"),
				LabelFunc: func() string { return item().Path },
				Expanded:  func() bool { return open.Get() == key },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 6), CornerRadius: 6},
				StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Inset()}} },
				OnPress: func(core.PressEvent) {
					if open.GetUntracked() == key {
						open.Set("")
					} else {
						open.Set(key)
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return open.Get() == key },
						Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronDown, 13, colors.Muted) },
						Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronRight, 13, colors.Muted) },
					},
					core.Text{ContentFunc: func() string { return item().Path }, MaxLines: 1, Style: core.Style{FontFamily: ui.Mono, FontSize: 12, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
					core.Show{
						When: func() bool { return item().Executable },
						Then: func(cx *core.Scope) core.Node {
							return motion.Badge{TextFunc: func() string { return locales.SkillsRepoExecutable(cx) }, Variant: ui.BadgeWarn}
						},
					},
				},
			},
			core.Show{
				When: func() bool { return open.Get() == key },
				Then: func(cx *core.Scope) core.Node {
					if item().Omitted {
						return core.View{Style: core.Style{Padding: core.Symmetric(6, 26)}, Children: []core.Node{theme.Textf(func() string { return locales.SkillsRepoOmitted(cx, protocol.FormatBytes(uint64(item().Size))) }, 12, ui.Regular, colors.Muted)}}
					}
					return core.Scroll{
						Style:     core.Style{MaxHeight: core.Pt(260), CornerRadius: 8, Margin: core.Edges{Top: 2, Bottom: 6}},
						StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
						Children: []core.Node{core.Text{
							TestID:      "skill-review-text",
							ContentFunc: func() string { return item().Text },
							Selectable:  core.SelectableOn,
							Style:       core.Style{FontFamily: ui.Mono, FontSize: 12, LineHeight: 17, Padding: core.All(10)},
							StyleFunc:   theme.Colored(colors.Text),
						}},
					}
				},
			},
		}}
	}
	return motion.Dialog{
		TestID: "skill-review-dialog",
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(680, w-40))}
			}
			return core.Style{}
		},
		Open:      func() bool { return review.Get() != nil },
		TitleFunc: func() string { return repositoryLabel(current().Repository) },
		DescriptionFunc: func() string {
			r := current()
			return locales.SkillsRepoAt(cx, shortCommit(r.Commit), i18n.FormatDate(i18n.Language(cx), r.CommittedAt.Local(), i18n.DateOptions{Skeleton: "yMMMd"}))
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && !busy.GetUntracked() {
				review.Set(nil)
			}
		},
		Children: []core.Node{core.View{
			Style: core.Style{Gap: 12},
			Children: []core.Node{
				core.Scroll{
					Style: core.Style{MaxHeight: core.Pt(460)},
					Children: []core.Node{core.View{
						Style: core.Style{Gap: 12},
						Children: []core.Node{core.Each(func() []protocol.SkillUnderReview { return current().Skills }, func(s protocol.SkillUnderReview) string { return s.Path },
							func(cx *core.Scope, item func() protocol.SkillUnderReview, _ func() int) core.Node {
								path := item().Path
								state := func() string {
									s := item()
									switch {
									case s.Problem != "":
										return skillProblemText(cx, s.Problem)
									case s.InstalledCommit != "" && len(s.Changes) == 0:
										return locales.SkillsRepoCurrent(cx)
									case s.InstalledCommit != "":
										return locales.SkillsRepoChanges(cx, strings.Join(s.Changes, "  "))
									}
									return ""
								}
								return core.View{
									Style: core.Style{Gap: 4},
									Children: []core.Node{
										motion.Checkbox{
											TestID:   "skill-review-pick-" + item().Name,
											TextFunc: func() string { return item().Name },
											Checked:  func() bool { return slices.Contains(picked.Get(), path) },
											Disabled: func() bool { return busy.Get() || item().Problem != "" },
											OnChange: func(on bool) { toggle(path, on) },
										},
										core.Show{
											When: func() bool { return item().Description != "" },
											Then: func(cx *core.Scope) core.Node {
												return theme.Textf(func() string { return item().Description }, 12.5, ui.Regular, colors.Muted)
											},
										},
										core.Show{
											When: func() bool { return state() != "" },
											Then: func(cx *core.Scope) core.Node {
												return theme.Textf(state, 12, ui.Medium, func() core.Color {
													if item().Problem != "" {
														return colors.Warn()
													}
													return colors.Accent()
												})
											},
										},
										core.Each(func() []protocol.SkillFile { return item().Files }, func(f protocol.SkillFile) string { return f.Path },
											func(cx *core.Scope, f func() protocol.SkillFile, _ func() int) core.Node { return file(cx, path, f) }),
									},
								}
							})},
					}},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6},
					Children: []core.Node{
						motion.Action{TestID: "skill-review-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, Disabled: busy.Get, OnPress: func() { review.Set(nil) }},
						motion.Action{
							TestID:   "skill-review-install",
							TextFunc: func() string { return locales.SkillsRepoInstall(cx, len(picked.Get())) },
							Icon:     lucide.Download,
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Disabled: func() bool { return busy.Get() || len(picked.Get()) == 0 },
							OnPress:  install,
						},
					},
				},
			},
		}},
	}
}
