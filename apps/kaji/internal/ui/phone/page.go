package phone

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Fill takes the room a page has.
var Fill = core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), MinWidth: core.Pt(0)}

// Grow takes the room its neighbours in a row leave, however long what is in it.
var Grow = core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}

// Typing is how whatever scrolls on a phone treats the software keyboard: a tap on a button presses it and leaves the keyboard, a tap beside one puts it away, and so does pulling it down. By default the first tap would only close the keyboard, and the button would move from under the finger.
var Typing = core.ScrollBehavior{KeyboardDismissMode: core.KeyboardDismissInteractive, KeyboardShouldPersistTaps: core.KeyboardTapsHandled}

// TabPage is a tab's root page: it keeps clear of the status bar and the sides, and its list runs on under the floating tab bar, where it fades out. The list leaves TabClearance free at its end, which it reads as its bottom inset (core.Insets, core.EnvSafeArea). Column does.
func TabPage(cx *core.Scope, page func(*core.Scope) core.Node) core.Node {
	ground := ColorsOf(cx).Background
	return core.View{Style: Fill.Merge(core.Style{PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Left: core.EnvSafeArea, Right: core.EnvSafeArea}}), Children: []core.Node{
		inside(func(cx *core.Scope) core.Edges {
			// The bar is away while the keyboard is up.
			if kb := cx.Env().KeyboardHeight(); kb > 0 {
				return core.Edges{Bottom: kb}
			}
			return core.Edges{Bottom: TabClearance(cx)}
		}, page),
		core.View{PointerEvents: core.PointerEventsNone, Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}, StyleFunc: func() core.Style {
			return core.Style{Height: core.Pt(TabClearance(cx) + 26), Gradients: []core.Gradient{core.LinearGradient(180, ground().Faded(0), ground())}}
		}},
	}}
}

// PushPage is a page pushed over the tabs. It keeps its whole content clear of the safe area and the keyboard, so nothing inside has to. A page that draws under either, as a conversation does under its composer, is mounted without it and reads core.Insets and core.EnvKeyboard itself.
func PushPage(cx *core.Scope, page func(*core.Scope) core.Node) core.Node {
	env := cx.Env()
	return core.View{Style: Fill, StyleFunc: func() core.Style {
		in := core.EnvAll(core.EnvSafeArea)
		if env.KeyboardHeight() > 0 {
			in.Bottom = core.EnvKeyboard
		}
		return core.Style{PaddingEnv: in}
	}, Children: []core.Node{inside(func(*core.Scope) core.Edges { return core.Edges{} }, page)}}
}

// inside builds page in a place that has insets of its own.
func inside(insets func(*core.Scope) core.Edges, page func(*core.Scope) core.Node) core.Node {
	return core.Func(func(cx *core.Scope) core.Node {
		core.ProvideInsets(cx, func() core.Edges { return insets(cx) })
		return page(cx)
	})
}

// ListPage is a pushed page that ends in a list: the list runs on under the home indicator and ends clear of it by its bottom inset, which Column reads. A page with something at its foot is a PushPage.
func ListPage(cx *core.Scope, page func(*core.Scope) core.Node) core.Node {
	env := cx.Env()
	typing := func() bool { return env.KeyboardHeight() > 0 }
	return core.View{Style: Fill, StyleFunc: func() core.Style {
		in := core.EnvEdges{Top: core.EnvSafeArea, Left: core.EnvSafeArea, Right: core.EnvSafeArea}
		if typing() {
			in.Bottom = core.EnvKeyboard
		}
		return core.Style{PaddingEnv: in}
	}, Children: []core.Node{inside(func(*core.Scope) core.Edges {
		if typing() {
			return core.Edges{}
		}
		return core.Edges{Bottom: env.SafeArea().Bottom}
	}, page)}}
}

