package sidebar

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Keep the main task in reach while a long list of subtasks scrolls independently.
func taskNavigator(cx *core.Scope, app *state.AppState) core.Node {
	family := app.Shell.TaskFamily
	return core.Show{When: func() bool { return family.Get().HasSubtasks() }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{
			TestID:    "task-family",
			Style:     core.Style{Borders: core.Edges{Top: 1}, Padding: core.Symmetric(7, 8), Gap: 2, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}} },
			Children: []core.Node{
				taskRow(cx, app, func() state.TaskEntry { return family.Get().Main }, true),
				core.Scroll{
					StyleFunc: func() core.Style { return core.Style{MaxHeight: core.Pt(min(250, cx.Env().Window().Height*0.32))} },
					Children: []core.Node{core.View{Children: []core.Node{
						taskGroup(cx, app, "working", locales.InboxWorking, func() []state.TaskEntry { return family.Get().Working }),
						taskGroup(cx, app, "completed", locales.SubagentStatusCompleted, func() []state.TaskEntry { return family.Get().Completed }),
					}}},
				},
			},
		}
	}}
}

func taskGroup(cx *core.Scope, app *state.AppState, id string, label func(*core.Scope) string, rows func() []state.TaskEntry) core.Node {
	colors := ui.ColorsOf(cx)
	key := "subtasks:" + id
	expanded := func() bool { return !app.Shell.SectionCollapsed(key) }
	return core.Show{When: func() bool { return len(rows()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "task-group-" + id, Children: []core.Node{
			motion.Button{
				TestID: "task-toggle-" + id, Expanded: expanded, LabelFunc: func() string { return label(cx) },
				OnPress: func(core.PressEvent) { app.Shell.ToggleSection(key) },
				Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(5, 7), CornerRadius: 6},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						if expanded() {
							return theme.Icon(lucide.ChevronDown, 12, colors.Faint)
						}
						return theme.Icon(lucide.ChevronRight, 12, colors.Faint)
					}),
					core.Text{ContentFunc: func() string { return strings.ToUpper(label(cx)) }, MaxLines: 1,
						Style:     core.Style{FontSize: 10.5, FontWeight: core.FontWeightSemibold, LetterSpacing: 0.4, FlexGrow: 1, FlexShrink: core.Shrink(1)},
						StyleFunc: theme.Colored(colors.Muted)},
					theme.Textf(func() string { return strconv.Itoa(len(rows())) }, 11, ui.Medium, colors.Muted),
				},
			},
			core.Show{When: expanded, Then: func(cx *core.Scope) core.Node {
				return core.EachFunc(rows, taskKey, equalTaskEntry, func(cx *core.Scope, item func() state.TaskEntry, _ func() int) core.Node {
					return taskRow(cx, app, item, false)
				})
			}},
		}}
	}}
}

func taskKey(t state.TaskEntry) string {
	if t.TranscriptID != "" {
		return "transcript-" + t.SessionID + "-" + t.TranscriptID
	}
	return "session-" + t.SessionID
}

func taskRow(cx *core.Scope, app *state.AppState, item func() state.TaskEntry, main bool) core.Node {
	colors := ui.ColorsOf(cx)
	id := taskKey(item())
	if main {
		id = "main"
	}
	selected := func() bool { return item().TranscriptID == "" && item().SessionID == app.SelectedSessionID.Get() }
	label := func() string {
		t := item()
		status := theme.AttentionLabel(cx, t.Kind)
		if t.Canceled {
			status = locales.SubagentStatusCanceled(cx)
		}
		if main {
			status = locales.DeliveryTask(cx) + " · " + status
		}
		if t.TranscriptID != "" {
			status = locales.ToolOpenSubagent(cx) + " · " + status
		}
		return t.Title + " · " + status
	}
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinWidth: core.Pt(0), CornerRadius: 7, Padding: core.Edges{Right: 4}},
		StyleFunc: func() core.Style {
			if selected() {
				return core.Style{Background: colors.Now().Selection}
			}
			return core.Style{}
		},
		Children: []core.Node{
			ui.Tooltip{
				TextFunc: label, Style: core.Style{MinWidth: core.Pt(0), FlexGrow: 1, FlexShrink: core.Shrink(1)},
				Trigger: motion.Button{
					TestID: "task-row-" + id, Selected: selected, LabelFunc: label,
					OnPress: func(core.PressEvent) { app.OpenTaskEntry(item()) },
					Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Height: core.Pt(29), Padding: core.Symmetric(0, 7), CornerRadius: 7, MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Dynamic(func(cx *core.Scope) core.Node {
							if main {
								return theme.Icon(lucide.Workflow, 14, colors.Accent)
							}
							kind := item().Kind
							return theme.Icon(theme.AttentionGlyph(kind), 12, func() core.Color { return theme.AttentionColor(kind, cx.Dark(), colors.Faint()) })
						}),
						core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 1,
							Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
							StyleFunc: func() core.Style {
								style := core.Style{Color: colors.Text()}
								if main || selected() {
									style.FontWeight = core.FontWeightSemibold
								}
								return style
							}},
						core.Show{When: func() bool { return item().TranscriptID != "" }, Then: func(cx *core.Scope) core.Node {
							return theme.Icon(lucide.ScrollText, 13, colors.Muted)
						}},
					},
				},
			},
			core.Show{When: func() bool { return item().TranscriptID == "" && !selected() }, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{
					TestID: "task-split-" + id, Icon: lucide.Columns2, Size: 22, IconSize: 13,
					LabelFunc: func() string { return locales.SessionSplitOpen(cx) + " · " + item().Title },
					OnPress: func() {
						app.ActivePane.Set(state.PaneChat)
						app.OpenSessionSplit(item().SessionID)
					},
				}
			}},
		},
	}
}
