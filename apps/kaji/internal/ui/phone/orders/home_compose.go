package orders

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneAttachments are the files that go with the task, each on a line with its remove button.
func phoneAttachments(cx *core.Scope, h *state.HomeState) core.Node {
	colors := phone.ColorsOf(cx)
	return core.Show{When: func() bool { return len(h.Attachments()) > 0 || h.Uploading() }, Then: func(cx *core.Scope) core.Node {
		return core.Scroll{Behavior: phone.Typing, TestID: "home-attachments", Style: core.Style{MaxHeight: core.Pt(3 * phone.Target), FlexShrink: core.NoShrink}, Children: []core.Node{core.View{Children: []core.Node{
			core.Each(h.Attachments, state.AttachmentKey, func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
				name := func() string { return item().Name }
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Padding: core.Edges{Left: phone.Inset, Right: 4}}, Children: []core.Node{
					theme.Icon(lucide.Paperclip, 18, colors.Muted),
					phone.Label(name, phone.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Text, 1),
					phone.IconButton{Icon: lucide.X, Size: 18, Label: func() string { return locales.ComposerRemoveAttachment(cx) + ", " + name() }, OnPress: func() { h.RemoveAttachment(item()) }},
				}}
			}),
			core.Show{When: h.Uploading, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{MinHeight: core.Pt(phone.Target), JustifyContent: core.JustifyCenter, AlignItems: core.AlignStart, Padding: core.Edges{Left: phone.Inset}}, Children: []core.Node{ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted}}}
			}},
		}}}}
	}}
}

// phoneDispatchRecords are the tasks whose workspace is being made or whose creation stopped, with what can be done about each.
func phoneDispatchRecords(cx *core.Scope, h *state.HomeState) core.Node {
	colors := phone.ColorsOf(cx)
	return core.Show{When: func() bool { return len(h.Dispatches()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Scroll{Behavior: phone.Typing, TestID: "home-dispatch-records", Style: core.Style{MaxHeight: core.Pt(210), FlexShrink: core.Shrink(1)}, Children: []core.Node{core.View{Children: []core.Node{
			core.EachFunc(h.Dispatches, func(r state.HomeDispatch) string { return r.Key }, companydata.EqualHomeDispatch, func(cx *core.Scope, item func() state.HomeDispatch, _ func() int) core.Node {
				key := item().Key
				confirm := core.NewSignal(cx, false)
				unavailable := func() bool { return !h.CanDispatch(item()) }
				button := func(id string, text func(*core.Scope) string, off func() bool, press func()) core.Node {
					return phone.Button{TestID: id + key, Text: func() string { return text(cx) }, Disabled: off, OnPress: press}
				}
				return core.Group{phone.Hairline(cx, phone.Inset), core.View{Style: core.Style{Padding: core.Symmetric(10, phone.Inset)}, Children: []core.Node{
					phone.Label(func() string { return strings.TrimSpace(item().Text) }, phone.TypeName, colors.Text, 1),
					phone.Label(func() string {
						return companydata.NonEmptyStr(item().ProjectName, item().Path) + " · " + companydata.DispatchStatus(cx, h, item())
					}, phone.TypeBody, colors.Muted, 4),
					core.Show{When: func() bool { return !h.Running(key) }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Margin: core.Edges{Top: 9}}, Children: []core.Node{phone.Buttons(
							core.Show{When: func() bool { return unavailable() && item().ProjectName != "" }, Then: func(cx *core.Scope) core.Node {
								return button("home-dispatch-project-", func(*core.Scope) string { return item().ProjectName }, nil, func() { h.SetProject(item().ProjectID) })
							}},
							button("home-retry-", locales.SessionMoveRetry, unavailable, func() { h.RetryDispatch(key) }),
							core.Show{When: func() bool { return item().NoWorktree() }, Then: func(cx *core.Scope) core.Node {
								return button("home-in-place-", locales.HomeStartInPlace, unavailable, func() { h.DispatchInPlace(key) })
							}},
							button("home-restore-", locales.ComposerRestorePrompt, func() bool {
								return unavailable() || h.Draft() != "" || h.Uploading() || len(h.Attachments()) > 0
							}, func() { h.RestoreDispatch(key) }),
							core.Show{When: func() bool { return item().RepairTarget() != "" }, Then: func(cx *core.Scope) core.Node {
								return button("home-repair-", locales.TaskRepair, nil, func() { h.Repair(key) })
							}},
							button("home-dismiss-", func(cx *core.Scope) string {
								if confirm.Get() {
									return locales.ActionConfirm(cx)
								}
								return locales.ShellDiscard(cx)
							}, nil, func() {
								if confirm.GetUntracked() {
									h.DismissDispatch(key)
								} else {
									confirm.Set(true)
								}
							}),
							core.Show{When: confirm.Get, Then: func(cx *core.Scope) core.Node {
								return button("home-keep-", locales.ActionCancel, nil, func() { confirm.Set(false) })
							}},
						)}}
					}},
				}}}
			}),
		}}}}
	}}
}

