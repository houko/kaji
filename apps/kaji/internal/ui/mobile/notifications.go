package mobile

import (
	"cmp"
	"hash/fnv"
	"net/url"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// notifyPage is the mounted Notifications page.
type notifyPage struct {
	cx     *core.Scope
	app    *state.AppState
	colors phone.Colors
	// notify is whether this device tells the user, and ask has the system's question put to them.
	notify func() phone.Notifying
	ask    func()

	// removing is the push device the user is asked about. It stays set while the sheet leaves, which still names it.
	removing *core.Signal[protocol.PushDevice]
	remove   *pushSheet
	add      *pushSheet
	// name and address are what the user types for a new webhook, and tried says that the address was sent once, from when on a bad one is said to be.
	name, address *core.Signal[string]
	// token is the new webhook's, the same for every try.
	token string
	// unread is why the push devices could not be read, "" when they were.
	unread *core.Signal[string]
	tried  *core.Signal[bool]
}

// notificationsPage is what tells the user that a session waits: this device, and the addresses the host pushes to.
func notificationsPage(cx *core.Scope, app *state.AppState) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		p := &notifyPage{cx: cx, app: app, colors: phone.ColorsOf(cx), removing: core.NewSignalFunc(cx, protocol.PushDevice{}, nil), remove: newPushSheet(cx), add: newPushSheet(cx), name: core.NewSignal(cx, ""), address: core.NewSignal(cx, ""), tried: core.NewSignal(cx, false), unread: core.NewSignal(cx, "")}
		p.notify, p.ask = phone.WatchNotifying(cx, app)
		// Another client may have changed the push devices since the app connected, and another host has others.
		cx.Effect(func() {
			if app.ActiveHostID.Get(); phone.Online(app) {
				cx.Untrack(p.reload)
			}
		})
		list := p.list(cx)
		list.OnRefresh = p.reload
		return core.View{TestID: "notifications-page", Style: phone.Fill, Children: []core.Node{
			phone.PageHeader(cx, func() string { return locales.SettingsNotifications(cx) }, phone.Back(cx, app), nil),
			list,
			p.addSheet(), p.removeSheet(),
		}}
	})
}

func (p *notifyPage) list(cx *core.Scope) core.Scroll {
	return phone.Column("notifications-list",
		core.Show{When: func() bool { return p.notify().Known }, Then: p.device},
		phone.CardTitle(cx, func() string { return locales.NotifyEvents(cx) }),
		phone.Card(cx, "notify-events", p.events()...),
		core.View{Style: core.Style{Height: core.Pt(12)}},
		phone.Card(cx, "", phone.ActionRow{TestID: "notify-more", Icon: lucide.Volume2, Text: func() string { return locales.PhNotifyMore(cx) }, Push: true, OnPress: p.openSettings}),
		core.Show{When: func() bool { return phone.Online(p.app) }, Then: p.push},
	)
}

// reload reads the push devices of the host again.
func (p *notifyPage) reload() {
	p.app.Push.Refresh(func(err error) {
		if err != nil {
			p.unread.Set(err.Error())
			return
		}
		p.unread.Set("")
	})
}

