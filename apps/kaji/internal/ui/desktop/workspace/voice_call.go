package workspace

import (
	"cmp"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	callPanelWidth core.Points = 296
	callAvatar     core.Points = 104
	// callStage is the room around the avatar, which its rings fill at their largest.
	callStage core.Points = 176
	callKey   core.Points = 52
)

// callButton calls the agent of the session on screen, or hangs up while it is on the line.
func callButton(cx *core.Scope, app *state.AppState) core.Node {
	call := app.Call
	onLine := func() bool {
		id := call.SessionID.Get()
		return id != "" && id == app.SelectedSessionID.Get()
	}
	return core.Show{When: func() bool { return app.SelectedSession() != nil && call.Available() }, Then: func(cx *core.Scope) core.Node {
		return motion.IconButton{
			TestID:   "btn-call",
			Icon:     lucide.Phone,
			Size:     26,
			Selected: onLine,
			LabelFunc: func() string {
				if onLine() {
					return locales.CallHangUp(cx)
				}
				return locales.CallStart(cx)
			},
			OnPress: func() {
				if core.Untracked(cx, onLine) {
					call.HangUp()
				} else {
					call.Start(app.SelectedSessionID.GetUntracked())
				}
			},
		}
	}}
}

// CallPanel is the voice call: who is on the line, what is being said, and the speaker, the microphone and hanging up. It floats over the corner of the window, so the conversation and the rest of the app stay in use.
func CallPanel(cx *core.Scope, app *state.AppState) core.Node {
	call := app.Call
	return core.Show{When: func() bool { return call.SessionID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		session := func() protocol.SessionSnapshot {
			if a := app.Session(call.SessionID.Get()); a != nil {
				return *a
			}
			return protocol.SessionSnapshot{}
		}
		// A bot is called by its name and has a face; any other session goes by its title and its provider's mark.
		bot := func() protocol.Bot {
			bots, id := app.Bots.Bots.Get(), call.SessionID.Get()
			if i := slices.IndexFunc(bots, func(b protocol.Bot) bool { return id != "" && b.HomeSessionID == id }); i >= 0 {
				return bots[i]
			}
			return protocol.Bot{}
		}
		name := func() string { return cmp.Or(bot().Name, session().Title, session().Provider) }
		now := workspace.EverySecond(cx)
		status := func() string {
			if a := session(); len(a.PendingPermissions) > 0 {
				return theme.AttentionLabel(cx, state.AttentionPermission)
			}
			switch call.Phase() {
			case state.CallConnecting:
				return locales.CallConnecting(cx)
			case state.CallThinking:
				return locales.VoiceStateThinking(cx)
			case state.CallSpeaking:
				return locales.VoiceStateSpeaking(cx)
			case state.CallListening:
				if call.MicOff.Get() {
					return locales.VoiceStateMuted(cx)
				}
			}
			return locales.VoiceStateListening(cx)
		}
		lasted := func() string {
			if call.Phase() == state.CallConnecting {
				return ""
			}
			return workspace.FormatElapsed(max(now().Sub(call.StartedAt.Get()), 0).Truncate(time.Second))
		}
		return core.View{
			TestID:    "call-panel",
			Role:      core.RoleGroup,
			LabelFunc: func() string { return locales.CallPanel(cx, name()) },
			Style: core.Style{Position: core.Absolute, Top: core.Pt(92), Right: core.Pt(18), Width: core.Pt(callPanelWidth), ZIndex: 40, AlignItems: core.AlignCenter, Padding: core.Edges{Top: 16, Right: 18, Bottom: 20, Left: 18},
				CornerRadius: 22, BorderWidth: 1, Shadows: []core.BoxShadow{ui.Shadow(0, 12, 36, 0, core.RGBA(0, .22))}},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} },
			Children: []core.Node{
				motion.Button{
					TestID:    "call-name",
					LabelFunc: name,
					OnPress:   func(core.PressEvent) { app.OpenSession(call.SessionID.GetUntracked()) },
					Style:     core.Style{MaxWidth: core.Pct(100), Padding: core.Symmetric(3, 8), CornerRadius: 8},
					Children:  []core.Node{core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontSize: 15, FontWeight: ui.Semibold, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Text)}},
				},
				core.View{Style: core.Style{Direction: core.Row, Gap: 6, Height: core.Pt(18), AlignItems: core.AlignCenter}, Children: []core.Node{
					core.Text{TestID: "call-status", ContentFunc: status, MaxLines: 1, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Muted)},
					core.Text{TestID: "call-time", ContentFunc: lasted, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontVariant: core.FontTabularNums}, StyleFunc: theme.Colored(colors.Faint)},
				}},
				core.View{Style: core.Style{Width: core.Pt(callStage), Height: core.Pt(callStage), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
					callRing(cx, call, 1.62, .10),
					callRing(cx, call, 1.34, .18),
					core.Show{When: func() bool { return bot().ID != "" }, Then: func(*core.Scope) core.Node {
						return phone.FaceAvatar{Size: callAvatar, Face: func() string { return phone.BotFace(app, bot()) }}
					}, Else: func(*core.Scope) core.Node {
						provider := func() string { return session().Provider }
						extends := func() string { return app.ProviderExtends(provider()) }
						return phone.TileAvatar{Size: callAvatar, Tint: func() core.Color { return theme.ProviderFill(provider(), extends()) }, Provider: provider, Extends: extends}
					}},
				}},
				// The room for three lines is always there, so the buttons stay where they are.
				core.View{Style: core.Style{Width: core.Pct(100), Height: core.Pt(57), JustifyContent: core.JustifyCenter}, Children: []core.Node{
					core.Text{TestID: "call-caption", MaxLines: 3, ContentFunc: func() string { return cmp.Or(call.Problem.Get(), call.Caption.Get()) }, Style: core.Style{FontSize: 13, LineHeight: 19, TextAlign: core.TextAlignCenter}, StyleFunc: func() core.Style {
						if call.Problem.Get() != "" {
							return core.Style{Color: theme.StatusDanger(cx.Dark())}
						}
						return core.Style{Color: colors.Text()}
					}},
				}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 22, Margin: core.Edges{Top: 14}}, Children: []core.Node{
					callToggle(cx, "call-speaker", call.SpeakerOff.Get, lucide.Volume2, lucide.VolumeX, locales.CallSpeakerOff, locales.CallSpeakerOn, call.ToggleSpeaker),
					callToggle(cx, "call-mic", call.MicOff.Get, lucide.Mic, lucide.MicOff, locales.CallMicOff, locales.CallMicOn, call.ToggleMic),
					motion.IconButton{TestID: "call-hang-up", Icon: lucide.PhoneOff, Variant: ui.IconButtonFilled, Size: callKey, IconSize: 22, LabelFunc: func() string { return locales.CallHangUp(cx) },
						Fill: func() core.Color { return theme.StatusDanger(cx.Dark()) }, Tint: func() core.Color { return core.RGB(0xFFFFFF) }, OnPress: call.HangUp},
				}},
			},
		}
	}}
}

