package shellkit

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// TailnetPanel controls either the computer's daemon or the app's outbound node. Authentication links never enter persisted UI state.
func TailnetPanel(cx *core.Scope, app *state.AppState, host bool, changed func(protocol.TailnetStatus)) core.Node {
	if !tailnet.Supported {
		return core.Group{}
	}
	colors := ui.ColorsOf(cx)
	status := core.NewSignal(cx, protocol.TailnetStatus{})
	failure := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	custom := core.NewSignal(cx, false)
	control := core.NewSignal(cx, "")
	id := "tailnet-device"
	if host {
		id = "tailnet-host"
	}
	if changed == nil {
		id = "settings-" + id
	}
	var timer *time.Timer
	var cancel context.CancelFunc
	var generation uint64
	stop := func() {
		generation++
		if timer != nil {
			timer.Stop()
		}
		if cancel != nil {
			cancel()
		}
	}
	cx.Cleanup(stop)
	var refresh func(string, bool)
	refresh = func(action string, openBrowser bool) {
		stop()
		seq := generation
		ctx, done := context.WithTimeout(context.Background(), 15*time.Second)
		cancel = done
		req := protocol.TailnetRequest{Action: action}
		if custom.GetUntracked() {
			req.ControlURL = strings.TrimSpace(control.GetUntracked())
		}
		cl := app.Client()
		offline := locales.TailnetOffline(cx)
		busy.Set(true)
		go func() {
			defer done()
			var st protocol.TailnetStatus
			var err error
			if host {
				if cl == nil {
					err = errors.New(offline)
				} else {
					st, err = cl.Tailnet(ctx, req)
				}
			} else {
				st, err = app.Tailnet.Manage(ctx, req)
			}
			cx.Post(func() {
				if seq != generation {
					return
				}
				busy.Set(false)
				if host && cl != app.Client() {
					return
				}
				if err != nil {
					failure.Set(err.Error())
					return
				}
				failure.Set("")
				status.Set(st)
				if st.ControlURL != "" {
					custom.Set(true)
					control.Set(st.ControlURL)
				}
				if changed != nil {
					changed(st)
				}
				if openBrowser && st.AuthURL != "" {
					openBrowser = false
					cx.OpenURL(st.AuthURL, nil)
				}
				if st.State != "Off" && st.IP == "" && st.State != "Stopped" {
					timer = time.AfterFunc(2*time.Second, func() {
						cx.Post(func() {
							if seq == generation {
								refresh("status", openBrowser)
							}
						})
					})
				}
			})
		}()
	}
	if host {
		cx.Effect(func() {
			_ = app.ConnGen.Get()
			if changed == nil && app.PairDialogOpen.Get() {
				stop()
				return
			}
			if app.ActiveHostID.Get() == "local" && app.ConnStatus.Get() == "connected" {
				cx.Untrack(func() { refresh("status", false) })
			} else {
				stop()
				status.Set(protocol.TailnetStatus{})
			}
		})
	} else {
		refresh("status", false)
	}
	return core.View{TestID: id, Style: core.Style{Gap: 8}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}, Children: []core.Node{
				core.Text{ContentFunc: func() string {
					if status.Get().ControlURL != "" {
						return "Headscale"
					}
					return "Tailscale"
				}, Style: core.Style{FontSize: 14}, StyleFunc: theme.Colored(colors.Text)},
				theme.Textf(func() string {
					st := status.Get()
					if st.IP != "" {
						return st.IP
					}
					switch st.State {
					case "Off", "Stopped":
						if host {
							return locales.TailnetHost(cx)
						}
						return locales.TailnetDevice(cx)
					case "NeedsMachineAuth":
						return locales.TailnetApprove(cx)
					case "NeedsLogin":
						return locales.TailnetOffline(cx)
					default:
						return locales.TailnetConnecting(cx)
					}
				}, 12, ui.Regular, colors.Muted),
			}},
			core.Show{When: func() bool { return status.Get().State != "" && status.Get().State != "Off" }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: id + "-logout", TextFunc: func() string { return locales.TailnetSignOut(cx) }, Variant: ui.ButtonGhost, Disabled: busy.Get, OnPress: func() { refresh("logout", false) }}
			}},
		}},
		core.Show{When: func() bool { return failure.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.Group{theme.Textf(failure.Get, 12, ui.Regular, colors.Danger), motion.Action{Icon: lucide.RefreshCw, TextFunc: func() string { return locales.StudioRetry(cx) }, Variant: ui.ButtonGhost, OnPress: func() { refresh("status", false) }}}
		}},
		core.Show{When: func() bool { return status.Get().State == "Off" }, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				core.Show{When: custom.Get, Then: func(cx *core.Scope) core.Node {
					return motion.Input{TestID: id + "-control", Value: control.Get, OnChange: control.Set, LabelFunc: func() string { return locales.TailnetControl(cx) }, Placeholder: "https://headscale.example.com"}
				}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap}, Children: []core.Node{
					motion.Action{TestID: id + "-login", Icon: lucide.LogIn, TextFunc: func() string {
						if custom.Get() {
							return "Headscale"
						}
						return locales.TailnetSignIn(cx)
					}, Variant: ui.ButtonSecondary, Disabled: func() bool { return busy.Get() || custom.Get() && strings.TrimSpace(control.Get()) == "" }, OnPress: func() { refresh("login", true) }},
					motion.Action{TestID: id + "-custom", TextFunc: func() string {
						if custom.Get() {
							return locales.TailnetStandard(cx)
						}
						return locales.TailnetCustom(cx)
					}, Variant: ui.ButtonGhost, OnPress: func() { custom.Set(!custom.GetUntracked()) }},
				}},
			}
		}},
		core.Show{When: func() bool {
			st := status.Get()
			return st.IP == "" && (st.AuthURL != "" || st.State == "NeedsLogin" || st.State == "Stopped")
		}, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: id + "-continue", TextFunc: func() string { return locales.TailnetBrowser(cx) }, Icon: lucide.ExternalLink, Variant: ui.ButtonSecondary, OnPress: func() {
				if u := status.GetUntracked().AuthURL; u != "" {
					cx.OpenURL(u, nil)
				} else {
					refresh("login", true)
				}
			}}
		}},
	}}
}