// device says whether this device tells the user, with the one thing to do about it.
func (p *notifyPage) device(cx *core.Scope) core.Node {
	const (
		pending = iota
		sent
		notShown
	)
	result := core.NewSignal(cx, pending)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		icon, tint := phone.Icon(lucide.BellOff), p.colors.Waiting
		var title, detail func(*core.Scope) string
		var action core.Node
		switch n := p.notify(); {
		case n.Permission == core.NotificationsUnavailable:
			tint = p.colors.Muted
			title, detail = locales.NotifyPermissionUnavailable, locales.PhNotifyOffDetail
		case n.Permission == core.NotificationsDenied:
			title, detail = locales.NotifyPermissionDenied, locales.NotifyPermissionDeniedHint
			// Elsewhere the system has no page of the app to open, and the hint has to do.
			if os := cx.Env().OS(); os == core.OSIOS || os == core.OSAndroid || os == core.OSMacOS {
				action = within(phone.Button{TestID: "notify-settings", Kind: phone.Primary, Text: func() string { return locales.PhNotifyOpenSettings(cx) }, OnPress: func() { cx.OpenPermissionSettings(core.PermissionNotifications, nil) }})
			}
		case n.Paused:
			title, detail = locales.PhNotifyOff, locales.PhNotifyOffDetail
			action = within(phone.Button{TestID: "notify-resume", Kind: phone.Primary, Text: func() string { return locales.PhNotifyResume(cx) }, OnPress: func() {
				p.app.UpdateNotifications(func(p *protocol.NotificationPreferences) { p.Enabled = true })
				p.ask()
			}})
		case n.Permission == core.NotificationsNotAsked:
			icon, title, detail = lucide.Bell, locales.PhNotifyAsk, locales.PhNotifyAskDetail
			action = within(phone.Button{TestID: "notify-allow", Kind: phone.Primary, Text: func() string { return locales.NotifyPermissionAllow(cx) }, OnPress: p.ask})
		default:
			icon, tint = lucide.BellRing, p.colors.Up
			title, detail = locales.PhNotifyOn, locales.PhNotifyOnDetail
			action = core.Group{
				within(phone.Button{TestID: "notify-test", Text: func() string { return locales.NotifyTest(cx) }, OnPress: func() {
					result.Set(pending)
					p.app.SendTestNotification(func(shown bool) {
						if shown {
							result.Set(sent)
						} else {
							result.Set(notShown)
						}
					})
				}}),
				core.Show{When: func() bool { return result.Get() != pending }, Then: func(cx *core.Scope) core.Node {
					glyph, tint, text := phone.Icon(lucide.Check), p.colors.Up, locales.NotifyTestSent
					if result.Get() == notShown {
						glyph, tint, text = lucide.X, p.colors.Danger, locales.NotifyTestNotShown
					}
					words := phone.Label(func() string { return text(cx) }, phone.TypeBody, p.colors.Muted, 2)
					words.TestID, words.Role = "notify-tested", core.RoleStatus
					return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{theme.IconOf(glyph, 18, tint), words}}
				}},
			}
		}
		text := []core.Node{
			phone.Label(func() string { return title(cx) }, phone.TypeName, p.colors.Text, 0),
			phone.Label(func() string { return detail(cx) }, phone.TypeBody, p.colors.Muted, 0),
		}
		if action != nil {
			text = append(text, core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 12, Margin: core.Edges{Top: 10}}, Children: []core.Node{action}})
		}
		return core.View{TestID: "notify-state", Style: core.Style{Direction: core.Row, Gap: 13, Margin: core.Edges{Top: 8, Left: phone.Inset, Right: phone.Inset}, Padding: core.Symmetric(14, phone.Inset)}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(p.colors.Surface), Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(21), Height: core.Pt(24), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(icon, 21, tint)}},
			core.View{Style: phone.Grow.Merge(core.Style{Gap: 2}), Children: text},
		}}
	})
}

// within keeps a button inside the card, where very large text would push it out.
func within(b phone.Button) core.Node {
	return core.View{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{b}}
}

// events are the switches of what notifies this device.
func (p *notifyPage) events() []core.Node {
	cx := p.cx
	paused := func() bool { return !p.app.NotificationPreferences().Enabled }
	// The whole line fades, since a switch by itself looks the same while it is disabled.
	faded := func() core.Style {
		if paused() {
			return core.Style{Opacity: core.Alpha(.45)}
		}
		return core.Style{}
	}
	var rows []core.Node
	for _, kind := range state.NotificationEventKinds {
		title := func() string { return kind.Title(cx) }
		rows = append(rows, plainRow{core.View{Style: pushRow, StyleFunc: faded, Children: []core.Node{
			p.lines(title, func() string { return kind.Detail(cx) }),
			phone.Switch{TestID: "notify-event-" + kind.ID, Label: title, Checked: func() bool { return kind.Get(p.app.NotificationPreferences().Events) }, Disabled: paused, OnChange: func(on bool) {
				p.app.UpdateNotifications(func(prefs *protocol.NotificationPreferences) { kind.Set(&prefs.Events, on) })
				if on {
					p.ask()
				}
			}},
		}}})
	}
	return rows
}

