package screens

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// composeMinHeight is the least room a task's text gets.
const composeMinHeight core.Points = 104

// PhoneComposer is the sheet that starts a workspace from any page but the control room and the bots. The tab bar's compose key opens it, and so does whatever asks for Home's dispatch bar (HomeState.FocusDispatch).
func PhoneComposer(cx *core.Scope, app *state.AppState) core.Node {
	sh, h := app.Shell, app.Home
	ours := func() bool {
		tab := sh.MobileTab()
		return tab != state.MobileTabControl && tab != state.MobileTabBots
	}
	close := func() { sh.ComposeOpen.Set(false) }
	cx.Effect(func() {
		if h.FocusDispatch.Get() && ours() {
			cx.Untrack(func() { sh.ComposeOpen.Set(true) })
		}
	})
	cx.Effect(func() {
		// Before the first project there is nothing to start in, and Home.Show leads to adding one.
		if sh.ComposeOpen.Get() && ours() && len(app.Projects.Get()) == 0 && len(app.Workspaces.Get()) == 0 {
			cx.Untrack(func() { close(); h.Show(true) })
		}
	})
	cx.Effect(func() {
		if sh.MobileWorkspaceShown() {
			cx.Untrack(close)
		}
	})
	cx.Cleanup(close)
	projects, branches := core.NewSignal(cx, false), core.NewSignal(cx, false)
	return core.Group{
		phone.WriteSheet{TestID: "home-dispatch-bar", Open: func() bool { return sh.ComposeOpen.Get() && ours() }, OnClose: close, Label: func() string { return locales.NewWorkspace(cx) }, Children: []core.Node{
			core.Func(func(cx *core.Scope) core.Node { return phoneCompose(cx, app, projects, branches, close) }),
		}},
		phoneProjectPicker(cx, app, projects),
		phoneBranchPicker(cx, app, branches),
	}
}

func phoneCompose(cx *core.Scope, app *state.AppState, projects, branches *core.Signal[bool], close func()) core.Node {
	h := app.Home
	colors := phone.ColorsOf(cx)
	ref := &core.Ref{}
	cx.Effect(func() {
		if h.FocusDispatch.Get() {
			cx.Untrack(func() { h.FocusDispatch.Set(false); cx.Post(ref.Focus) })
		}
	})
	ready := func() bool {
		return phone.Online(app) && h.Project() != nil && !h.Uploading() && strings.TrimSpace(h.Draft()) != ""
	}
	send := func() {
		if !core.Untracked(cx, ready) {
			return
		}
		// The task's workspace opens over Home, and back from it returns to the page the sheet was over.
		if !core.Untracked(cx, app.HomeShown) {
			app.ActiveNav.Set(state.NavHome)
		}
		if h.Dispatch(false) {
			cx.PlayHaptic(core.HapticLight)
			close()
		}
	}
	project := func() string {
		if p := h.Project(); p != nil {
			return nonEmptyStr(p.Name, filepath.Base(p.Path))
		}
		return locales.HomeProject(cx)
	}
	line := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 16, Padding: core.Edges{Left: phone.Inset, Right: phone.Inset}, FlexShrink: core.NoShrink}
	chip := core.Style{MaxWidth: core.Pt(140)}
	return core.View{TestID: "home-dispatch", Style: core.Style{FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)}, OnFileDrop: h.DropFiles, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Padding: core.Edges{Left: phone.Inset, Right: 4}, FlexShrink: core.NoShrink}, Children: []core.Node{
			// Where the three do not fit side by side, the branch goes under them.
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, ColumnGap: 16, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
				phone.Picker(cx, "home-dispatch-host", lucide.Monitor, func() string { return phone.HostName(app) }, chip, func() { app.Shell.HostsOpen.Set(true) }),
				phone.Picker(cx, "home-project", lucide.Folder, project, chip, func() { projects.Set(true) }),
				core.Show{When: func() bool {
					p := h.Project()
					return p != nil && p.IsGitRepo && (h.Worktree.Get() || h.Count.Get() > 1)
				}, Then: func(cx *core.Scope) core.Node {
					return phone.Picker(cx, "home-branch", lucide.GitBranch, func() string { return nonEmptyStr(h.BaseBranch(), locales.HomeBranchDefault(cx)) }, chip, func() { branches.Set(true) })
				}},
			}},
			core.Show{When: func() bool { return h.Project() != nil }, Then: func(cx *core.Scope) core.Node { return phoneProjectTools(cx, app, close) }},
		}},
		phoneTaskField(cx, app, ref, send),
		phoneAttachments(cx, h),
		core.Show{When: h.HasUnassigned, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{AlignItems: core.AlignStart, Padding: core.Edges{Left: 8}}, Children: []core.Node{phone.TextAction(cx, "home-carry", func() string { return locales.ComposerRestorePrompt(cx) }, h.CarryUnassigned)}}
		}},
		phoneDispatchRecords(cx, h),
		phone.Hairline(cx, 0),
		core.View{Style: line, Children: []core.Node{
			homeConfigPicker(cx, app, func(icon func() *core.SVG, agent, model func() string) core.Node {
				return core.View{LabelFunc: func() string { return agent() + " · " + model() }, Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{phone.PickerFace(cx, icon, agent, core.Style{})}}
			}),
			homeCountPicker(cx, app, phone.PickerFace(cx, lucide.Copy, func() string { return locales.PhoneCopies(cx, h.Count.Get()) }, core.Style{})),
		}},
		core.View{Style: line, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
				theme.Icon(lucide.GitBranch, 18, colors.Muted),
				phone.Label(func() string { return locales.PhoneNewBranch(cx) }, core.Style{FontSize: 15, LineHeight: 21, FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Margin: core.Edges{Right: 5}}, colors.Text, 1),
				phone.Switch{TestID: "home-worktree", Label: func() string { return locales.PhoneNewBranch(cx) }, Checked: h.Worktree.Get, OnChange: h.SetWorktree},
			}},
			phone.Button{TestID: "home-dispatch-send", Kind: phone.Primary, Text: func() string { return locales.HomeDispatch(cx) }, Disabled: func() bool { return !ready() }, OnPress: send},
		}},
	}}
}

