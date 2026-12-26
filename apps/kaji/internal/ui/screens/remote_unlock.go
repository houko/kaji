package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// remoteUnlock covers the picture with the locked computer's question for an account, while it has one.
func remoteUnlock(cx *core.Scope, app *state.AppState) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		u := app.RemoteDesktop.Unlock.Get()
		if u == nil {
			return nil
		}
		return core.Untracked(cx, func() core.Node { return remoteUnlockCard(cx, app, *u) })
	})
}

func remoteUnlockCard(cx *core.Scope, app *state.AppState, u state.RemoteUnlock) core.Node {
	rd := app.RemoteDesktop
	user, password := core.NewSignal(cx, rd.UnlockUser()), core.NewSignal(cx, "")
	needsName := u.NeedUser && user.GetUntracked() == ""
	submit := func() { rd.AnswerUnlock(user.GetUntracked(), password.GetUntracked()) }
	incomplete := func() bool { return password.Get() == "" || u.NeedUser && user.Get() == "" }
	text := func() core.Color { return remoteTheme(cx).Text }
	dim := func() core.Color { return remoteTheme(cx).Dim }

	children := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
			theme.Icon(lucide.Lock, 18, dim),
			core.Text{ContentFunc: func() string { return locales.RemoteDesktopLocked(cx, app.ActiveHostName()) }, Style: core.Style{FlexShrink: core.Shrink(1), FontSize: 15, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(text)},
		}},
		theme.Textf(func() string { return locales.RemoteDesktopUnlockHint(cx) }, 12.5, ui.Regular, dim),
	}
	if u.Refused {
		children = append(children, core.View{TestID: "remote-unlock-refused", LiveRegion: core.LiveRegionAssertive, Children: []core.Node{
			theme.Textf(func() string { return locales.RemoteDesktopUnlockRefused(cx) }, 12.5, ui.Medium, func() core.Color { return remoteTheme(cx).Danger }),
		}})
	}
	if u.NeedUser {
		children = append(children, motion.Input{
			TestID: "remote-unlock-user", Value: user.Get, OnChange: user.Set, AutoFocus: needsName, NoAutoCorrect: true,
			PlaceholderFunc: func() string { return locales.RemoteDesktopUnlockUser(cx) }, LabelFunc: func() string { return locales.RemoteDesktopUnlockUser(cx) },
			OnSubmit: func(string) { submit() },
		})
	}
	children = append(children,
		motion.Input{
			TestID: "remote-unlock-password", Value: password.Get, OnChange: password.Set, Masked: true, AutoFocus: !needsName, NoAutoCorrect: true,
			PlaceholderFunc: func() string { return locales.RemoteDesktopUnlockPassword(cx) }, LabelFunc: func() string { return locales.RemoteDesktopUnlockPassword(cx) },
			OnSubmit: func(string) { submit() },
		},
		core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Margin: core.Edges{Top: 4}}, Children: []core.Node{
			motion.Action{TestID: "remote-unlock-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: rd.CancelUnlock},
			motion.Action{TestID: "remote-unlock-submit", TextFunc: func() string { return locales.RemoteDesktopUnlock(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Disabled: incomplete, OnPress: submit},
		}},
	)
	return core.View{
		Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(16), Background: core.RGBA(0x000000, 0.45), CornerRadius: 10},
		Children: []core.Node{core.View{
			TestID: "remote-unlock",
			StyleFunc: func() core.Style {
				c := remoteTheme(cx)
				return core.Style{Width: core.Pct(100), MaxWidth: core.Pt(340), Gap: 10, Padding: core.All(18), CornerRadius: 16, Background: c.Capsule, BorderWidth: 1, BorderColor: c.CapsuleBorder,
					Shadows: []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 20, Color: c.CapsuleShadow}}}
			},
			Children: children,
		}},
	}
}