// pushRow is a line of a card with a title, what it means and a control of its own at the end.
var pushRow = core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(56), Padding: core.Symmetric(9, phone.Inset)}

// plainRow is a line without an icon, whose hairline starts at the edge of its words.
type plainRow struct{ core.View }

func (plainRow) Edge() core.Points { return phone.Inset }

func (p *notifyPage) lines(title, detail func() string) core.Node {
	return core.View{Style: phone.Grow, Children: []core.Node{phone.Label(title, phone.TypeLabel, p.colors.Text, 2), phone.Label(detail, phone.TypeMeta, p.colors.Faint, 3)}}
}

// openSettings opens the section with the sound and everything else about notifications. In one step, so that the settings list does not come between it and this page.
func (p *notifyPage) openSettings() {
	p.cx.Batch(func() {
		p.app.SettingsSection.Set(state.SettingsNotifications)
		p.app.Shell.OpenMoreDestination(state.NavSettings)
		p.app.Shell.MoreDetailOpen.Set(true)
	})
}

// push is where the host sends events besides this device.
func (p *notifyPage) push(cx *core.Scope) core.Node {
	devices := p.app.PushDevices.Get
	testing := core.NewSignal(cx, false)
	return core.Group{
		phone.CardTitle(cx, func() string { return locales.PhNotifyPush(cx, phone.HostName(p.app)) }),
		phone.Card(cx, "notify-push",
			core.Show{When: func() bool { return p.unread.Get() != "" }, Then: func(*core.Scope) core.Node {
				return plainRow{core.View{Style: pushRow, Children: []core.Node{fault("notify-push-unread", p.unread.Get, p.colors.Danger)}}}
			}},
			core.Show{When: func() bool { return len(devices()) == 0 && p.unread.Get() == "" }, Then: func(cx *core.Scope) core.Node {
				return plainRow{core.View{TestID: "notify-push-empty", Style: pushRow, Children: []core.Node{phone.Label(func() string { return locales.PhNotifyPushEmpty(cx) }, phone.TypeLabel, p.colors.Muted, 2)}}}
			}},
			core.Each(devices, func(d protocol.PushDevice) string { return d.Token }, p.pushDevice),
			phone.ActionRow{TestID: "notify-push-add", Icon: lucide.Plus, Text: func() string { return locales.PhNotifyPushAdd(cx) }, OnPress: p.openAdd},
			core.Show{When: func() bool { return len(devices()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return phone.ActionRow{TestID: "notify-push-test", Icon: lucide.Send, Text: func() string { return locales.PushSendTest(cx) }, Disabled: testing.Get, OnPress: func() {
					testing.Set(true)
					p.app.Push.Test(locales.PushTestTitle(cx), locales.PushTestBody(cx), func(sent int, err error) {
						testing.Set(false)
						if err != nil {
							p.app.NotifyError(err.Error())
							return
						}
						p.app.NotifyInfo(locales.PushTestSent(cx, sent))
					})
				}}
			}},
		),
		phone.Label(func() string { return locales.PhNotifyPushDetail(cx) }, phone.TypeMeta.Merge(core.Style{Padding: core.Edges{Top: 8, Left: 2 * phone.Inset, Right: 2 * phone.Inset}}), p.colors.Faint, 0),
	}
}

func (p *notifyPage) pushDevice(cx *core.Scope, item func() protocol.PushDevice, _ func() int) core.Node {
	icon := phone.Icon(lucide.Smartphone)
	if item().EndpointURL != "" {
		icon = lucide.Webhook
	}
	return core.View{TestID: "notify-push-" + pushID(item()), Style: pushRow.Merge(core.Style{Padding: core.Edges{Top: 6, Bottom: 6, Left: phone.Inset, Right: 5}}), Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(21), FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(icon, 21, p.colors.Muted)}},
		p.lines(func() string { return state.PushDeviceName(item()) }, func() string { return pushDetail(item()) }),
		phone.IconButton{TestID: "notify-push-remove-" + pushID(item()), Icon: lucide.Trash, Size: 20, Label: func() string { return locales.PhNotifyPushRemove(cx, state.PushDeviceName(item())) }, OnPress: func() {
			p.removing.Set(item())
			p.remove.show()
		}},
	}}
}