// callToggle is a round key that is inverted while what it controls is off.
func callToggle(cx *core.Scope, testID string, off func() bool, on, crossed func() *core.SVG, turnOff, turnOn func(*core.Scope) string, press func()) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.IconButton{
		TestID: testID, Variant: ui.IconButtonFilled, Size: callKey, IconSize: 22,
		Icon: func() *core.SVG {
			if off() {
				return crossed()
			}
			return on()
		},
		LabelFunc: func() string {
			if off() {
				return turnOn(cx)
			}
			return turnOff(cx)
		},
		Selected: off,
		Fill: func() core.Color {
			if off() {
				return colors.Text()
			}
			return colors.Inset()
		},
		Tint: func() core.Color {
			if off() {
				return colors.Raised()
			}
			return colors.Text()
		},
		OnPress: press,
	}
}

// callRing is a disc behind the avatar that swells to reach times its size with the voice: the agent's in the accent color, the user's in green.
func callRing(cx *core.Scope, call *state.CallState, reach float64, strength float32) core.Node {
	colors := ui.ColorsOf(cx)
	size := core.NewAnimatedValue(cx, 1)
	cx.Effect(func() {
		target := 1.0
		if p := call.Phase(); p == state.CallHearing || p == state.CallSpeaking {
			// Quiet speech shows too.
			target = 1 + (reach-1)*(.35+.65*float64(call.Level.Get()))
		}
		if cx.Env().ReduceMotion() {
			size.Set(target)
			return
		}
		cx.StartAnimation(core.Timing(size, target, core.TimingConfig{Duration: 140 * time.Millisecond, Easing: core.BezierEasing(core.EaseOut)}), nil)
	})
	return core.View{
		Style: core.Style{Position: core.Absolute, Left: core.Pt((callStage - callAvatar) / 2), Top: core.Pt((callStage - callAvatar) / 2), Width: core.Pt(callAvatar), Height: core.Pt(callAvatar), CornerRadius: callAvatar / 2, Opacity: core.Alpha(strength), Animated: &core.AnimatedStyle{Scale: size}},
		StyleFunc: func() core.Style {
			if call.Phase() == state.CallHearing {
				return core.Style{Background: theme.StatusSuccess(cx.Dark())}
			}
			return core.Style{Background: colors.Accent()}
		},
	}
}
