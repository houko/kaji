//go:build !js

package screens

import (
	"context"
	"errors"

	"github.com/nsgo-dev/nsgo-cloudflare/session"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// cloudflareSignIn asks for an API token and tries it before it is kept. The library's console.SignIn replaces this file: https://github.com/nsgo-dev/nsgo-cloudflare/pull/28
func cloudflareSignIn(cx *core.Scope, app *state.AppState) core.Node {
	login := app.Cloudflare.Login
	token, busy := core.NewSignal(cx, ""), core.NewSignal(cx, false)
	problem := core.NewSignal[error](cx, nil)
	valid := func() bool { return session.Credentials{Token: token.Get()}.Trimmed().Valid() }
	connect := func() {
		if busy.GetUntracked() || !core.Untracked(cx, valid) {
			return
		}
		busy.Set(true)
		problem.Set(nil)
		typed := token.GetUntracked()
		var ctx context.Context
		cx.Run(func() { ctx = cx.Context() })
		go func() {
			ses, c, err := login.Try(ctx, typed)
			// A page closed meanwhile drops this.
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					problem.Set(err)
					return
				}
				login.SignedIn(ses, c)
			})
		}()
	}
	label := func() string { return locales.CloudflareToken(cx) }
	text := func() string { return locales.HostConnect(cx) }
	create := func() string { return locales.CloudflareCreateToken(cx) }
	openForm := func() { cx.OpenURL(state.CloudflareTokenURL(), nil) }
	off := func() bool { return !valid() }
	why := func(style core.Style, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return problem.Get() != nil }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "cloudflare-problem", Role: core.RoleAlert, ContentFunc: func() string { return cloudflareProblem(cx, problem.Get()) }, Style: style, StyleFunc: theme.Colored(tint)}
		}}
	}
	return core.Scroll{Style: phone.Fill, Behavior: phone.Typing, Children: []core.Node{
		core.View{TestID: "cloudflare-sign-in", Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(360), AlignSelf: core.AlignCenter, Gap: 12, Padding: core.Symmetric(32, phone.Inset)}, Children: []core.Node{
			core.Show{When: app.CompactLayout.Get, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{phone.Field{TestID: "cloudflare-token", Placeholder: label, Value: token.Get, OnChange: token.Set, OnSubmit: connect, Exact: true, Masked: true}}},
					why(phone.TypeBody, phone.ColorsOf(cx).Danger),
					phone.Button{TestID: "cloudflare-connect", Kind: phone.Primary, Text: text, Busy: busy.Get, Disabled: off, OnPress: connect},
					phone.TextAction(cx, "cloudflare-create-token", create, openForm),
				}
			}, Else: func(cx *core.Scope) core.Node {
				colors := ui.ColorsOf(cx)
				return core.Group{
					theme.Textf(label, 13, ui.Semibold, colors.Text),
					motion.Input{TestID: "cloudflare-token", LabelFunc: label, Value: token.Get, OnChange: token.Set, OnSubmit: func(string) { connect() }, SubmitBehavior: core.SubmitBehaviorSubmit, AutoFocus: true, Masked: true, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone},
					why(core.Style{FontSize: 13, LineHeight: 19}, colors.Danger),
					motion.Action{TestID: "cloudflare-connect", Variant: ui.ButtonPrimary, TextFunc: text, Busy: busy.Get, Disabled: off, OnPress: connect},
					motion.Action{TestID: "cloudflare-create-token", Variant: ui.ButtonGhost, Icon: lucide.ExternalLink, TextFunc: create, OnPress: openForm},
				}
			}},
		}},
	}}
}

// cloudflareProblem says why a sign-in failed. The error itself can hold the request with the token in it, so only this text leaves the page's memory.
func cloudflareProblem(cx *core.Scope, err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, state.ErrCloudflareNoAccount):
		return locales.CloudflareNoAccount(cx)
	case session.KindOf(err) == session.KindSignedOut:
		return locales.CloudflareRefused(cx)
	case session.KindOf(err) == session.KindOffline:
		return locales.CloudflareUnreachable(cx, session.Message(err))
	}
	return session.Message(err)
}
