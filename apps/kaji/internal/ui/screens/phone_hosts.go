package screens

import (
	"cmp"
	"maps"
	"net/url"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// settingsHostAddressFrom returns the address of h when its name is shared by another computer.
func settingsHostAddressFrom(h state.HostEntry) string {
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

type keyedHostState struct {
	sig  *core.Signal[hostview.State]
	refs int
}

// hostListIndex shares one MinuteClock, one O(N) duplicate-name set, one keyed per-host state dispatcher, and one O(1) active-host selector across every row of a paired-computers list.
type hostListIndex struct {
	scope     *core.Scope
	app       *state.AppState
	now       *core.Signal[time.Time]
	dupNames  *core.Memo[map[string]struct{}]
	isActive  func(string) bool
	stateSigs map[string]*keyedHostState
}

func resolveHostState(hostID, activeID, connStatus string, lostAt time.Time, remotes map[string]state.RemoteHost, dialing map[string]bool) hostview.State {
	if hostID == activeID {
		switch connStatus {
		case "connected":
			return hostview.State{Online: true}
		case "connecting":
			return hostview.State{Connecting: true}
		}
		return hostview.State{Since: lostAt}
	}
	remote, ok := remotes[hostID]
	switch {
	case ok && remote.Status == state.RemoteOnline:
		return hostview.State{Online: true}
	case dialing[hostID]:
		return hostview.State{Connecting: true}
	case remote.Hub:
		return hostview.State{Since: remote.Fetched}
	}
	return hostview.State{Since: remote.Lost}
}

func newHostListIndex(cx *core.Scope, app *state.AppState) *hostListIndex {
	dupNames := core.NewMemoFunc(cx, func() map[string]struct{} {
		hosts := app.Hosts.Get()
		if len(hosts) < 2 {
			return nil
		}
		seen := make(map[string]bool, len(hosts))
		var dups map[string]struct{}
		for _, h := range hosts {
			name := hostview.Name(h)
			if seen[name] {
				if dups == nil {
					dups = make(map[string]struct{}, 4)
				}
				dups[name] = struct{}{}
			} else {
				seen[name] = true
			}
		}
		return dups
	}, maps.Equal)
	idx := &hostListIndex{
		scope:     cx,
		app:       app,
		now:       usageview.MinuteClock(cx),
		dupNames:  dupNames,
		isActive:  core.NewSelector(cx, app.ActiveHostID.Get),
		stateSigs: make(map[string]*keyedHostState, 16),
	}
	// Single effect fans out host status changes only to the specific host row(s) whose hostview.State changed.
	cx.Effect(func() {
		activeID := app.ActiveHostID.Get()
		connStatus := app.ConnStatus.Get()
		lostAt := app.LostAt.Get()
		remotes := app.RemoteSessions.Get()
		dialing := app.DialingHosts.Get()
		for hostID, entry := range idx.stateSigs {
			next := resolveHostState(hostID, activeID, connStatus, lostAt, remotes, dialing)
			if entry.sig.GetUntracked() != next {
				entry.sig.Set(next)
			}
		}
	})
	return idx
}

func (idx *hostListIndex) stateFor(rowScope *core.Scope, hostID string) func() hostview.State {
	entry := idx.stateSigs[hostID]
	if entry == nil {
		initial := resolveHostState(
			hostID,
			idx.app.ActiveHostID.GetUntracked(),
			idx.app.ConnStatus.GetUntracked(),
			idx.app.LostAt.GetUntracked(),
			idx.app.RemoteSessions.GetUntracked(),
			idx.app.DialingHosts.GetUntracked(),
		)
		entry = &keyedHostState{sig: core.NewSignal(idx.scope, initial)}
		idx.stateSigs[hostID] = entry
	}
	entry.refs++
	rowScope.Cleanup(func() {
		entry.refs--
		if entry.refs == 0 && idx.stateSigs[hostID] == entry {
			delete(idx.stateSigs, hostID)
		}
	})
	return entry.sig.Get
}

// settingsHostRow is a computer in a card: its name and how it is, with a check mark on the one the app shows.
func settingsHostRow(cx *core.Scope, app *state.AppState, idx *hostListIndex, id string, item func() state.HostEntry, push bool, press func()) core.Node {
	colors := phone.ColorsOf(cx)
	hostID := core.Untracked(cx, item).ID
	current := func() bool { return idx.isActive(hostID) }
	name := core.NewMemo(cx, func() string { return hostview.Name(item()) }).Get
	hostState := idx.stateFor(cx, hostID)
	words := core.NewMemo(cx, func() string {
		h := item()
		st := hostState()
		var now time.Time
		if !st.Online && !st.Connecting && !st.Since.IsZero() {
			now = idx.now.Get()
		}
		w := settingsHostWordsFrom(cx, app, h, st, current(), now)
		if dups := idx.dupNames.Get(); len(dups) > 0 {
			if _, ok := dups[name()]; ok {
				if address := settingsHostAddressFrom(h); address != "" {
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
	return settingsPress(cx, id, func() string { return name() + ", " + words() }, core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(60), Padding: core.Symmetric(8, phone.Inset)}, press, kids...)
}

// settingsComputers is the card of the paired computers on the settings page. Another one becomes the current one, which opens its own page.
func settingsComputers(cx *core.Scope, app *state.AppState) core.Node {
	idx := newHostListIndex(cx, app)
	return phone.Card(cx, "settings-computers",
		core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID }, func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
			return settingsHostRow(cx, app, idx, "settings-host-"+item().ID, item, false, func() {
				if h := item(); h.ID != app.ActiveHostID.GetUntracked() {
					hostview.Connect(app, h)
				} else {
					settingsOpenDetail(app, settingsHostPage+h.ID)
				}
			})
		}),
		phone.ActionRow{TestID: "settings-add-computer", Icon: lucide.Plus, Text: func() string { return locales.PhoneAddComputer(cx) }, OnPress: app.OpenAddHost},
	)
}

// settingsHostScreen is a paired computer: how it is, its name, its address and machine, and what connects, sets up or removes it.
func settingsHostScreen(cx *core.Scope, app *state.AppState, id string) core.Node {
	colors := phone.ColorsOf(cx)
	now := usageview.MinuteClock(cx)
	back := phone.Back(cx, app)
	// The page keeps what it says while it slides away after the computer is removed.
	last := state.HostEntry{ID: id}
	host := func() state.HostEntry {
		for _, h := range app.Hosts.Get() {
			if h.ID == id {
				last = h
			}
		}
		return last
	}
	title := func() string { return hostview.Name(host()) }
	current := func() bool { return app.ActiveHostID.Get() == id }
	online := func() bool { return hostview.StateOf(app, host()).Online }
	connecting := func() bool { return hostview.StateOf(app, host()).Connecting }
	needsPairing := func() bool { return current() && app.ActiveHostNeedsPairing() }
	cx.Effect(func() {
		_ = app.ConnStatus.Get()
		cx.Untrack(app.Resources.RefreshHostMachines)
	})
	machine := func() string {
		switch hm, ok := app.Resources.Machines.Get()[id]; {
		case ok && hm.Status != nil:
			return usageview.MachineSummary(cx, *hm.Status)
		case ok && hm.NeedsUpdate:
			return locales.MachineNeedsUpdate(cx)
		}
		return ""
	}
	how := func() string {
		if needsPairing() && !connecting() {
			return locales.PhonePairNeeded(cx, title())
		}
		return hostview.Words(cx, app, host(), now.Get())
	}
	// Why the current computer does not answer, once it has been tried.
	why := func() string {
		if !current() || online() || connecting() {
			return ""
		}
		if needsPairing() {
			return app.ConnHelp.Get()
		}
		return cmp.Or(app.ConnHelp.Get(), locales.PhSettingsNoAnswer(cx, title()))
	}
	name := core.NewSignal(cx, core.Untracked(cx, title))
	removing := core.NewSignal(cx, false)
	return core.View{TestID: "settings-host", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, title, back, nil),
		phone.Column("settings-host-list", core.View{Style: core.Style{Gap: 12, Padding: core.Edges{Top: 2, Bottom: 16}}, Children: []core.Node{
			settingsCard(cx,
				settingsLine{Icon: lucide.Monitor, Title: how, Detail: why, End: core.Show{When: connecting, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted} }}},
				core.Show{When: func() bool { return !needsPairing() && !(current() && (connecting() || online())) }, Then: func(cx *core.Scope) core.Node {
					return settingsLine{TestID: "settings-host-connect", Accent: true, Icon: lucide.Plug, Title: func() string {
						if current() {
							return locales.PhoneReconnect(cx)
						}
						return locales.HostConnect(cx)
					}, OnPress: func() { hostview.Connect(app, core.Untracked(cx, host)) }}
				}},
				core.Show{When: needsPairing, Then: func(cx *core.Scope) core.Node {
					return settingsLine{TestID: "settings-host-pair", Accent: true, Icon: lucide.QrCode, Title: func() string { return locales.PhonePairAgain(cx) }, OnPress: app.OpenAddHost}
				}},
			),
			settingsCard(cx,
				core.Show{When: func() bool { return !host().IsLocal }, Then: func(cx *core.Scope) core.Node {
					return settingsLine{Title: func() string { return locales.ProjectsName(cx) }, Below: []core.Node{ui.Input{TestID: "settings-host-name", Value: name.Get, OnChange: func(v string) { name.Set(v); app.RenameHost(id, v) }, LabelFunc: func() string { return locales.ProjectsName(cx) }, Style: core.Style{Width: core.Pct(100), MinHeight: core.Pt(phone.Target), FontSize: 16}.Merge(phone.Rounded(phone.RadiusButton))}}}
				}},
				core.Show{When: func() bool { return host().SSHTarget != "" || host().URL != "" }, Then: func(cx *core.Scope) core.Node {
					return settingsLine{Title: func() string { return locales.PhSettingsAddress(cx) }, Detail: func() string { return cmp.Or(host().SSHTarget, host().Address()) }}
				}},
				core.Show{When: func() bool { return machine() != "" }, Then: func(cx *core.Scope) core.Node {
					return settingsLine{Title: func() string { return locales.UsageTabResources(cx) }, Detail: func() string { return strings.TrimSpace(machine()) }}
				}},
			),
			core.Show{When: func() bool { return host().Transport == state.HostTransportSSH }, Then: func(cx *core.Scope) core.Node {
				return settingsCard(cx, settingsLine{TestID: "host-ssh-setup-" + id, Icon: lucide.Download, Title: func() string { return locales.HostSetupInstall(cx) }, OnPress: func() { app.OpenSSHSetup(id) }})
			}},
			core.Show{When: func() bool { return !host().IsLocal }, Then: func(cx *core.Scope) core.Node {
				return settingsCard(cx, settingsLine{TestID: "settings-host-remove", Icon: lucide.Trash, Danger: true, Title: func() string { return locales.PhSettingsRemove(cx) }, OnPress: func() { removing.Set(true) }})
			}},
		}}),
		phone.Sheet{TestID: "settings-host-remove-sheet", Open: removing.Get, OnClose: func() { removing.Set(false) }, Title: title, Children: []core.Node{
			core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset, Bottom: 16}}, Children: []core.Node{
				phone.DangerAction(cx, "settings-host-remove-confirm", func() string { return locales.PhSettingsRemove(cx) }, nil, func() {
					removing.Set(false)
					back()
					app.RemoveHost(id)
				}),
				phone.Button{TestID: "settings-host-remove-cancel", Text: func() string { return locales.ActionCancel(cx) }, OnPress: func() { removing.Set(false) }},
			}},
		}},
	}}
}

