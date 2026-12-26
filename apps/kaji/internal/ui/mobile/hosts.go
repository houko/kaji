package mobile

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	mobilepages "github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile/pages"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// hostsTab is the Hosts tab: every computer the app knows with its live load.
func hostsTab(cx *core.Scope, app *state.AppState) core.Node {
	// A page over the tab hides it, and so does the compose page.
	app.Nodes.Watch(cx, func() bool {
		sh := app.Shell
		return sh.MobileTab() == state.MobileTabHosts && (len(sh.PhoneRoutes()) == 0 || sh.PhoneColumns.Get()) && !sh.ComposeOpen.Get()
	})
	nodes := core.NewMemoFunc(cx, func() []state.Node { return hostOrder(app.Nodes.List(), app.ActiveHostID.Get()) }, nil).Get
	some := core.NewMemo(cx, func() bool { return len(nodes()) > 0 }).Get
	add := func() string { return locales.PhoneAddComputer(cx) }
	return phone.TabPage(cx, func(cx *core.Scope) core.Node {
		list := phone.Column("hosts-list", core.Show{When: some, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				core.Text{TestID: "hosts-online", ContentFunc: func() string {
					online := 0
					for _, n := range nodes() {
						if hostOnline(n) {
							online++
						}
					}
					return locales.PhHostsOnline(cx, strconv.Itoa(online), strconv.Itoa(len(nodes())))
				}, Style: phone.TypeMeta.Merge(core.Style{Padding: core.Symmetric(0, phone.Inset)}), StyleFunc: func() core.Style { return core.Style{Color: phone.ColorsOf(cx).Muted()} }},
				core.Show{When: func() bool { return hostview.PressureShown(app) }, Then: func(cx *core.Scope) core.Node { return mobilepages.PhonePressure(cx, app) }},
				phone.Pad(12, core.Each(nodes, func(n state.Node) string { return n.ID }, func(cx *core.Scope, item func() state.Node, _ func() int) core.Node {
					return hostCard(cx, app, item)
				})),
				phone.Card(cx, "", phone.ActionRow{TestID: "hosts-tab-add", Icon: lucide.Plus, Text: add, OnPress: app.OpenAddHost}),
			}}
		}, Else: func(cx *core.Scope) core.Node {
			return core.Group{
				// A computer that is dialed and not saved yet is worth a word before the page calls itself empty.
				phone.Unreached(cx, app),
				phone.Empty(cx, "hosts-empty", lucide.Server, func() string { return locales.PhHostsEmpty(cx) }, func() string { return locales.PhHostsEmptyDetail(cx) },
					phone.Button{TestID: "hosts-tab-add", Kind: phone.Primary, Icon: lucide.Plus, Text: add, OnPress: app.OpenAddHost}),
			}
		}})
		list.OnRefresh = app.Nodes.Refresh
		list = phone.KeepOffset(cx, list)
		return core.View{TestID: "hosts-surface", Style: phone.Fill, Children: []core.Node{
			phone.TabHeader(cx, app, func() string { return locales.SettingsHosts(cx) }), list,
		}}
	})
}

// hostOrder puts the current host first and leaves the others in their order, so a card never moves because its computer comes or goes.
func hostOrder(nodes []state.Node, current string) []state.Node {
	i := slices.IndexFunc(nodes, func(n state.Node) bool { return n.ID == current })
	if i <= 0 {
		return nodes
	}
	return slices.Concat(nodes[i:i+1], nodes[:i], nodes[i+1:])
}

// hostOnline reports whether the computer of n answers.
func hostOnline(n state.Node) bool {
	return n.Phase == state.NodeActive || n.Phase == state.NodeDraining || n.Status != nil
}

// savedHost is the paired computer with id, false for one that only the current host links to (tracked).
func savedHost(app *state.AppState, id string) (state.HostEntry, bool) {
	hosts := app.Hosts.Get()
	if i := slices.IndexFunc(hosts, func(h state.HostEntry) bool { return h.ID == id }); i >= 0 {
		return hosts[i], true
	}
	return state.HostEntry{}, false
}