// TabHeader is the header of a tab's root page: its title, the computer it shows, the page's own actions and the user's portrait, which opens Settings. The title stays whole: a long name of a computer is cut first, and very large text gets smaller. The bar that says the computer is offline stands under it.
func TabHeader(cx *core.Scope, app *state.AppState, title func() string, actions ...core.Node) core.Node {
	// tight says that the title and the actions leave no room for the computer's name. The room does not depend on what stands in it.
	tight := core.NewSignal(cx, false)
	kids := []core.Node{
		core.Text{Role: core.RoleHeader, ContentFunc: title, MaxLines: 1, AdjustsFontSizeToFit: true, MinimumFontScale: .5, Style: TypeTitle.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), StyleFunc: theme.Colored(ColorsOf(cx).Text)},
		core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(Target)}, OnLayout: func(b core.Bounds) { tight.Set(b.Size.Width < hostNameRoom) }, Children: []core.Node{hostScope(cx, app, func() bool { return !tight.Get() })}},
	}
	kids = append(append(kids, actions...), base.Button{TestID: "open-settings", LabelFunc: func() string { return locales.NavSettings(cx) }, OnPress: func(core.PressEvent) { app.Shell.OpenSettings() },
		Style: core.Style{Width: core.Pt(Target), Height: core.Pt(Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: Pressed(cx),
		Children: []core.Node{FaceAvatar{Size: AvatarOwner, Face: func() string { return Owner }}}})
	return core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(56), Padding: core.Edges{Left: Inset, Right: 8}}, Children: kids},
		OfflineBar(cx, app),
	}}
}

// Notifying is whether this device tells the user that a session waits.
type Notifying struct {
	// Known is false until the system has answered for the first time.
	Known      bool
	Permission core.NotificationPermission
	// Paused says that the user has turned the app's notifications off.
	Paused bool
}

// Silent reports whether the device tells nothing although it could.
func (n Notifying) Silent() bool {
	return n.Known && n.Permission != core.NotificationsUnavailable && (n.Paused || n.Permission != core.NotificationsGranted)
}

// WatchNotifying follows whether this device tells the user, for as long as cx lives, and returns with it what asks for the permission while the system has not asked yet. The system does not say when the permission changes, so it is read again when the app comes back to the foreground, where the user may have come from its settings, and when a page comes or goes, which may have asked for it.
func WatchNotifying(cx *core.Scope, app *state.AppState) (notifying func() Notifying, ask func()) {
	known, permission := core.NewSignal(cx, false), core.NewSignal(cx, core.NotificationsUnavailable)
	answer := func(p core.NotificationPermission) {
		cx.Batch(func() {
			permission.Set(p)
			known.Set(true)
		})
	}
	cx.Effect(func() {
		app.Shell.PhoneTop()
		if cx.Env().Lifecycle() != core.LifecycleBackground {
			cx.Untrack(func() { cx.NotificationPermission(answer) })
		}
	})
	return func() Notifying {
			return Notifying{Known: known.Get(), Permission: permission.Get(), Paused: !app.NotificationPreferences().Enabled}
		}, func() {
			if permission.GetUntracked() == core.NotificationsNotAsked {
				cx.RequestNotificationPermission(answer)
			}
		}
}

// HostName is the name of the computer the app shows.
func HostName(app *state.AppState) string {
	id := app.ActiveHostID.Get()
	hosts := app.Hosts.Get()
	for i := range hosts {
		h := &hosts[i]
		if h.ID == id {
			return cmp.Or(state.ReadableHostName(h.Name, h.URL), id)
		}
	}
	if h := app.DialedHost(); h.ID == id {
		return cmp.Or(state.ReadableHostName(h.Name, h.URL), id)
	}
	return id
}

// hostNameRoom is the least room in which a few letters of a computer's name stand beside its dot and chevron.
const hostNameRoom core.Points = 84

// hostScope names the computer the page shows, with a dot that goes out while it does not answer, and opens the list of paired ones. The name gives way where not even its first letters fit, and the label still says it.
func hostScope(cx *core.Scope, app *state.AppState, named func() bool) core.Node {
	colors := ColorsOf(cx)
	name := func() string { return HostName(app) }
	return base.Button{TestID: "home-host", LabelFunc: func() string { return locales.HomeHost(cx) + ", " + name() }, OnPress: func(core.PressEvent) { app.Shell.HostsOpen.Set(true) },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(Target), Padding: core.Symmetric(0, 6), FlexShrink: core.Shrink(1), MinWidth: core.Pt(Target)}, StyleFunc: Pressed(cx), Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
				if Online(app) {
					return core.Style{Background: colors.Up()}
				}
				return core.Style{Background: colors.Faint()}
			}},
			core.Show{When: named, Then: func(*core.Scope) core.Node {
				return Label(name, TypeScope.Merge(core.Style{FlexShrink: core.Shrink(1), MaxWidth: core.Pt(96)}), colors.Muted, 1)
			}}, theme.Icon(lucide.ChevronDown, 15, colors.Muted),
		}}
}