// pushID tells push devices apart in test ids. A token is a secret, and must not be read off the screen's structure either.
func pushID(d protocol.PushDevice) string {
	h := fnv.New32a()
	h.Write([]byte(d.Token))
	return strconv.FormatUint(uint64(h.Sum32()), 36)
}

// pushPlatforms are the platforms of protocol.PushDevice as they write themselves.
var pushPlatforms = map[string]string{"ios": "iOS", "android": "Android", "macos": "macOS", "web": "Web", "webhook": "Webhook"}

// pushDetail is where a push device is, without the path of its address, which may hold a secret, and what it is.
func pushDetail(d protocol.PushDevice) string {
	var parts []string
	if u, err := url.Parse(strings.TrimSpace(d.EndpointURL)); err == nil && u.Host != "" && u.Host != state.PushDeviceName(d) {
		parts = append(parts, u.Host)
	}
	if d.Platform != "" {
		parts = append(parts, cmp.Or(pushPlatforms[d.Platform], d.Platform))
	}
	return strings.Join(parts, " · ")
}

// pushSheet is a sheet that sends one change to the host: it stays open with the reason until the host has taken it.
type pushSheet struct {
	cx         *core.Scope
	open, busy *core.Signal[bool]
	failed     *core.Signal[string]
	// shown counts how often the sheet has opened or closed, so that a late answer does not close the one after it.
	shown int
}

func newPushSheet(cx *core.Scope) *pushSheet {
	return &pushSheet{cx: cx, open: core.NewSignal(cx, false), busy: core.NewSignal(cx, false), failed: core.NewSignal(cx, "")}
}

func (s *pushSheet) set(open bool) {
	s.shown++
	s.cx.Batch(func() {
		s.open.Set(open)
		s.busy.Set(false)
		if open {
			s.failed.Set("")
		}
	})
}

func (s *pushSheet) show()  { s.set(true) }
func (s *pushSheet) close() { s.set(false) }

// send runs call and closes the sheet once it has worked.
func (s *pushSheet) send(call func(done func(error))) {
	if s.busy.GetUntracked() {
		return
	}
	at := s.shown
	s.busy.Set(true)
	s.failed.Set("")
	call(func(err error) {
		if s.shown != at {
			return
		}
		if err != nil {
			s.busy.Set(false)
			s.failed.Set(err.Error())
			return
		}
		s.close()
	})
}

// failure is why the host did not take the change.
func (s *pushSheet) failure(id string, tint func() core.Color) core.Node {
	return core.Show{When: func() bool { return s.failed.Get() != "" }, Then: func(*core.Scope) core.Node { return fault(id, s.failed.Get, tint) }}
}

func fault(id string, text func() string, tint func() core.Color) core.Node {
	words := phone.Label(text, phone.TypeBody.Merge(phone.Grow), tint, 0)
	words.TestID, words.Role, words.LiveRegion = id, core.RoleStatus, core.LiveRegionAssertive
	return core.View{Style: core.Style{Direction: core.Row, Gap: 8, Padding: core.Symmetric(4, 0)}, Children: []core.Node{
		core.View{Style: core.Style{Height: core.Pt(22), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(lucide.CircleAlert, 18, tint)}}, words,
	}}
}

