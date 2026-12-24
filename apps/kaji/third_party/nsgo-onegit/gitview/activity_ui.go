package gitview

import (
	"fmt"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// activityDialog holds the Activity Manager modal state.
type activityDialog struct {
	open     bool
	selected uint64
}

// openActivityDialog opens the Activity Manager and selects the newest entry.
func (v *View) openActivityDialog() {
	v.activityUI.open = true
	if entries := v.activity.Entries(); len(entries) > 0 && v.activityUI.selected == 0 {
		v.activityUI.selected = entries[0].ID
	}
	v.invalidate()
}

// activityDialogView displays active and recent Git operations with their
// captured command output, Cancel button for active ops, and Clear action.
func (v *View) activityDialogView(cx *core.Scope) core.Node {
	d := &v.activityUI
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 680, height: 480, testID: "activity-dialog",
		title:       func() string { return v.text("activity_title") },
		description: func() string { return v.text("activity_description") },
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{v.dynamic(func(cx *core.Scope) core.Node {
				colors := ui.ColorsOf(cx)
				entries := v.activity.Entries()
				if len(entries) == 0 {
					return centered(muted(cx, v.text("activity_empty"), 13))
				}
				var current *ActivityEntry
				for i := range entries {
					if entries[i].ID == d.selected {
						current = &entries[i]
						break
					}
				}
				if current == nil {
					current = &entries[0]
					d.selected = current.ID
				}
				var rows []core.Node
				for _, entry := range entries {
					e := entry
					selected := e.ID == current.ID
					var glyph core.Node
					switch e.Status {
					case ActivityRunning:
						glyph = spinner(13)
					case ActivityOK:
						glyph = tintedIcon(lucide.Check, 13, colors.Up)
					case ActivityCancelled:
						glyph = tintedIcon(lucide.X, 13, colors.Muted)
					default:
						glyph = tintedIcon(lucide.TriangleAlert, 13, colors.Danger)
					}
					meta := e.StartTime.Local().Format("15:04:05")
					if e.Status != ActivityRunning {
						meta += " · " + formatDuration(e.Duration)
					}
					title := line(e.Summary, 12.5, ui.Medium, colors.Text)
					sub := line(v.worktreeName(e.RepoPath)+" · "+meta, 11, ui.Regular, colors.Muted)
					info := column(1, title, sub)
					info.Style.FlexGrow, info.Style.FlexShrink, info.Style.MinWidth = 1, core.Shrink(1), core.Pt(0)
					rowChildren := []core.Node{glyph, info}
					if e.Status == ActivityRunning {
						rowChildren = append(rowChildren, ui.Button{
							Text: v.text("cancel"), Variant: ui.ButtonGhost, Size: ui.SizeSmall,
							TestID: "activity-cancel-" + strconv.FormatUint(e.ID, 10),
							OnPress: func() {
								v.activity.Cancel(e.ID)
								v.invalidate()
							},
						})
					}
					item := core.View{Role: core.RoleButton, Label: e.Summary, Selected: func() bool { return selected },
						TestID: "activity-entry-" + strconv.FormatUint(e.ID, 10),
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8,
							Padding: core.Symmetric(6, 8), CornerRadius: 6, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							return core.Style{
								Hover:    &core.Style{Background: colors.Hover()},
								Selected: &core.Style{Background: ui.Alpha(colors.Accent(), 0.14)},
							}
						},
						OnPress: func(core.PressEvent) {
							d.selected = e.ID
							v.invalidate()
						},
						Children: rowChildren}
					rows = append(rows, item)
				}
				listPane := ui.ScrollView{
					Style:        core.Style{Width: core.Pt(250), FlexShrink: core.NoShrink, MinHeight: core.Pt(0)},
					ContentStyle: core.Style{Gap: 2, Padding: core.All(4)},
					Children:     rows,
				}
				outText := current.Output
				if outText == "" {
					if current.Status == ActivityRunning {
						outText = v.text("activity_running")
					} else {
						outText = v.text("activity_no_output")
					}
				}
				outputView := core.View{
					Style: ui.FillRest.Merge(core.Style{CornerRadius: 6, BorderWidth: 1, Overflow: core.Hidden}),
					StyleFunc: func() core.Style {
						return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
					},
					Children: []core.Node{ui.ScrollView{
						Style:        ui.FillRest,
						ContentStyle: core.Style{Padding: core.All(8)},
						Children: []core.Node{core.Text{
							Content: outText, Selectable: core.SelectableOn, TestID: "activity-output",
							Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}, StyleFunc: textStyle(colors.Text),
						}},
					}},
				}
				return core.View{Style: ui.FillRest.Merge(core.Style{Direction: core.Row, Gap: 10}), Children: []core.Node{listPane, outputView}}
			})}
		},
		actions: func(cx *core.Scope) []core.Node {
			clearBtn := ui.Button{Text: v.text("activity_clear"), Variant: ui.ButtonSecondary, TestID: "activity-clear",
				OnPress: func() {
					v.activity.Clear()
					d.selected = 0
					v.invalidate()
				}}
			closeBtn := ui.Button{Text: v.text("close_details"), Variant: ui.ButtonPrimary, TestID: "close", OnPress: v.closeDialog(&d.open)}
			return []core.Node{clearBtn, core.Spacer(), closeBtn}
		}})
}

func formatDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}