// phoneSearch is a sheet's search field.
func phoneSearch(id string, query *core.Signal[string], label func() string, submit func()) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 8}}, Children: []core.Node{
		phone.Field{TestID: id, Value: query.Get, OnChange: query.Set, Placeholder: label, OnSubmit: submit},
	}}
}

// workProjects is what the project list works on: the project picked, whether the practice folder is a choice, and what a choice, closing the list and leaving Compose do.
type workProjects struct {
	picked      func() string
	practice    func() bool
	choose      func(id string)
	done, leave func()
}

// phoneProjectPicker chooses the project work starts in, and leads to the list of projects and to a new one.
func phoneProjectPicker(cx *core.Scope, app *state.AppState, open *core.Signal[bool], w workProjects) core.Node {
	h := app.Home
	query := core.NewSignal(cx, "")
	dismiss := func() { w.done(); query.Set("") }
	choose := func(id string) { w.choose(id); dismiss() }
	groups := core.NewMemoFunc(cx, func() []state.HomeProjectGroup {
		if !open.Get() {
			return nil
		}
		return h.ProjectGroups(query.Get())
	}, nil)
	colors := phone.ColorsOf(cx)
	title := func() string { return locales.ProjectsTitle(cx) }
	return phone.Sheet{TestID: "home-project-picker", Open: open.Get, OnClose: dismiss, Title: title, NoTitle: true, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: phone.Inset, Right: 4}}, Children: []core.Node{
			core.Text{Role: core.RoleHeader, ContentFunc: title, MaxLines: 1, Style: phone.TypeName.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}), StyleFunc: theme.Colored(colors.Text)},
			phone.IconButton{TestID: "home-project-group", Icon: lucide.ListTree, Label: func() string { return locales.HomeGroupOwner(cx) }, OnPress: h.ToggleOwnerGroups, Tint: func() core.Color {
				if h.GroupByOwner() {
					return colors.AccentText()
				}
				return colors.Muted()
			}},
			phone.IconButton{TestID: "home-project-refresh", Icon: lucide.RefreshCw, Size: 20, Label: func() string { return locales.ExplorerRefresh(cx) }, OnPress: func() { app.RefreshAll() }},
		}},
		phoneSearch("home-project-search", query, func() string { return locales.HomeProjectSearch(cx) }, func() {
			if list := groups.GetUntracked(); len(list) > 0 {
				choose(list[0].Items[0].Project.ID)
			}
		}),
		core.Show{When: func() bool { return len(groups.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Label(func() string { return locales.HomeNoProjects(cx) }, phone.TypeBody.Merge(core.Style{Padding: core.Symmetric(12, phone.Inset)}), colors.Muted, 2)
		}},
		core.View{Children: []core.Node{core.EachFunc(groups.Get, func(g state.HomeProjectGroup) string { return g.Key }, companydata.EqualHomeProjectGroup, func(cx *core.Scope, group func() state.HomeProjectGroup, index func() int) core.Node {
			return phoneProjectGroup(cx, app, group, index, groups.Get, w.picked, choose)
		})}},
		phone.Hairline(cx, 0),
		core.Show{When: w.practice, Then: func(cx *core.Scope) core.Node {
			return core.Group{phone.ActionRow{TestID: "studio-practice", Icon: lucide.GraduationCap, Text: func() string { return locales.StudioPractice(cx) }, Checked: func() bool { return w.picked() == "" }, OnPress: func() { choose("") }}, phone.Hairline(cx, 50)}
		}},
		phone.ActionRow{TestID: "home-project-other", Icon: lucide.FolderPlus, Text: func() string { return locales.HomeOtherLocation(cx) }, OnPress: func() {
			dismiss()
			w.leave()
			app.NewWorkspaceOpen.Set(true)
		}},
		phone.Hairline(cx, 50),
		phone.ActionRow{TestID: "home-project-manage", Icon: lucide.Settings2, Text: func() string { return locales.HomeManageProjects(cx) }, Push: true, OnPress: func() {
			dismiss()
			w.leave()
			app.OpenProjects(state.ProjectsTabList)
		}},
	}}
}