func (p *notifyPage) openAdd() {
	p.cx.Batch(func() {
		p.name.Set("")
		p.address.Set("")
		p.tried.Set(false)
		p.token = state.NewWebhookToken()
		p.add.show()
	})
}

func (p *notifyPage) addSheet() core.Node {
	cx, s := p.cx, p.add
	bad := func() bool { return p.tried.Get() && !state.ValidPushAddress(p.address.Get()) }
	send := func() {
		if !state.ValidPushAddress(p.address.GetUntracked()) {
			p.tried.Set(true)
			return
		}
		s.send(func(done func(error)) {
			p.app.Push.RegisterWebhook(p.token, p.name.GetUntracked(), p.address.GetUntracked(), done)
		})
	}
	return phone.Sheet{TestID: "notify-push-sheet", Open: s.open.Get, OnClose: s.close, Title: func() string { return locales.PhNotifyPushAdd(cx) }, Children: []core.Node{
		core.View{Style: core.Style{Gap: 14, Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset, Bottom: 16}}, Children: []core.Node{
			p.field("notify-push-name", p.name, func() string { return locales.PhNotifyPushName(cx) }, "", core.KeyboardDefault, nil),
			core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
				p.field("notify-push-address", p.address, func() string { return locales.PushWebhookURLLabel(cx) }, "https://", core.KeyboardURL, send),
				core.Show{When: bad, Then: func(cx *core.Scope) core.Node {
					return fault("notify-push-bad", func() string { return locales.PhNotifyPushBad(cx) }, p.colors.Danger)
				}},
			}},
			s.failure("notify-push-failed", p.colors.Danger),
			phone.Button{TestID: "notify-push-save", Kind: phone.Primary, Text: func() string { return locales.PhNotifyPushAdd(cx) }, Disabled: func() bool { return strings.TrimSpace(p.address.Get()) == "" }, Busy: s.busy.Get, OnPress: send},
		}},
	}}
}

// field is an input under its name. An address is taken as typed, and return sends it.
func (p *notifyPage) field(id string, value *core.Signal[string], label func() string, placeholder string, keyboard core.KeyboardType, submit func()) core.Node {
	in := phone.Field{TestID: id, Value: value.Get, OnChange: value.Set, Label: label, Placeholder: func() string { return placeholder }, Keyboard: keyboard, Disabled: p.add.busy.Get, Exact: submit != nil, OnSubmit: submit}
	return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{phone.Label(label, phone.TypeMeta, p.colors.Muted, 1), in}}
}

func (p *notifyPage) removeSheet() core.Node {
	cx, s := p.cx, p.remove
	return phone.Sheet{TestID: "notify-push-confirm", Open: s.open.Get, OnClose: s.close, Title: func() string { return locales.PhNotifyPushRemoveTitle(cx) }, Children: []core.Node{
		core.View{Style: core.Style{Gap: 12, Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 16}}, Children: []core.Node{
			p.lines(func() string { return state.PushDeviceName(p.removing.Get()) }, func() string { return pushDetail(p.removing.Get()) }),
			phone.Label(func() string { return locales.PhNotifyPushRemoveDetail(cx) }, phone.TypeBody, p.colors.Muted, 0),
			s.failure("notify-push-remove-failed", p.colors.Danger),
			phone.DangerAction(cx, "notify-push-remove-confirm", func() string { return locales.ActionDelete(cx) }, s.busy.Get, func() {
				s.send(func(done func(error)) { p.app.Push.Unregister(p.removing.GetUntracked().Token, done) })
			}),
			phone.Button{TestID: "notify-push-keep", Text: func() string { return locales.ActionCancel(cx) }, OnPress: s.close},
		}},
	}}
}