// hostWords returns what the computer of n does, or since when it does not answer.
func hostWords(cx *core.Scope, app *state.AppState, node func() state.Node) func() string {
	now := usageview.MinuteClock(cx)
	return func() string {
		n := node()
		if n.ID == app.ActiveHostID.Get() && app.ActiveHostNeedsPairing() {
			return locales.PhonePairNeeded(cx, n.Name)
		}
		if n.Phase == state.NodeOffline || n.Phase == state.NodeChecking {
			if h, ok := savedHost(app, n.ID); ok && !hostview.StateOf(app, h).Online {
				return hostview.Words(cx, app, h, now.Get())
			}
		}
		return hostview.PhaseWords(cx, n.Phase)
	}
}

// hostPlace says that n is the current host, through which one it is linked, or how it is reached.
func hostPlace(cx *core.Scope, app *state.AppState, n state.Node) string {
	switch {
	case n.Hub:
		return locales.PhHostLinked(cx, phone.HostName(app))
	case n.ID == app.ActiveHostID.Get():
		return locales.PhHostCurrent(cx)
	}
	h, ok := savedHost(app, n.ID)
	if !ok {
		return ""
	}
	if address := hostview.Address(app, h); address != "" {
		return address
	}
	return hostview.Via(cx, h)
}

// loadTones are the tones of the levels of a reading.
var loadTones = map[hostview.Level]phone.LoadTone{hostview.High: phone.LoadHigh, hostview.Critical: phone.LoadCritical}

// hostCard is one computer in the list. One that does not answer is a short card with its name and since when.
func hostCard(cx *core.Scope, app *state.AppState, item func() state.Node) core.Node {
	colors := phone.ColorsOf(cx)
	id := "host-card-" + core.Untracked(cx, item).ID
	name := func() string { return item().Name }
	words, place := hostWords(cx, app, item), func() string { return hostPlace(cx, app, item()) }
	// The meters stand there from the start, so the cards below keep their place when the first answer comes.
	load := func() bool { n := item(); return n.Machine != nil || n.Phase == state.NodeChecking && n.Status == nil }
	sessions := func() string { return hostview.Sessions(cx, item()) }
	disk := func() string { return hostview.DiskFree(cx, item()) }
	placement := func() string {
		if p := item().Placement; p != nil {
			return hostview.PlacementWords(cx, *p)
		}
		return ""
	}
	trouble := func() string { return item().Error }

	var meters []phone.Meter
	var nodes []core.Node
	for _, r := range hostview.Metrics {
		m := phone.Meter{
			TestID: id + "-" + r.ID,
			Label:  func() string { return r.Label(cx) },
			Value:  func() string { return r.Last(item()) },
			Share:  func() float64 { return r.Read(item()).Share() },
			Tone:   func() phone.LoadTone { return loadTones[r.Read(item()).Level()] },
			Note:   func() string { return r.Short(cx, item()) },
		}
		meters, nodes = append(meters, m), append(nodes, m)
	}
	return phone.LoadCard{
		TestID: id, Name: name, Status: words, Detail: place,
		StatusTint: func() core.Color { return hostview.PhaseColor(cx, item().Phase) },
		Meters:     nodes, HasMeters: load,
		Foot: []core.Node{
			core.Show{When: func() bool { return trouble() != "" }, Then: func(*core.Scope) core.Node {
				return phone.Label(trouble, phone.TypeMeta, colors.Danger, 2)
			}},
			phone.Facts(cx, phone.Fact{Icon: lucide.MessagesSquare, Text: sessions}, phone.Fact{Icon: lucide.HardDrive, Text: disk}, phone.Fact{Icon: lucide.Route, Text: placement}),
		},
		Current: func() bool { return item().ID == app.ActiveHostID.Get() },
		OnPress: func() { app.Shell.OpenPhoneDetail(state.PhoneHost, core.Untracked(cx, item).ID) },
		Label: func() string {
			parts := []string{name(), words(), place(), trouble()}
			if load() {
				for _, m := range meters {
					parts = append(parts, m.Spoken())
				}
			}
			return phone.Spoken(append(parts, sessions(), disk(), placement())...)
		},
	}
}

// placementLoad is what the daemon counts for the tasks it is given automatically, false while it has not told.
func placementLoad(n state.Node) (protocol.HostLoad, bool) {
	if n.Placement == nil || n.Placement.Load == nil {
		return protocol.HostLoad{}, false
	}
	return *n.Placement.Load, true
}