func phoneProjectGroup(cx *core.Scope, app *state.AppState, group func() state.HomeProjectGroup, index func() int, all func() []state.HomeProjectGroup, picked func() string, choose func(string)) core.Node {
	key := group().Key
	title := func() string { return companydata.HomeProjectGroupTitle(cx, group()) }
	canMove := func(delta int) bool {
		i, list := index()+delta, all()
		return i >= 0 && i < len(list) && list[i].Key != "pinned"
	}
	move := func(id string, icon phone.Icon, verb func(*core.Scope) string, delta int) core.Node {
		return phone.IconButton{TestID: id + key, Icon: icon, Size: 18, Label: func() string { return verb(cx) + " · " + title() }, Disabled: func() bool { return !canMove(delta) }, OnPress: func() { app.Home.MoveOwner(group().Owner, delta) }}
	}
	return core.View{TestID: "home-group-" + key, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Padding: core.Edges{Right: 4}}, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{phone.SectionHeader(cx, title, func() string { return strconv.Itoa(len(group().Items)) })}},
			core.Show{When: func() bool { return strings.HasPrefix(key, "owner-") && (canMove(-1) || canMove(1)) }, Then: func(cx *core.Scope) core.Node {
				return core.Group{move("home-up-", lucide.ChevronUp, locales.QueueUp, -1), move("home-down-", lucide.ChevronDown, locales.QueueDown, 1)}
			}},
		}},
		core.View{Children: []core.Node{core.EachFunc(func() []state.HomeProject { return group().Items }, func(e state.HomeProject) string { return e.Project.ID }, companydata.EqualHomeProject, func(cx *core.Scope, item func() state.HomeProject, _ func() int) core.Node {
			return core.Group{phoneProjectRow(cx, app, item, picked, choose), phone.Hairline(cx, 50)}
		})}},
	}}
}

// phoneProjectRow is a project: its name, and under it its folder and branch, with the lines changed in its own checkout.
func phoneProjectRow(cx *core.Scope, app *state.AppState, item func() state.HomeProject, picked func() string, choose func(string)) core.Node {
	h := app.Home
	colors := phone.ColorsOf(cx)
	id := item().Project.ID
	name := func() string { return companydata.NonEmptyStr(item().Project.Name, filepath.Base(item().Project.Path)) }
	selected := func() bool { return picked() == id }
	detail := func() string {
		out := []string{companydata.ProjectPlace(item().Project.Path)}
		if b := item().Branch; b != "" {
			out = append(out, b)
		}
		if st := item().Checkout; st != nil && st.Additions+st.Deletions > 0 {
			out = append(out, "+"+strconv.Itoa(st.Additions)+" −"+strconv.Itoa(st.Deletions))
		}
		if item().Draft {
			out = append(out, locales.HomeDraft(cx))
		}
		return strings.Join(out, " · ")
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 4}}, Children: []core.Node{
		base.Button{TestID: "home-project-" + id, Selected: selected, LabelFunc: func() string { return name() + " · " + item().Project.Path }, OnPress: func(core.PressEvent) { choose(id) },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Padding: core.Edges{Top: 8, Bottom: 9, Left: phone.Inset}},
			StyleFunc: func() core.Style {
				return core.Style{Active: &core.Style{Background: colors.Inset()}, FocusVisible: ui.FocusRing(-2)}
			},
			Children: []core.Node{
				theme.Icon(lucide.Folder, 21, colors.Muted),
				core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
					phone.Label(name, phone.TypeLabel, colors.Text, 1), phone.Label(detail, phone.TypeMeta, colors.Faint, 1),
				}},
				core.Show{When: selected, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 18, colors.AccentText) }},
			}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			icon, verb := lucide.Pin, locales.ActionPin(cx)
			if item().Pinned {
				icon, verb = lucide.PinOff, locales.ActionUnpin(cx)
			}
			return phone.IconButton{TestID: "home-pin-" + id, Icon: icon, Size: 18, Tint: colors.Faint, Label: func() string { return verb + " " + name() }, OnPress: func() { h.ToggleProjectPin(item().Project) }}
		}),
	}}
}