// PhoneHosts lists the paired computers over any page while ShellUIState.HostsOpen, and adds one.
func PhoneHosts(cx *core.Scope, app *state.AppState) core.Node {
	open := app.Shell.HostsOpen
	// A computer paired before its name was read this way keeps a container's ID, which every page would show.
	if cx.Env().Idiom() == core.IdiomPhone {
		cx.Effect(func() {
			for _, h := range app.Hosts.Get() {
				if name := state.ReadableHostName(h.Name, h.URL); !h.IsLocal && name != h.Name {
					cx.Untrack(func() { app.RenameHost(h.ID, name) })
					return
				}
			}
		})
	}
	idx := newHostListIndex(cx, app)
	return phone.Sheet{TestID: "hosts-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: func() string { return locales.PhoneComputers(cx) }, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.Edges{Top: 4, Bottom: 16}}, Children: []core.Node{phone.Card(cx, "",
			core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID }, func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
				return settingsHostRow(cx, app, idx, "home-host-"+item().ID, item, false, func() {
					h := item()
					open.Set(false)
					if h.ID != app.ActiveHostID.GetUntracked() || !core.Untracked(cx, func() bool { return hostview.StateOf(app, h).Online }) {
						hostview.Connect(app, h)
					}
				})
			}),
			phone.ActionRow{TestID: "hosts-add", Icon: lucide.Plus, Text: func() string { return locales.PhoneAddComputer(cx) }, OnPress: func() { open.Set(false); app.OpenAddHost() }},
		)}},
	}}
}