// PushHeader is the header of a pushed page: back, what the page is about and what can be done with it.
type PushHeader struct {
	// Title is nil on a page that names itself under the header.
	Title func() string
	// Detail is a faint second line, and Avatar stands before both. With OnTitle they are one target.
	Detail  func() string
	Avatar  core.Node
	OnTitle func()
	// TitleID is the target's test id, and Scoped draws it as a choice of what the page shows, a chevron down at Detail.
	TitleID string
	Scoped  bool
	// Waiting is how many other conversations wait for the user, an orange count beside back.
	Waiting func() int
	// Lined draws a hairline below, over a thread that scrolls.
	Lined    bool
	Trailing core.Node
	// Back leaves the page. A level the page has open (InPage) closes first.
	Back func()
}

func (h PushHeader) Render(cx *core.Scope) core.Node {
	colors, levels := ColorsOf(cx), levelsKey.Use(cx)
	waiting := func() int {
		if h.Waiting == nil {
			return 0
		}
		return h.Waiting()
	}
	back := base.Button{TestID: "btn-mobile-back", LabelFunc: func() string {
		if n := waiting(); n > 0 {
			return locales.ShellBack(cx) + ", " + locales.PhoneWaitingElsewhere(cx, n)
		}
		return locales.ShellBack(cx)
	}, OnPress: func(core.PressEvent) {
		if levels == nil || !levels.Back(cx) {
			h.Back()
		}
	}, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, MinWidth: core.Pt(Target), Height: core.Pt(Target), FlexShrink: core.NoShrink}, StyleFunc: Pressed(cx), Children: []core.Node{
		theme.Icon(lucide.ChevronLeft, 27, colors.Text),
		core.Show{When: func() bool { return waiting() > 0 }, Then: func(*core.Scope) core.Node {
			return core.View{TestID: "back-waiting", Style: core.Style{MinWidth: core.Pt(22), Height: core.Pt(22), CornerRadius: 11, Padding: core.Symmetric(0, 6), Margin: core.Edges{Right: 6}, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: theme.Filled(colors.WaitingFill), Children: []core.Node{
				core.Text{ContentFunc: func() string { return strconv.Itoa(waiting()) }, NoFontScaling: true, Style: TypeMeta.Merge(core.Style{FontWeight: ui.Bold}), StyleFunc: theme.Colored(func() core.Color { return core.RGB(0x1A0C04) })},
			}}
		}},
	}}
	one := core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
	// marked puts the chevron of the target after the line it belongs to.
	marked := func(line core.Node, icon Icon) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2}, Children: []core.Node{line, theme.Icon(icon, 15, colors.Faint)}}
	}
	var lines []core.Node
	if h.Title != nil {
		title := core.Node(core.Text{Role: core.RoleHeader, ContentFunc: h.Title, MaxLines: 1, Style: TypeNavTitle.Merge(one), StyleFunc: theme.Colored(colors.Text)})
		if h.OnTitle != nil && !h.Scoped {
			title = marked(title, lucide.ChevronRight)
		}
		lines = append(lines, title)
	}
	if h.Detail != nil {
		lines = append(lines, core.Show{When: func() bool { return h.Detail() != "" }, Then: func(*core.Scope) core.Node {
			detail := core.Node(Label(h.Detail, TypeMeta.Merge(core.Style{LineHeight: 17}).Merge(one), colors.Faint, 1))
			if h.Scoped {
				detail = marked(detail, lucide.ChevronDown)
			}
			return detail
		}})
	}
	middle := []core.Node{core.View{Style: Grow, Children: lines}}
	if h.Avatar != nil {
		middle = append([]core.Node{h.Avatar}, middle...)
	}
	title := core.Node(core.View{Style: Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}), Children: middle})
	if h.OnTitle != nil {
		label := h.Title
		if h.Scoped {
			label = func() string { return h.Title() + ", " + h.Detail() }
		}
		title = base.Button{TestID: h.TitleID, LabelFunc: label, OnPress: func(core.PressEvent) { h.OnTitle() }, Style: Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(Target)}), StyleFunc: Pressed(cx), Children: middle}
	}
	kids := []core.Node{back, title}
	if first := firstKey.Use(cx); first != nil {
		kids[0] = core.Show{When: func() bool { return !first() || levels != nil && levels.Open() }, Then: func(*core.Scope) core.Node { return back }, Else: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Width: core.Pt(Inset - 4), FlexShrink: core.NoShrink}}
		}}
	}
	if h.Trailing != nil {
		kids = append(kids, h.Trailing)
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(56), Padding: core.Edges{Left: 4, Right: 6}, Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		if h.Lined {
			return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		}
		return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Background()}}
	}, Children: kids}
}

