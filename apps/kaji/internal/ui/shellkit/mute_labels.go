package shellkit

import (
	"fmt"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Notification mute (Alma tab mute, Amp thread mute) ---

// MuteMenu is the mute entry of a workspace row's or a session tab's menu: Unmute while muted, else a submenu of mute lengths headed by what mute does, which is what sets it apart from snooze. Each choice's end is taken when it is chosen.
func MuteMenu(cx *core.Scope, testID string, muted func() bool, set func(muted bool, until *time.Time)) core.Node {
	return core.Show{
		When: muted,
		Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{
				TestID:   testID + "-off",
				TextFunc: func() string { return locales.WorkspaceUnmute(cx) },
				Icon:     lucide.BellRing,
				OnSelect: func() { set(false, nil) },
			}
		},
		Else: func(cx *core.Scope) core.Node {
			choice := func(id string, label func(*core.Scope) string) core.Node {
				return motion.MenuItem{
					TestID:   testID + "-" + id,
					TextFunc: func() string { return label(cx) },
					OnSelect: func() {
						for _, p := range state.MutePresets(time.Now()) {
							if p.ID == id {
								set(true, p.Until)
							}
						}
					},
				}
			}
			return motion.Submenu{
				TestID: testID,
				Text:   locales.WorkspaceMute(cx),
				Icon:   lucide.BellOff,
				Back:   locales.ShellBack(cx),
				Children: []core.Node{
					ui.MenuLabel{Text: locales.MuteHint(cx)},
					choice(state.MuteOneHour, locales.MuteOneHour),
					choice(state.MuteTomorrow, locales.MuteTomorrow),
					choice(state.MuteAlways, locales.MuteAlways),
				},
			}
		},
	}
}

// MutedGlyph marks a muted workspace or session with a bell-off icon whose tooltip says until when.
func MutedGlyph(cx *core.Scope, testID string, until func() *time.Time) core.Node {
	colors := ui.ColorsOf(cx)
	return ui.Tooltip{
		TestID: testID,
		TextFunc: func() string {
			if t := until(); t != nil {
				return locales.MutedUntil(cx, MuteEndLabel(cx, *t, time.Now()))
			}
			return locales.MutedLabel(cx)
		},
		Style:   core.Style{FlexShrink: core.NoShrink},
		Trigger: theme.Icon(lucide.BellOff, 11, colors.Faint),
	}
}

// MuteEndLabel names a mute's end as the snooze menu names a wake time: a clock time today, "Tomorrow 09:00", or a date and time.
func MuteEndLabel(cx *core.Scope, t, now time.Time) string {
	t = t.In(now.Location())
	clock := t.Format("15:04")
	switch state.SnoozeWakeKind(t, now) {
	case state.WakeToday:
		return clock
	case state.WakeTomorrow:
		return locales.InboxWakeTomorrow(cx, clock)
	}
	return locales.InboxWakeDate(cx, fmt.Sprint(int(t.Month())), fmt.Sprint(t.Day()), clock)
}

// --- Labels (Amp thread labels: clicking one filters) ---

// LabelChips shows a workspace's labels as small tinted chips; pressing one filters the sidebar by it.
func LabelChips(cx *core.Scope, app *state.AppState, testPrefix string, labels func() []protocol.WorkspaceLabel) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4, MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Each(labels, func(l protocol.WorkspaceLabel) string { return l.ID },
				func(cx *core.Scope, item func() protocol.WorkspaceLabel, _ func() int) core.Node {
					return labelChip(cx, app, testPrefix+item().ID, item)
				}),
		},
	}
}

func labelChip(cx *core.Scope, app *state.AppState, testID string, item func() protocol.WorkspaceLabel) core.Node {
	return motion.Button{
		TestID:    testID,
		LabelFunc: func() string { return item().Name },
		OnPress:   func(core.PressEvent) { app.FilterByLabel(item().ID) },
		Style:     core.Style{Padding: core.Symmetric(1, 6), CornerRadius: 999, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			c := item().Color
			return core.Style{Background: theme.IdentityTint(c, cx.Dark()), Color: theme.IdentityForeground(c, cx.Dark())}
		},
		Children: []core.Node{
			core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium}},
		},
	}
}

