package mobile

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// hostPage is the load of the state.Node id and what can be done with it.
func hostPage(cx *core.Scope, app *state.AppState, id string) core.Node {
	top := func() bool { return app.Shell.PhoneTop().Same(state.PhoneRoute{Page: state.PhoneHost, ID: id}) }
	app.Nodes.Watch(cx, func() bool { return top() && !app.Shell.ComposeOpen.Get() })
	// The page keeps what it last said of a computer that is gone, as it still slides away then.
	last := state.Node{ID: id, Name: id}
	listed := false
	node := core.NewMemoFunc(cx, func() state.Node {
		n, ok := app.Nodes.Node(id)
		if ok {
			last = n
		}
		listed = ok
		return last
	}, nil).Get
	// The links of a computer are unknown while it does not answer, so one of them is gone only when it does.
	gone := core.NewMemo(cx, func() bool { n := node(); return !listed && top() && (!n.Hub || phone.Online(app)) }).Get
	name := func() string { return node().Name }
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		return core.View{TestID: "host-page", Style: phone.Fill, Children: []core.Node{
			phone.PushHeader{Title: name, Detail: func() string {
				// The status card says that it needs an update, where nothing cuts it.
				n := node()
				n.NeedsUpdate = false
				return hostview.About(cx, n)
			}, Back: phone.Back(cx, app), Trailing: core.Show{When: func() bool {
				_, saved := savedHost(app, id)
				return saved
			}, Then: func(cx *core.Scope) core.Node {
				return phone.IconButton{TestID: "host-settings", Icon: lucide.Settings, Label: func() string { return locales.PhHostSettings(cx) }, OnPress: func() { app.Shell.OpenPhoneDetail(state.PhoneSettingsDetail, "host:"+id) }}
			}}},
			core.Show{When: gone, Then: func(cx *core.Scope) core.Node {
				return phone.Empty(cx, "host-gone", lucide.ServerOff, func() string { return locales.PhHostGone(cx) }, func() string { return locales.PhHostGoneDetail(cx) })
			}, Else: func(cx *core.Scope) core.Node {
				list := phone.Column("host-page-list", hostStatus(cx, app, node), hostCharts(cx, node), hostTasks(cx, node), hostWork(cx, node))
				list.OnRefresh = app.Nodes.Refresh
				return list
			}},
		}}
	})
}

// hostStatus says how the computer is and offers what to do with it first.
func hostStatus(cx *core.Scope, app *state.AppState, node func() state.Node) core.Node {
	colors := phone.ColorsOf(cx)
	words := hostWords(cx, app, node)
	place := func() string { return hostPlace(cx, app, node()) }
	tint := func() core.Color { return hostview.PhaseColor(cx, node().Phase) }
	// The reason comes from the daemon, or for the current host from the connection that failed.
	trouble := func() string {
		n := node()
		if n.Error == "" && n.Phase == state.NodeOffline && n.ID == app.ActiveHostID.Get() {
			return app.ConnHelp.Get()
		}
		return n.Error
	}
	line := func(text func() string, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(text, phone.TypeMeta, tint, 0)
		}}
	}
	return phone.Panel(cx, "host-status",
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 5, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(tint)},
			phone.Label(words, phone.TypeName.Merge(phone.Grow), colors.Text, 2),
		}},
		core.View{Style: core.Style{Gap: 4, Margin: core.Edges{Left: 20}}, Children: []core.Node{
			line(place, colors.Muted),
			line(trouble, func() core.Color {
				if node().Phase == state.NodeFailed {
					return colors.Danger()
				}
				return colors.Muted()
			}),
			line(func() string {
				if node().NeedsUpdate {
					return locales.MachineNeedsUpdate(cx)
				}
				return ""
			}, colors.Waiting),
			line(func() string {
				if node().Phase == state.NodeOffline {
					return locales.PhHostNoLoad(cx)
				}
				return ""
			}, colors.Faint),
		}},
		hostAction(cx, app, node),
	)
}