// PhoneNoHost is the phone without a computer it reads from: the saved ones, and what pairs another. The camera comes first, as a code on the computer's screen is all it takes.
func PhoneNoHost(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	saved := func() bool { return len(app.Hosts.Get()) > 0 }
	paste := func() { app.AddHostOpen.Set(true) }
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		return core.View{TestID: "campus-pair", Style: phone.Fill, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
			core.View{Style: core.Style{MinHeight: core.Pt(58), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, phone.Inset), FlexShrink: core.NoShrink}, Children: []core.Node{
				core.Text{Role: core.RoleHeader, ContentFunc: func() string { return locales.PhoneComputers(cx) }, Style: phone.TypeTitle, StyleFunc: theme.Colored(colors.Text)},
			}},
			core.Show{When: saved, Then: func(cx *core.Scope) core.Node {
				idx := newHostListIndex(cx, app)
				return phone.Column("campus-hosts", phone.Card(cx, "", core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID }, func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
					return settingsHostRow(cx, app, idx, "connect-"+item().ID, item, true, func() { hostview.Connect(app, item()) })
				})))
			}, Else: func(cx *core.Scope) core.Node {
				return core.View{Style: phone.Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 16, Padding: core.All(32)}), Children: []core.Node{
					theme.Icon(lucide.MonitorSmartphone, 56, colors.Faint),
					phone.Label(func() string {
						return locales.PhSettingsWhereCode(cx, strings.Join([]string{locales.NavSettings(cx), locales.SettingsHosts(cx), locales.HostPair(cx)}, " › "))
					}, phone.TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(300)}), colors.Muted, 0),
				}}
			}},
			core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset, Bottom: 16}, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{
				core.Show{When: cx.Env().CanScanCode, Then: func(cx *core.Scope) core.Node {
					return core.Group{
						phone.Button{TestID: "campus-scan-host", Kind: phone.Primary, Icon: lucide.QrCode, Text: func() string { return locales.SettingsPairingScan(cx) }, OnPress: app.OpenAddHost},
						phone.Button{TestID: "campus-add-host", Kind: phone.Plain, Text: func() string { return locales.PhonePairingLink(cx) }, OnPress: paste},
					}
				}, Else: func(cx *core.Scope) core.Node {
					return phone.Button{TestID: "campus-add-host", Kind: phone.Primary, Icon: lucide.Link, Text: func() string { return locales.PhonePairingLink(cx) }, OnPress: paste}
				}},
			}},
		}}
	})
}
