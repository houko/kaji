// Package hostview is what the desktop and the compact layout both say about a host: its name, whether it answers, how loaded it is and what it runs short of. It imports neither layout; only PhonePressure is a view, built from the phone kit for the phone screens that share it.
package hostview

import (
	"cmp"
	"net/url"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Name is what a computer is called in a list.
func Name(h state.HostEntry) string {
	return cmp.Or(state.ReadableHostName(h.Name, h.URL), h.ID)
}

// Via is how a computer is reached.
func Via(cx *core.Scope, h state.HostEntry) string {
	switch {
	case h.IsLocal:
		return locales.HostLocal(cx)
	case h.Transport == state.HostTransportSSH:
		return "SSH"
	case h.Transport == protocol.SessionTransportTailscale:
		return "Tailscale"
	case h.Transport == state.HostTransportAnyTLS:
		return "AnyTLS"
	case h.OnLAN():
		return locales.PhSettingsLan(cx)
	}
	if u, err := url.Parse(h.URL); err == nil {
		return u.Hostname()
	}
	return ""
}

// Address is the address of h when another computer has the same name, which tells the two apart (tracked).
func Address(app *state.AppState, h state.HostEntry) string {
	name := Name(h)
	if !slices.ContainsFunc(app.Hosts.Get(), func(other state.HostEntry) bool { return other.ID != h.ID && Name(other) == name }) {
		return ""
	}
	if h.SSHTarget != "" {
		return h.SSHTarget
	}
	if h.Transport == state.HostTransportAnyTLS {
		return h.Address()
	}
	if u, err := url.Parse(h.URL); err == nil {
		return u.Host
	}
	return ""
}

// State is whether a computer answers.
type State struct {
	Online, Connecting bool
	// Since is when it stopped answering, zero when that is not known.
	Since time.Time
}

// StateOf reads the state of h: of the current computer from the connection, of another one from the session that keeps its workspaces listed (tracked).
func StateOf(app *state.AppState, h state.HostEntry) State {
	if h.ID == app.ActiveHostID.Get() {
		switch app.ConnStatus.Get() {
		case "connected":
			return State{Online: true}
		case "connecting":
			return State{Connecting: true}
		}
		return State{Since: app.LostAt.Get()}
	}
	remote, ok := app.RemoteSessions.Get()[h.ID]
	switch {
	case ok && remote.Status == state.RemoteOnline:
		return State{Online: true}
	case app.DialingHosts.Get()[h.ID]:
		return State{Connecting: true}
	case remote.Hub:
		// One that is polled was there when its last list came.
		return State{Since: remote.Fetched}
	}
	return State{Since: remote.Lost}
}

// Words says how a computer is: connected and how, connecting, or since when it is offline.
func Words(cx *core.Scope, app *state.AppState, h state.HostEntry, now time.Time) string {
	switch s := StateOf(app, h); {
	case s.Online:
		if via := Via(cx, h); via != "" {
			return locales.PhSettingsOn(cx, via)
		}
		return locales.HostConnected(cx)
	case s.Connecting:
		return locales.PhSettingsConnecting(cx)
	case h.ID == app.ActiveHostID.Get() && app.ActiveHostNeedsPairing():
		return locales.PhonePairAgain(cx)
	case !s.Since.IsZero():
		return locales.PhSettingsOff(cx, Since(cx, s.Since, now))
	}
	return locales.HomeHostOffline(cx)
}

// Since is at as a time of day, yesterday's time or a date, whichever says enough at now.
func Since(cx *core.Scope, at, now time.Time) string {
	at = at.In(now.Location())
	lang := i18n.WithHourCycle(cx, i18n.Language(cx))
	clock := i18n.FormatDate(lang, at, i18n.DateOptions{Skeleton: "jm"})
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch {
	case !at.Before(midnight):
		return clock
	case !at.Before(midnight.AddDate(0, 0, -1)):
		return locales.PhSettingsYesterday(cx, clock)
	}
	return i18n.FormatDate(lang, at, i18n.DateOptions{Skeleton: "MMMd"})
}

// Connect shows another computer, or dials the current one again.
func Connect(app *state.AppState, h state.HostEntry) {
	if h.ID == app.ActiveHostID.GetUntracked() {
		app.Reconnect()
		return
	}
	go app.ConnectHost(h)
}