// hostAction is what moves work forward on this computer: a session on the current one, which is dialed again first when it does not answer, or going to another one. The app cannot work on one that is only linked.
func hostAction(cx *core.Scope, app *state.AppState, node func() state.Node) core.Node {
	current := func() bool { return node().ID == app.ActiveHostID.Get() }
	saved := func() bool { _, ok := savedHost(app, node().ID); return ok }
	button := func(b phone.Button) core.Node {
		return core.View{Style: core.Style{Margin: core.Edges{Top: 14}}, Children: []core.Node{b}}
	}
	return core.Show{When: current, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return phone.Online(app) }, Then: func(cx *core.Scope) core.Node {
			return button(phone.Button{TestID: "host-start", Kind: phone.Primary, Icon: lucide.SquarePen, Text: func() string { return locales.PhHostStart(cx) }, OnPress: func() { app.Shell.OpenCompose(state.ComposeTarget{}) }})
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: app.ActiveHostNeedsPairing, Then: func(cx *core.Scope) core.Node {
				return button(phone.Button{TestID: "host-pair", Kind: phone.Primary, Icon: lucide.Link, Text: func() string { return locales.PhonePairAgain(cx) }, OnPress: app.OpenAddHost})
			}, Else: func(cx *core.Scope) core.Node {
				return button(phone.Button{TestID: "host-reconnect", Kind: phone.Primary, Icon: lucide.RefreshCw, Text: func() string { return locales.PhoneReconnect(cx) }, Busy: func() bool { return app.ConnStatus.Get() == "connecting" }, OnPress: app.Reconnect})
			}}
		}}
	}, Else: func(cx *core.Scope) core.Node {
		return core.Show{When: saved, Then: func(cx *core.Scope) core.Node {
			return button(phone.Button{TestID: "host-switch", Kind: phone.Primary, Icon: lucide.ArrowLeftRight, Text: func() string { return locales.PhHostSwitch(cx) }, OnPress: func() {
				cx.Untrack(func() {
					if h, ok := savedHost(app, node().ID); ok {
						hostview.Connect(app, h)
					}
				})
			}})
		}}
	}}
}

// hostCharts are the readings of the last minute, which gather while the page is shown.
func hostCharts(cx *core.Scope, node func() state.Node) core.Node {
	return core.Show{When: func() bool { return node().Machine != nil }, Then: func(cx *core.Scope) core.Node {
		var charts []core.Node
		for _, r := range hostview.Metrics {
			charts = append(charts, phone.Panel(cx, "", phone.LoadChart{
				TestID:   "host-chart-" + r.ID,
				Label:    func() string { return r.Label(cx) },
				Value:    func() string { return r.Last(node()) },
				Note:     func() string { return r.Long(cx, node()) },
				Values:   func() []float64 { return r.Read(node()).Values },
				Top:      func() float64 { return r.Read(node()).Top },
				Capacity: state.NodeHistory,
				Tone:     func() phone.LoadTone { return loadTones[r.Read(node()).Level()] },
			}))
		}
		return core.Group{phone.CardTitle(cx, func() string { return locales.PhHostLastMinute(cx) }), core.View{Style: core.Style{Gap: 10}, Children: charts}}
	}}
}

// hostTasks says whether the computer takes the tasks that are placed automatically and how much of its limits they use.
func hostTasks(cx *core.Scope, node func() state.Node) core.Node {
	load := func() protocol.HostLoad { l, _ := placementLoad(node()); return l }
	return core.Show{When: func() bool { return node().Placement != nil }, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		words := func() string {
			if p := node().Placement; p != nil {
				return hostview.PlacementWords(cx, *p)
			}
			return ""
		}
		count := func(id string, icon phone.Icon, label func(*core.Scope) string, value func() string) core.Node {
			return hostFact{TestID: id, Icon: icon, Text: func() string { return label(cx) }, Value: value}
		}
		return core.Group{phone.CardTitle(cx, func() string { return locales.PhHostTasks(cx) }), phone.Card(cx, "host-tasks",
			hostFact{TestID: "host-tasks-state", Icon: lucide.Route, Text: words, Value: func() string { return hostview.FreeSlots(cx, load()) }},
			core.Show{When: func() bool { _, ok := placementLoad(node()); return ok }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.View{Style: core.Style{Padding: core.Symmetric(12, phone.Inset)}, Children: []core.Node{phone.Meter{
						TestID: "host-tasks-limits",
						Label:  func() string { return locales.PhHostLimits(cx) },
						Value:  func() string { return hostview.Percent(100 * load().Score) },
						Share:  func() float64 { return max(load().Score, 0) },
						Tone: func() phone.LoadTone {
							if load().Score >= 1 {
								return phone.LoadHigh
							}
							return phone.LoadCalm
						},
					}, phone.Label(func() string {
						c := load().Caps
						return locales.PlacementLimits(cx, hostview.Percent(float64(c.MaxCPUPercent)), hostview.Percent(float64(c.MaxMemoryPercent)), state.FormatBytes(uint64(c.MinFreeDiskGB)<<30))
					}, phone.TypeMeta.Merge(core.Style{Margin: core.Edges{Top: 8}}), colors.Muted, 0)}},
					phone.Hairline(cx, phone.Inset),
					count("host-tasks-running", lucide.Bot, locales.PhHostRunning, func() string {
						return locales.PlacementSessions(cx, strconv.Itoa(load().Running+load().Reserved), strconv.Itoa(load().Caps.MaxSessions))
					}),
					phone.Hairline(cx, phone.LabelEdge),
					count("host-tasks-queued", lucide.ListOrdered, locales.PhHostQueued, func() string { return strconv.Itoa(load().Queued) }),
				}
			}},
		)}
	}}
}

