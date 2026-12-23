package phone

import (
	"slices"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Fill takes the room a page has.
var Fill = core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), MinWidth: core.Pt(0)}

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

// TabHeader is the header of a tab's root page: its title, the page's own actions, the computer it shows and the user's portrait, which opens Settings. The bar that says the computer is offline stands under it.
func TabHeader(cx *core.Scope, app *state.AppState, title func() string, scope core.Node, actions ...core.Node) core.Node {
	colors := ColorsOf(cx)
	kids := []core.Node{core.Text{Role: core.RoleHeader, ContentFunc: title, MaxLines: 1, Style: TypeTitle.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(72)}), StyleFunc: ui.Colored(colors.Text)}}
	if scope != nil {
		kids = append(kids, scope)
	}
	kids = append(append(kids, HostScope(cx, app)), actions...)
	kids = append(kids, base.Button{TestID: "open-settings", LabelFunc: func() string { return locales.NavSettings(cx) }, OnPress: func(core.PressEvent) { app.Shell.OpenSettings() },
		Style: core.Style{Width: core.Pt(Target), Height: core.Pt(Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: pressed(cx),
		Children: []core.Node{FaceAvatar{Size: AvatarOwner, Face: func() string { return Owner }}}})
	return core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(56), Padding: core.Edges{Left: Inset, Right: 8}}, Children: kids},
		OfflineBar(cx, app),
	}}
}

// ScopeButton is a choice beside a page's title that narrows what the page shows.
func ScopeButton(cx *core.Scope, id string, label, text func() string, press func()) core.Node {
	return scopeButton(cx, id, label, text, nil, press)
}

func scopeButton(cx *core.Scope, id string, label, text func() string, lead core.Node, press func()) core.Node {
	colors := ColorsOf(cx)
	kids := []core.Node{Label(text, TypeScope.Merge(core.Style{MaxWidth: core.Pt(96)}), colors.Muted, 1), ui.Icon(lucide.ChevronDown, 15, colors.Muted)}
	if lead != nil {
		kids = append([]core.Node{lead}, kids...)
	}
	return base.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { press() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(Target), Padding: core.Symmetric(0, 6), FlexShrink: core.Shrink(1), MinWidth: core.Pt(Target)}, StyleFunc: pressed(cx), Children: kids}
}

// HostName is the name of the computer the app shows.
func HostName(app *state.AppState) string {
	id := app.ActiveHostID.Get()
	for _, h := range app.Hosts.Get() {
		if h.ID == id && h.Name != "" {
			return h.Name
		}
	}
	return id
}

// HostScope names the computer the page shows, with a dot that goes out while it does not answer, and opens the list of paired ones.
func HostScope(cx *core.Scope, app *state.AppState) core.Node {
	colors := ColorsOf(cx)
	return scopeButton(cx, "home-host", func() string { return locales.HomeHost(cx) + ", " + HostName(app) }, func() string { return HostName(app) }, core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		if Online(app) {
			return core.Style{Background: colors.Up()}
		}
		return core.Style{Background: colors.Faint()}
	}}, func() { app.Shell.HostsOpen.Set(true) })
}