// phoneTaskField is the task's text with the completions Home's dispatch bar has on the wide layout: agents after "@" and skills after "$".
func phoneTaskField(cx *core.Scope, app *state.AppState, ref *core.Ref, send func()) core.Node {
	h := app.Home
	colors := phone.ColorsOf(cx)
	mention, triggers := workspace.DispatchCompletions(cx, app)
	triggers = append([]chat.Trigger{{Text: "@", Suggest: mention}}, triggers...)
	opts := make([]core.SuggestTrigger, len(triggers))
	for i, t := range triggers {
		opts[i] = core.SuggestTrigger{Text: t.Text, AtStart: t.AtStart}
	}
	suggest, listed, focused := core.NewSuggest(cx, core.SuggestOptions{Triggers: opts}), core.NewSignal(cx, false), core.NewSignal(cx, false)
	var shown []chat.Suggestion
	label := func() string { return locales.HomeDispatchPlaceholder(cx) }
	submit := core.SubmitBehaviorNewline
	if cx.Env().Desktop() {
		submit = core.SubmitBehaviorSubmit
	}
	return core.Group{
		core.Show{When: focused.Get, Then: func(cx *core.Scope) core.Node {
			return shortcuts.ScopedBindings(app, state.ScopeDispatch, func(id string) {
				if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
					a.Run(app)
				}
			})
		}},
		base.Input{TestID: "home-dispatch-input", Ref: ref, AutoFocus: true, Multiline: true, Value: h.Draft, OnChange: h.SetDraft, LabelFunc: label, PlaceholderFunc: label, OnPaste: h.Paste,
			SubmitBehavior: submit, OnSubmit: func(string) { send() }, Suggest: suggest, Role: core.RoleCombobox, Expanded: listed.Get,
			OnFocus: func() { focused.Set(true) }, OnBlur: func() { focused.Set(false) },
			Style: phone.TypeCompose.Merge(core.Style{Padding: core.Edges{Top: 6, Left: phone.Inset, Right: phone.Inset, Bottom: 10}, MinHeight: core.Pt(composeMinHeight), FlexShrink: core.Shrink(1), TextAlignVertical: core.TextAlignVerticalTop}),
			StyleFunc: func() core.Style {
				return core.Style{Color: colors.Text(), PlaceholderColor: colors.Faint(), CaretColor: colors.AccentText(), SelectionColor: cx.Palette().Selection}
			}},
		ui.SuggestList{Suggest: suggest, Placement: core.PlaceTop, TestID: "home-dispatch-suggestions", LabelFunc: label,
			Items: func(query string) []base.SuggestItem {
				shown = nil
				for _, t := range triggers {
					if t.Text == suggest.Trigger() {
						shown = t.Suggest(query)
					}
				}
				out := make([]base.SuggestItem, len(shown))
				for i, s := range shown {
					out[i] = s.SuggestItem
				}
				return out
			},
			Leading: func(_ base.SuggestItem, i int) core.Node {
				if i < len(shown) && shown[i].Icon != nil {
					return theme.IconOf(shown[i].Icon, 18, colors.Muted)
				}
				return nil
			},
			OnAccept: func(_ base.SuggestItem, i int) string { return shown[i].Text() },
			OnOpen:   func() { listed.Set(true) }, OnClose: func() { listed.Set(false) }},
	}
}