// hostWork is what the computer holds now: its sessions, the processes they run in, its terminals and its disks.
func hostWork(cx *core.Scope, node func() state.Node) core.Node {
	row := func(id string, icon phone.Icon, text, value func(protocol.DaemonStatus) string) core.Node {
		status := func(of func(protocol.DaemonStatus) string) func() string {
			return func() string {
				if st := node().Status; st != nil && of != nil {
					return of(*st)
				}
				return ""
			}
		}
		return core.Show{When: func() bool { return status(text)() != "" }, Then: func(*core.Scope) core.Node {
			return hostFact{TestID: id, Icon: icon, Text: status(text), Value: status(value)}
		}}
	}
	disks := func() []protocol.DiskStatus {
		m := node().Machine
		if m == nil {
			return nil
		}
		var out []protocol.DiskStatus
		for _, d := range m.Disks {
			// A disk that was not read has no size.
			if d.Total > 0 {
				out = append(out, d)
			}
		}
		return out
	}
	return core.Show{When: func() bool { return node().Status != nil }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Margin: core.Edges{Top: 18}}, Children: []core.Node{phone.Card(cx, "host-work",
			row("host-sessions", lucide.MessagesSquare, func(st protocol.DaemonStatus) string { return locales.NodeSessions(cx, st.Sessions) }, func(st protocol.DaemonStatus) string {
				if st.RunningSessions == 0 {
					return ""
				}
				return locales.NodeRunning(cx, strconv.Itoa(st.RunningSessions))
			}),
			row("host-workers", lucide.Cpu, func(st protocol.DaemonStatus) string {
				if st.Workers == nil {
					return ""
				}
				return locales.NodeWorkers(cx, *st.Workers)
			}, nil),
			row("host-terminals", lucide.SquareTerminal, func(st protocol.DaemonStatus) string { return locales.NodeTerminals(cx, st.Terminals) }, nil),
			core.Each(disks, func(d protocol.DiskStatus) string { return d.Role + "\x00" + d.Path }, func(cx *core.Scope, disk func() protocol.DiskStatus, _ func() int) core.Node {
				return core.Group{hostFact{TestID: "host-disk-" + disk().Role, Icon: lucide.HardDrive, Text: func() string { return locales.PhHostDisk(cx) },
					Value: func() string {
						return locales.NodeMemoryOf(cx, state.FormatBytes(disk().Free), state.FormatBytes(disk().Total))
					},
					// Only one of several needs to say which it is.
					Detail: func() string {
						if len(disks()) < 2 {
							return ""
						}
						return disk().Path
					}}, phone.Hairline(cx, phone.LabelEdge)}
			}),
		)}}
	}}
}

// hostFact is a row of a card that only tells something, laid out as a phone.ActionRow.
type hostFact struct {
	TestID      string
	Icon        phone.Icon
	Text, Value func() string
	// Detail is a faint line under both.
	Detail func() string
}

// Edge is where the row's text starts.
func (f hostFact) Edge() core.Points { return phone.LabelEdge }

func (f hostFact) Render(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	// Text and value share a line, and large text or a long language puts the value under it.
	line := []core.Node{phone.Label(f.Text, phone.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Text, 0)}
	if f.Value != nil {
		line = append(line, core.Show{When: func() bool { return f.Value() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(f.Value, phone.TypeBody.Merge(core.Style{FontVariant: core.FontTabularNums, FlexShrink: core.Shrink(1)}), colors.Muted, 0)
		}})
	}
	body := []core.Node{core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignBaseline, Gap: 10}, Children: line}}
	if f.Detail != nil {
		body = append(body, core.Show{When: func() bool { return f.Detail() != "" }, Then: func(*core.Scope) core.Node {
			t := phone.Label(f.Detail, phone.TypeMeta, colors.Faint, 1)
			// The end of a path names what it leads to.
			t.EllipsizeMode = core.EllipsizeHead
			return t
		}})
	}
	return core.View{TestID: f.TestID, Role: core.RoleText, LabelFunc: func() string { return phone.Spoken(f.Text(), phone.Told(f.Value), phone.Told(f.Detail)) },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(8, phone.Inset)},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(21), FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(f.Icon, 21, colors.Muted)}},
			core.View{Style: phone.Grow, Children: body},
		}}
}