// HeaderText is a header's text button.
func HeaderText(cx *core.Scope, id string, text func() string, press func()) core.Node {
	return base.Button{TestID: id, LabelFunc: text, OnPress: func(core.PressEvent) { press() }, Style: core.Style{MinHeight: core.Pt(Target), Padding: core.Symmetric(0, 10), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: pressed(cx),
		Children: []core.Node{Label(text, TypeButton.Merge(core.Style{FontWeight: ui.Medium}), ColorsOf(cx).Muted, 1)}}
}

// PushHeader is the header of a pushed page: back, what the page is about and what can be done with it.
type PushHeader struct {
	Title func() string
	// Detail is a faint second line, and Avatar stands before both. With OnTitle they are one target.
	Detail  func() string
	Avatar  core.Node
	OnTitle func()
	// TitleID is the target's test id.
	TitleID string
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
	}, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, MinWidth: core.Pt(Target), Height: core.Pt(Target), FlexShrink: core.NoShrink}, StyleFunc: pressed(cx), Children: []core.Node{
		ui.Icon(lucide.ChevronLeft, 27, colors.Text),
		core.Show{When: func() bool { return waiting() > 0 }, Then: func(*core.Scope) core.Node {
			return core.View{TestID: "back-waiting", Style: core.Style{MinWidth: core.Pt(22), Height: core.Pt(22), CornerRadius: 11, Padding: core.Symmetric(0, 6), Margin: core.Edges{Right: 6}, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: ui.Filled(colors.WaitingFill), Children: []core.Node{
				core.Text{ContentFunc: func() string { return strconv.Itoa(waiting()) }, NoFontScaling: true, Style: TypeMeta.Merge(core.Style{FontWeight: ui.Bold}), StyleFunc: func() core.Style {
					if cx.Dark() {
						return core.Style{Color: core.RGB(0x1A0C04)}
					}
					return core.Style{Color: core.RGB(0xFFFFFF)}
				}},
			}}
		}},
	}}
	fill := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	lines := []core.Node{core.Text{Role: core.RoleHeader, ContentFunc: h.Title, MaxLines: 1, Style: TypeNavTitle, StyleFunc: ui.Colored(colors.Text)}}
	if h.OnTitle != nil {
		lines[0] = core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2}, Children: []core.Node{
			core.Text{Role: core.RoleHeader, ContentFunc: h.Title, MaxLines: 1, Style: TypeNavTitle.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Text)},
			ui.Icon(lucide.ChevronRight, 15, colors.Faint),
		}}
	}
	if h.Detail != nil {
		lines = append(lines, core.Show{When: func() bool { return h.Detail() != "" }, Then: func(*core.Scope) core.Node {
			return Label(h.Detail, TypeMeta.Merge(core.Style{LineHeight: 17}), colors.Faint, 1)
		}})
	}
	middle := []core.Node{core.View{Style: fill, Children: lines}}
	if h.Avatar != nil {
		middle = append([]core.Node{h.Avatar}, middle...)
	}
	title := core.Node(core.View{Style: fill.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}), Children: middle})
	if h.OnTitle != nil {
		title = base.Button{TestID: h.TitleID, LabelFunc: h.Title, OnPress: func(core.PressEvent) { h.OnTitle() }, Style: fill.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(Target)}), StyleFunc: pressed(cx), Children: middle}
	}
	kids := []core.Node{back, title}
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
	return core.Scroll{TestID: id, Style: Fill, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(MaxWidth), AlignSelf: core.AlignCenter, Padding: core.Edges{Bottom: 12}, PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea}}, Children: children},
	}}
}

// AllClear stands in for a list of what waits when nothing does.
func AllClear(cx *core.Scope, id string) core.Node {
	colors := ColorsOf(cx)
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(52), Padding: core.Symmetric(0, Inset)}, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(avatarSize), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Icon(lucide.CircleCheck, 22, colors.Up)}},
		Label(func() string { return locales.PhoneAllClear(cx) }, TypeBody.Merge(core.Style{FlexShrink: core.Shrink(1)}), colors.Muted, 2),
	}}
}

// Online reports whether the host answers (tracked). Everything that sends is disabled while it does not.
func Online(app *state.AppState) bool { return app.ConnStatus.Get() == "connected" }

// OfflineBar says that the host does not answer and since when, and dials it again. What the page showed last stays readable under it.
func OfflineBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ColorsOf(cx)
	return core.Show{When: func() bool { return !Online(app) }, Then: func(cx *core.Scope) core.Node {
		now := usageview.MinuteClock(cx)
		return core.View{TestID: "phone-offline", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 11, MinHeight: core.Pt(52), Margin: core.Edges{Left: DeckInset, Right: DeckInset, Bottom: 4}, Padding: core.Edges{Left: 14, Right: 6}, FlexShrink: core.NoShrink}.Merge(Rounded(RadiusCard)), StyleFunc: ui.Filled(colors.Surface2), Children: []core.Node{
			ui.Icon(lucide.WifiOff, 19, colors.Muted),
			Label(func() string {
				switch lost := app.LostAt.Get(); {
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
	return TextAction(cx, "phone-reconnect", func() string { return locales.PhoneReconnect(cx) }, func() {
		id := app.ActiveHostID.GetUntracked()
		for _, h := range app.Hosts.GetUntracked() {
			if h.ID == id {
				go app.ConnectHost(h)
				return
			}
		}
	})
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