// PageHeader is a PushHeader with a title and at most one action.
func PageHeader(cx *core.Scope, title func() string, back func(), trailing core.Node) core.Node {
	return PushHeader{Title: title, Back: back, Trailing: trailing}
}

// Column scrolls a page's list, at most MaxWidth wide in the middle of a wider screen, with its last row clear of what lies over the page's end.
func Column(id string, children ...core.Node) core.Scroll {
	return core.Scroll{Behavior: Typing, TestID: id, Style: Fill, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(MaxWidth), AlignSelf: core.AlignCenter, Padding: core.Edges{Bottom: 12}, PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea}}, Children: children},
	}}
}

// Online reports whether the host answers (tracked). Everything that sends is disabled while it does not.
func Online(app *state.AppState) bool { return app.ConnStatus.Get() == "connected" }

// OfflineBar says that the host does not answer and since when, and dials it again. What the page showed last stays readable under it.
func OfflineBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ColorsOf(cx)
	return core.Show{When: func() bool { return !Online(app) }, Then: func(cx *core.Scope) core.Node {
		now := usageview.MinuteClock(cx)
		return core.View{TestID: "phone-offline", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 11, MinHeight: core.Pt(52), Margin: core.Edges{Left: DeckInset, Right: DeckInset, Bottom: 4}, Padding: core.Edges{Left: 14, Right: 6}, FlexShrink: core.NoShrink}.Merge(Rounded(RadiusCard)), StyleFunc: theme.Filled(colors.Surface2), Children: []core.Node{
			theme.Icon(lucide.WifiOff, 19, colors.Muted),
			Label(func() string {
				switch lost := app.LostAt.Get(); {
				case app.ConnStatus.Get() == "connecting":
					return locales.PhSettingsConnecting(cx)
				case app.ActiveHostNeedsPairing():
					return locales.PhonePairNeeded(cx, HostName(app))
				// Other computers still answer, so the bar says which one does not.
				case lost.IsZero() || slices.ContainsFunc(app.RemoteHosts(), func(h state.RemoteHost) bool { return h.Status == state.RemoteOnline }):
					return locales.PhoneOffline(cx, HostName(app))
				default:
					return lostFor(cx, now.Get().Sub(lost))
				}
			}, TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
			core.Show{When: func() bool { return app.ConnStatus.Get() == "connecting" }, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.Symmetric(0, 13)}, Children: []core.Node{ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted}}}
			}, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: app.ActiveHostNeedsPairing, Then: func(cx *core.Scope) core.Node {
					return TextAction(cx, "phone-pair-again", func() string { return locales.PhonePairAgain(cx) }, app.OpenAddHost)
				}, Else: func(cx *core.Scope) core.Node { return reconnect(cx, app) }}
			}},
		}}
	}}
}

// lostFor says how long ago the host stopped answering.
func lostFor(cx *core.Scope, d time.Duration) string {
	switch {
	case d < time.Minute:
		return locales.PhoneLostNow(cx)
	case d < time.Hour:
		return locales.PhoneLostMinutes(cx, int(d.Minutes()))
	case d < 48*time.Hour:
		return locales.PhoneLostHours(cx, int(d.Hours()))
	}
	return locales.PhoneLostDays(cx, int(d.Hours()/24))
}

// reconnect dials the current host again.
func reconnect(cx *core.Scope, app *state.AppState) core.Node {
	return TextAction(cx, "phone-reconnect", func() string { return locales.PhoneReconnect(cx) }, app.Reconnect)
}

// Unreached stands in for a page's content when there is none because its computer does not answer, with what brings it back when waiting is not enough. It stays empty until the first attempt has failed, which an ordinary start never sees.
func Unreached(cx *core.Scope, app *state.AppState) core.Node {
	failed := core.NewSignal(cx, false)
	cx.Effect(func() {
		if status := app.ConnStatus.Get(); status != "connecting" {
			failed.Set(status != "connected")
		}
	})
	return core.Show{When: failed.Get, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "phone-unreached", Children: []core.Node{EmptyList(cx, lucide.MonitorOff, func() string {
			if help := app.ConnHelp.Get(); help != "" {
				return help
			}
			return locales.PhoneUnreached(cx, HostName(app))
		})}}
	}}
}