// phoneProjectTools opens the project's own checkout in a tool, without an agent.
func phoneProjectTools(cx *core.Scope, app *state.AppState, close func()) core.Node {
	open := core.NewSignal(cx, false)
	var items []core.Node
	for _, pane := range []state.PaneKind{state.PaneTerminal, state.PaneDiff, state.PaneScripts} {
		icon, label := shellkit.PaneMeta(cx, pane)
		items = append(items, motion.MenuItem{TestID: "home-tool-" + string(pane), Icon: icon, TextFunc: label, Disabled: func() bool { return !phone.Online(app) }, OnSelect: func() {
			open.Set(false)
			close()
			app.Home.OpenProjectPane(pane)
		}})
	}
	return motion.Menu{TestID: "home-project-tools", LabelFunc: func() string { return locales.HomeProjectTools(cx) }, Open: open.Get, OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Face: phone.MenuIcon(cx, lucide.Ellipsis, 20, phone.Target), Children: items}
}

// phoneAttachments are the files that go with the task, each on a line with its remove button.
func phoneAttachments(cx *core.Scope, h *state.HomeState) core.Node {
	colors := phone.ColorsOf(cx)
	return core.Show{When: func() bool { return len(h.Attachments()) > 0 || h.Uploading() }, Then: func(cx *core.Scope) core.Node {
		return core.Scroll{TestID: "home-attachments", Style: core.Style{MaxHeight: core.Pt(3 * phone.Target), FlexShrink: core.NoShrink}, Children: []core.Node{core.View{Children: []core.Node{
			core.Each(h.Attachments, state.AttachmentKey, func(cx *core.Scope, item func() protocol.AgentAttachment, _ func() int) core.Node {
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
		return core.Scroll{TestID: "home-dispatch-records", Style: core.Style{MaxHeight: core.Pt(210), FlexShrink: core.Shrink(1)}, Children: []core.Node{core.View{Children: []core.Node{
			core.Each(h.Dispatches, func(r state.HomeDispatch) string { return r.Key }, func(cx *core.Scope, item func() state.HomeDispatch, _ func() int) core.Node {
				key := item().Key
				confirm := core.NewSignal(cx, false)
				unavailable := func() bool { return !h.CanDispatch(item()) }
				button := func(id string, text func(*core.Scope) string, off func() bool, press func()) core.Node {
					return phone.Button{TestID: id + key, Text: func() string { return text(cx) }, Disabled: off, OnPress: press}
				}
				return core.Group{phone.Hairline(cx, phone.Inset), core.View{Style: core.Style{Padding: core.Symmetric(10, phone.Inset)}, Children: []core.Node{
					phone.Label(func() string { return strings.TrimSpace(item().Text) }, phone.TypeName, colors.Text, 1),
					phone.Label(func() string {
						return nonEmptyStr(item().ProjectName, item().Path) + " · " + dispatchStatus(cx, h, item())
					}, phone.TypeBody, colors.Muted, 4),
					core.Show{When: func() bool { return !h.Running(key) }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Margin: core.Edges{Top: 9}}, Children: []core.Node{phone.Buttons(
							core.Show{When: func() bool { return unavailable() && item().ProjectName != "" }, Then: func(cx *core.Scope) core.Node {
								return button("home-dispatch-project-", func(*core.Scope) string { return item().ProjectName }, nil, func() { h.SetProject(item().ProjectID) })
							}},
							button("home-retry-", locales.AgentMoveRetry, unavailable, func() { h.RetryDispatch(key) }),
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

// phoneProjectPicker chooses the project a task starts in, and leads to the list of projects and to a new one.
func phoneProjectPicker(cx *core.Scope, app *state.AppState, open *core.Signal[bool]) core.Node {
	h := app.Home
	query := core.NewSignal(cx, "")
	dismiss := func() { open.Set(false); query.Set("") }
	choose := func(id string) { h.SetProject(id); dismiss(); h.FocusDispatch.Set(true) }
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
		core.View{Children: []core.Node{core.Each(groups.Get, func(g state.HomeProjectGroup) string { return g.Key }, func(cx *core.Scope, group func() state.HomeProjectGroup, index func() int) core.Node {
			return phoneProjectGroup(cx, app, group, index, groups.Get, choose)
		})}},
		phone.Hairline(cx, 0),
		phone.ActionRow{TestID: "home-project-other", Icon: lucide.FolderPlus, Text: func() string { return locales.HomeOtherLocation(cx) }, OnPress: func() {
			dismiss()
			app.Shell.ComposeOpen.Set(false)
			app.NewWorkspaceOpen.Set(true)
		}},
		phone.Hairline(cx, 51),
		phone.ActionRow{TestID: "home-project-manage", Icon: lucide.Settings2, Text: func() string { return locales.HomeManageProjects(cx) }, Push: true, OnPress: func() {
			dismiss()
			app.Shell.ComposeOpen.Set(false)
			app.OpenProjects(state.ProjectsTabList)
		}},
	}}
}

func phoneProjectGroup(cx *core.Scope, app *state.AppState, group func() state.HomeProjectGroup, index func() int, all func() []state.HomeProjectGroup, choose func(string)) core.Node {
	key := group().Key
	title := func() string { return homeProjectGroupTitle(cx, group()) }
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
		core.View{Children: []core.Node{core.Each(func() []state.HomeProject { return group().Items }, func(e state.HomeProject) string { return e.Project.ID }, func(cx *core.Scope, item func() state.HomeProject, _ func() int) core.Node {
			return core.Group{phoneProjectRow(cx, app, item, choose), phone.Hairline(cx, 51)}
		})}},
	}}
}

// phoneProjectRow is a project: its name, and under it its folder and branch, with the lines changed in its own checkout.
func phoneProjectRow(cx *core.Scope, app *state.AppState, item func() state.HomeProject, choose func(string)) core.Node {
	h := app.Home
	colors := phone.ColorsOf(cx)
	id := item().Project.ID
	name := func() string { return nonEmptyStr(item().Project.Name, filepath.Base(item().Project.Path)) }
	selected := func() bool { p := h.Project(); return p != nil && p.ID == id }
	detail := func() string {
		out := []string{filepath.Base(filepath.Dir(item().Project.Path)) + "/" + filepath.Base(item().Project.Path)}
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

// phoneBranchPicker chooses the branch a task's own branch starts from.
func phoneBranchPicker(cx *core.Scope, app *state.AppState, open *core.Signal[bool]) core.Node {
	h := app.Home
	query := core.NewSignal(cx, "")
	dismiss := func() { open.Set(false); query.Set("") }
	choose := func(branch string) { h.SetBaseBranch(branch); dismiss(); h.FocusDispatch.Set(true) }
	return phone.Sheet{TestID: "home-branch-picker", Open: open.Get, OnClose: dismiss, Title: func() string { return locales.GitBaseBranch(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		branches, loading, failure := core.NewSignalFunc(cx, []string(nil), nil), core.NewSignal(cx, true), core.NewSignal(cx, "")
		h.LoadBranches(cx, func(list []string, err error) {
			if err != nil {
				failure.Set(err.Error())
			}
			branches.Set(list)
			loading.Set(false)
		})
		matches := func() []string { return matchBranches(branches.Get(), query.Get()) }
		base := func() string {
			if p := h.Project(); p != nil {
				return p.DefaultBranch
			}
			return ""
		}
		return core.Group{
			phoneSearch("home-branch-search", query, func() string { return locales.HomeBranchSearch(cx) }, func() {
				if list := core.Untracked(cx, matches); len(list) > 0 {
					choose(list[0])
				}
			}),
			phone.ActionRow{TestID: "home-branch-default", Icon: lucide.RotateCcw, Text: func() string { return locales.HomeBranchDefault(cx) }, Value: base, OnPress: func() { choose("") }},
			phone.Hairline(cx, 51),
			core.Show{When: func() bool { return loading.Get() || len(matches()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{MinHeight: core.Pt(48), JustifyContent: core.JustifyCenter, AlignItems: core.AlignStart, Padding: core.Symmetric(8, phone.Inset)}, Children: []core.Node{
					core.Show{When: loading.Get, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted} }, Else: func(cx *core.Scope) core.Node {
						return phone.Label(func() string { return nonEmptyStr(failure.Get(), locales.HomeNoBranches(cx)) }, phone.TypeBody, colors.Muted, 3)
					}},
				}}
			}},
			core.View{Children: []core.Node{core.Each(matches, func(b string) string { return b }, func(cx *core.Scope, b func() string, _ func() int) core.Node {
				name := b()
				return core.Group{phone.ActionRow{TestID: "home-branch-item-" + name, Icon: lucide.GitBranch, Text: b, Checked: func() bool { return name == h.BaseBranch() }, OnPress: func() { choose(name) }}, phone.Hairline(cx, 51)}
			})}},
		}
	})}}
}
