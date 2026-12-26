package preferences

import (
	"net/url"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/settingsdata"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// SettingsHostAddressFrom returns the address of h when its name is shared by another computer.
func SettingsHostAddressFrom(h state.HostEntry) string {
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

// settingsHostWordsFrom formats how a computer is from its pre-resolved hostview.State.
func settingsHostWordsFrom(cx *core.Scope, app *state.AppState, h state.HostEntry, s hostview.State, active bool, now time.Time) string {
	switch {
	case s.Online:
		if via := hostview.Via(cx, h); via != "" {
			return locales.PhSettingsOn(cx, via)
		}
		return locales.HostConnected(cx)
	case s.Connecting:
		return locales.PhSettingsConnecting(cx)
	case active && app.ActiveHostNeedsPairing():
		return locales.PhonePairAgain(cx)
	case !s.Since.IsZero():
		return locales.PhSettingsOff(cx, hostview.Since(cx, s.Since, now))
	}
	return locales.HomeHostOffline(cx)
}

// SettingsHostRow is a computer in a card: its name and how it is, with a check mark on the one the app shows.
func SettingsHostRow(cx *core.Scope, app *state.AppState, idx *settingsdata.HostListIndex, id string, item func() state.HostEntry, push bool, press func()) core.Node {
	colors := phone.ColorsOf(cx)
	hostID := core.Untracked(cx, item).ID
	current := func() bool { return idx.IsActive(hostID) }
	name := core.NewMemo(cx, func() string { return hostview.Name(item()) }).Get
	hostState := idx.StateFor(cx, hostID)
	words := core.NewMemo(cx, func() string {
		h := item()
		st := hostState()
		var now time.Time
		if !st.Online && !st.Connecting && !st.Since.IsZero() {
			now = idx.Now.Get()
		}
		w := settingsHostWordsFrom(cx, app, h, st, current(), now)
		if dups := idx.DupNames.Get(); len(dups) > 0 {
			if _, ok := dups[name()]; ok {
				if address := SettingsHostAddressFrom(h); address != "" {
					return address + " · " + w
				}
			}
		}
		return w
	}).Get
	title := phone.Label(name, phone.TypeLabel, nil, 1)
	title.StyleFunc = func() core.Style {
		if current() {
			return core.Style{Color: colors.Text(), FontWeight: ui.Semibold}
		}
		return core.Style{Color: colors.Text()}
	}
	kids := []core.Node{
		core.View{Style: core.Style{Width: core.Pt(21), FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(lucide.Monitor, 21, colors.Muted)}},
		core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
			title,
			phone.Label(words, phone.TypeMeta, func() core.Color {
				if hostState().Online {
					return colors.Up()
				}
				return colors.Faint()
			}, 1),
		}},
		core.Show{When: func() bool { return hostState().Connecting }, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted} }, Else: func(*core.Scope) core.Node {
			return core.Show{When: current, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 20, colors.Text) }}
		}},
	}
	if push {
		kids = append(kids, phone.Push(cx))
	}
	return SettingsPress(cx, id, func() string { return name() + ", " + words() }, core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(60), Padding: core.Symmetric(8, phone.Inset)}, press, kids...)
}

// SettingsComputers is the card of the paired computers on the settings page. Another one becomes the current one, which opens its own page.
func SettingsComputers(cx *core.Scope, app *state.AppState) core.Node {
	idx := settingsdata.NewHostListIndex(cx, app)
	return phone.Card(cx, "settings-computers",
		core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID }, func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
			return SettingsHostRow(cx, app, idx, "settings-host-"+item().ID, item, false, func() {
				if h := item(); h.ID != app.ActiveHostID.GetUntracked() {
					hostview.Connect(app, h)
				} else {
					SettingsOpenDetail(app, SettingsHostPage+h.ID)
				}
			})
		}),
		phone.ActionRow{TestID: "settings-add-computer", Icon: lucide.Plus, Text: func() string { return locales.PhoneAddComputer(cx) }, OnPress: app.OpenAddHost},
	)
}
