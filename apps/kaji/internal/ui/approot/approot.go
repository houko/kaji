// Package approot holds what the desktop app and the phone's app do alike at their root: they follow the user's preferences, open notifications and links, and run actions. It knows neither shell.
package approot

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// FollowPreferences keeps NSGo's appearance, language and theme in step with the user's choices. A plugin's color theme replaces the palette roles it names and takes precedence over look, the shell's own theme for a dark variant.
func FollowPreferences(cx *core.Scope, app *state.AppState, look func(variant string) *core.Theme) {
	cx.Effect(func() {
		switch app.AppearancePref.Get() {
		case "light":
			cx.SetAppearance(core.AppearanceLight)
		case "dark":
			cx.SetAppearance(core.AppearanceDark)
		default:
			cx.SetAppearance(core.AppearanceSystem)
		}
	})
	cx.Effect(func() {
		cx.SetLocale(app.LanguagePref.Get())
	})
	// The text size is the app's, not a window's: each window sets the same one, so it follows the setting whichever window stays open.
	cx.Effect(func() { cx.SetFontScale(cx.Env().SystemFontScale() * app.InterfaceScale()) })
	active := func() *core.Theme {
		if t := theme.PluginTheme(app.PluginTheme.Get(), app.Plugins.Get()); t != nil {
			return t
		}
		return look(app.Shell.ThemeVariant.Get())
	}
	// The first SetTheme runs during render so that the subtree built after it subscribes to the theme.
	cx.Untrack(func() { cx.SetTheme(active()) })
	cx.Effect(func() {
		t := active()
		cx.Untrack(func() { cx.SetTheme(t) })
	})
}

// OpenNotifications takes the user to what a pressed notification is about, with reveal bringing the page to the front, and answers the session from a notification's buttons and its reply. owner is false in a second window: every window hears a choice, and the one that showed the notification answers it.
func OpenNotifications(cx *core.Scope, app *state.AppState, owner bool, reveal func()) {
	cx.OnNotificationPress(func(id string) {
		if !owner {
			return
		}
		// The studio's orders open where the player is, also on the map.
		if strings.HasPrefix(id, "studio:") {
			app.Cloudflare.Leave(func() { app.OpenNotificationTarget(id, reveal) })
			return
		}
		app.OpenNotificationTarget(id, reveal)
	})
	cx.OnNotificationAction(func(r core.NotificationResponse) { app.AnswerNotificationAction(r, owner) })
}

// WatchLinks finishes the links that wait for a session or a host to load.
func WatchLinks(cx *core.Scope, app *state.AppState) {
	app.WatchPendingSessionLinks(cx)
	app.WatchDaemonUpdate(cx)
	app.WatchPendingPromptLinks(cx)
}

// OpenLinks handles kaji://pair?..., kaji://session/<id> and kaji://terminal/<workspace>/<id> deep links (paseo:// too), session links (kaji://h/<serverId>/session/<sessionId>) and prompt links, and takes what other apps share. desktop.OnOpenLinks and mobile.OnOpenLinks register into the same handler list, which hands every link to each handler: one registration serves both, where two opened each link twice.
func OpenLinks(cx *core.Scope, app *state.AppState) {
	desktop.OnOpenLinks(cx, func(links []string) {
		app.Cloudflare.Leave(func() {
			for _, u := range links {
				openLink(cx, app, u)
			}
		})
	})
	// Text, links and files shared from other apps wait in the share sheet (modals/share_target.go) until the user sends or discards them.
	app.Shares.Listen(cx)
}

func openLink(cx *core.Scope, app *state.AppState, u string) {
	// Prompt links (kaji://new?prompt=…, a session link with ?prompt=) open a draft and never send it.
	if link, err := state.ParsePromptLink(u); err != nil {
		app.NotifyError(state.PromptLinkErrorText(cx, err))
		return
	} else if link != nil {
		app.OpenPromptLink(*link)
		return
	}
	if link := state.ParseSessionDeepLink(u); link != nil {
		app.OpenSessionDeepLink(*link)
		return
	}
	if target := state.NotificationLinkTarget(u); target != "" {
		app.OpenNotificationTarget(target, func() {})
		return
	}
	if strings.Contains(u, "pair") {
		if err := app.AddHostFromPairing(u, ""); err == nil {
			app.NotifyInfo(locales.HostPairedFromLink(cx))
		} else {
			app.NotifyError(err.Error())
		}
	}
}