// phoneBranchPicker chooses whether a task gets a branch of its own, and the one it starts from. Copies that work side by side always do.
func phoneBranchPicker(cx *core.Scope, app *state.AppState, open *core.Signal[bool], done func()) core.Node {
	h := app.Home
	query := core.NewSignal(cx, "")
	dismiss := func() { done(); query.Set("") }
	choose := func(branch string) { h.SetBaseBranch(branch); dismiss() }
	own := func() bool { return h.Worktree.Get() || h.Count.Get() > 1 }
	bases := func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		branches, loading, failure := core.NewSignalFunc(cx, []string(nil), nil), core.NewSignal(cx, true), core.NewSignal(cx, "")
		h.LoadBranches(cx, func(list []string, err error) {
			if err != nil {
				failure.Set(err.Error())
			}
			branches.Set(list)
			loading.Set(false)
		})
		matches := func() []string { return companydata.MatchBranches(branches.Get(), query.Get()) }
		base := func() string {
			if p := h.Project(); p != nil {
				return p.DefaultBranch
			}
			return ""
		}
		return core.Group{
			phone.SectionHeader(cx, func() string { return locales.GitBaseBranch(cx) }, nil),
			phoneSearch("home-branch-search", query, func() string { return locales.HomeBranchSearch(cx) }, func() {
				if list := core.Untracked(cx, matches); len(list) > 0 {
					choose(list[0])
				}
			}),
			phone.ActionRow{TestID: "home-branch-default", Icon: lucide.RotateCcw, Text: func() string { return locales.HomeBranchDefault(cx) }, Value: base, OnPress: func() { choose("") }},
			phone.Hairline(cx, 50),
			core.Show{When: func() bool { return loading.Get() || len(matches()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{MinHeight: core.Pt(48), JustifyContent: core.JustifyCenter, AlignItems: core.AlignStart, Padding: core.Symmetric(8, phone.Inset)}, Children: []core.Node{
					core.Show{When: loading.Get, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted} }, Else: func(cx *core.Scope) core.Node {
						return phone.Label(func() string { return companydata.NonEmptyStr(failure.Get(), locales.HomeNoBranches(cx)) }, phone.TypeBody, colors.Muted, 3)
					}},
				}}
			}},
			core.View{Children: []core.Node{core.Each(matches, func(b string) string { return b }, func(cx *core.Scope, b func() string, _ func() int) core.Node {
				name := b()
				return core.Group{phone.ActionRow{TestID: "home-branch-item-" + name, Icon: lucide.GitBranch, Text: b, Checked: func() bool { return name == h.BaseBranch() }, OnPress: func() { choose(name) }}, phone.Hairline(cx, 50)}
			})}},
		}
	}
	return phone.Sheet{TestID: "home-branch-picker", Open: open.Get, OnClose: dismiss, Title: func() string { return locales.PhWorkBranch(cx) }, Children: []core.Node{
		phone.OrderSwitch{TestID: "home-worktree", Icon: lucide.GitBranchPlus, Text: func() string { return locales.PhoneNewBranch(cx) }, On: own, OnChange: h.SetWorktree, Disabled: func() bool { return h.Count.Get() > 1 }},
		core.Show{When: func() bool { return own() && h.CanPlace() }, Then: func(cx *core.Scope) core.Node {
			return phone.OrderSwitch{TestID: "home-automatic", Icon: lucide.Route, Text: func() string { return locales.HomeAutomaticComputer(cx) }, On: h.Placed, OnChange: h.SetAutomatic, Disabled: func() bool { return h.Count.Get() > 1 }}
		}},
		core.Show{When: own, Then: bases},
	}}
}