// LabelFilterChip shows the label the sidebar is filtered by, with a button that clears the filter.
func LabelFilterChip(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{
		When: func() bool { _, ok := app.SelectedLabel(); return ok },
		Then: func(cx *core.Scope) core.Node {
			label := func() protocol.WorkspaceLabel { l, _ := app.SelectedLabel(); return l }
			return core.View{
				TestID: "sidebar-label-filter",
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					AlignSelf:    core.AlignStart,
					Gap:          4,
					Padding:      core.Edges{Top: 2, Right: 2, Bottom: 2, Left: 8},
					Margin:       core.Edges{Left: 10, Bottom: 4},
					CornerRadius: 999,
					FlexShrink:   core.NoShrink,
				},
				StyleFunc: func() core.Style {
					c := label().Color
					return core.Style{Background: theme.IdentityTint(c, cx.Dark()), Color: theme.IdentityForeground(c, cx.Dark())}
				},
				Children: []core.Node{
					theme.Icon(lucide.Tag, 11, theme.Inherited),
					core.Text{ContentFunc: func() string { return label().Name }, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium}},
					motion.IconButton{
						TestID:    "sidebar-label-filter-clear",
						Icon:      lucide.X,
						Size:      18,
						LabelFunc: func() string { return locales.SidebarClearLabelFilter(cx) },
						OnPress:   func() { app.FilterByLabel("") },
					},
				},
			}
		},
	}
}

// --- Workspace tint (Amp thread colour) ---

// ColorMenu is the Color submenu of a workspace row's menu: none or one of the palette colours, each with its swatch.
func ColorMenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	id := core.Untracked(cx, item).ID
	choice := func(token string, label func(*core.Scope) string) core.Node {
		var swatch core.Node
		if token != "" {
			swatch = core.View{Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), CornerRadius: 6, Background: theme.IdentityFill(token), FlexShrink: core.NoShrink}}
		}
		name := token
		if name == "" {
			name = "none"
		}
		return motion.MenuItem{
			TestID:   "ws-color-" + name + "-" + id,
			TextFunc: func() string { return label(cx) },
			Leading:  swatch,
			Checked:  func() bool { return item().Color == token },
			OnSelect: func() { app.SetWorkspaceColor(id, token) },
		}
	}
	children := []core.Node{choice("", locales.WorkspaceColorNone), ui.MenuSeparator{}}
	for _, token := range protocol.ColorTokens {
		children = append(children, choice(token, ColorName(token)))
	}
	return motion.Submenu{
		TestID:   "ws-menu-color-" + id,
		Text:     locales.WorkspaceColor(cx),
		Icon:     lucide.Palette,
		Back:     locales.ShellBack(cx),
		Children: children,
	}
}

// ColorName is a palette colour's localized name.
func ColorName(token string) func(*core.Scope) string {
	switch token {
	case "violet":
		return locales.ColorViolet
	case "sky":
		return locales.ColorSky
	case "emerald":
		return locales.ColorEmerald
	case "orange":
		return locales.ColorOrange
	case "pink":
		return locales.ColorPink
	case "teal":
		return locales.ColorTeal
	case "red":
		return locales.ColorRed
	case "amber":
		return locales.ColorAmber
	case "blue":
		return locales.ColorBlue
	}
	return locales.ColorIndigo
}

// TintBar is the slim bar in a workspace's tint at the start of its header; nothing while the workspace has no tint.
func TintBar(cx *core.Scope, testID string, tint func() string) core.Node {
	return core.Show{
		When: func() bool { return tint() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID:    testID,
				Style:     core.Style{Width: core.Pt(4), Height: core.Pt(18), CornerRadius: 2, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{Background: theme.IdentityFill(tint())} },
			}
		},
	}
}
