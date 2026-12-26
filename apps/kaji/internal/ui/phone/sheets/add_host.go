package sheets

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// AddHostForm is what the add computer dialog and its phone sheet share.
type AddHostForm struct {
	Name, Link, Err *core.Signal[string]
	TailnetReady    *core.Signal[bool]
	// scanned is the link a QR code held and the name of its computer, which forget drops.
	Scanned      func() (link, host string)
	Forget       func()
	Scan, Submit func()
	// added runs once submit has saved the computer, and read once a code was scanned.
	Added, Read *func()
	// anyTLS takes what a pasted anytls:// link leaves open.
	AnyTLS formdata.AnyTLSForm
}

// joinPhase is how far the first connection to a computer just added has come.
type joinPhase int

const (
	joinNone joinPhase = iota
	joinDialing
	// joinRefused is a code the computer does not take: it was used already, or expired.
	joinRefused
	joinUnreached
)

// joinRun is the first connection to a computer just added. It outlives the dials in the background, which go on after one has failed.
type joinRun struct {
	host state.HostEntry
	// fresh is a computer that was not paired before, and previous the one the app showed until then.
	fresh    bool
	previous string
	gen      uint64
	// dialed is on once a dial of this run has begun, so that the end of an earlier one is not taken for its own.
	dialed bool
}

// AddHostSheet adds a computer on a phone: one link, scanned or pasted, and then how the connection to it goes. A name is only asked for with a bare address, since an invitation brings its own, and the sign-in to Tailscale only shows for an invitation that needs it.
func AddHostSheet(cx *core.Scope, app *state.AppState, f AddHostForm) core.Node {
	phase := core.NewSignal(cx, joinNone)
	help := core.NewSignal(cx, "")
	name := core.NewSignal(cx, "")
	run := &joinRun{}
	link := core.NewMemo(cx, func() string {
		if scanned, _ := f.Scanned(); scanned != "" {
			return scanned
		}
		return strings.TrimSpace(f.Link.Get())
	})
	overTailnet := core.NewMemo(cx, func() bool {
		offer, err := relay.DecodePairingURL(link.Get())
		return err == nil && offer.TailnetURL != "" && tailnet.Supported
	})
	close := func() { app.AddHostOpen.Set(false) }
	// A scan needs nothing more from the user, unless they have to sign in first.
	*f.Read = func() {
		phase.Set(joinNone)
		cx.PlayHaptic(core.HapticSelection)
		if !core.Untracked(cx, overTailnet.Get) {
			f.Submit()
		}
	}
	cx.Effect(func() {
		if scanned, _ := f.Scanned(); scanned != "" && overTailnet.Get() && f.TailnetReady.Get() && phase.Get() == joinNone {
			cx.Untrack(f.Submit)
		}
	})
	var known []string
	previous := ""
	submit := f.Submit
	f.Submit = func() {
		known, previous = nil, app.ActiveHostID.GetUntracked()
		for _, h := range app.Hosts.GetUntracked() {
			known = append(known, h.ID)
		}
		submit()
	}
	*f.Added = func() {
		host := core.Untracked(cx, app.DialedHost)
		*run = joinRun{host: host, fresh: !slices.Contains(known, host.ID), previous: previous, gen: app.ConnGen.GetUntracked(), dialed: previous != host.ID}
		name.Set(host.Name)
		help.Set("")
		f.Forget()
		phase.Set(joinDialing)
	}
	// A computer that refused the code of its first pairing is not kept: it would be dialed forever. The app goes back to the one it showed. One that was paired before keeps that pairing (AppState.saveAndConnectHost).
	drop := func() {
		refused := run.host
		remove := func() {
			if slices.ContainsFunc(app.Hosts.GetUntracked(), func(h state.HostEntry) bool { return h.ID == refused.ID && h.Token == refused.Token }) {
				app.RemoveHost(refused.ID)
			}
		}
		i := slices.IndexFunc(app.Hosts.GetUntracked(), func(h state.HostEntry) bool { return h.ID == run.previous })
		if i < 0 {
			remove()
			return
		}
		before := app.Hosts.GetUntracked()[i]
		go func() {
			app.ConnectHost(before)
			app.Scope.Post(remove)
		}()
	}
	cx.Effect(func() {
		current, status, gen, refused, hint := app.ActiveHostID.Get(), app.ConnStatus.Get(), app.ConnGen.Get(), app.RefusedHostID.Get() == run.host.ID, app.ConnHelp.Get()
		if at := phase.Get(); at == joinNone || at == joinRefused || current != run.host.ID {
			return
		}
		cx.Untrack(func() {
			switch {
			case status == "connected" && gen > run.gen:
				phase.Set(joinNone)
				if app.AddHostOpen.GetUntracked() {
					cx.PlayHaptic(core.HapticSuccess)
					close()
				}
			case status == "connecting":
				run.dialed = true
			case status != "error" || !run.dialed || phase.GetUntracked() != joinDialing:
			case hint == "" && refused:
				phase.Set(joinRefused)
				if run.fresh {
					drop()
				}
			default:
				help.Set(hint)
				phase.Set(joinUnreached)
			}
		})
	})
	cx.Effect(func() {
		if !app.AddHostOpen.Get() {
			phase.Set(joinNone)
		}
	})
	again := func() {
		phase.Set(joinNone)
		f.Scan()
	}
	retry := func() {
		run.gen, run.dialed = app.ConnGen.GetUntracked(), false
		phase.Set(joinDialing)
		go app.ConnectHost(run.host)
	}
	return phone.Sheet{TestID: "add-host-dialog", Open: app.AddHostOpen.Get, OnClose: close, Title: func() string { return locales.PhoneAddComputer(cx) }, Children: []core.Node{
		core.Show{When: func() bool { return phase.Get() == joinNone }, Then: func(cx *core.Scope) core.Node {
			return addHostLink(cx, app, f, link, overTailnet)
		}, Else: func(cx *core.Scope) core.Node {
			return joinView(cx, phase.Get, name.Get, help.Get, retry, again, func() { phase.Set(joinNone) })
		}},
	}}
}

// joinView is how the connection to the computer goes: it is being dialed, it refused the code, or it does not answer. What can be done about it stands below.
func joinView(cx *core.Scope, phase func() joinPhase, name, help func() string, retry, scan, paste func()) core.Node {
	colors := phone.ColorsOf(cx)
	camera := cx.Env().CanScanCode
	view := func(id string, mark core.Node, text func() string, actions ...core.Node) core.Node {
		return core.View{TestID: id, Style: core.Style{Gap: 20, Padding: core.Edges{Top: 20, Left: phone.Inset, Right: phone.Inset, Bottom: 16}}, Children: []core.Node{
			core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 14, Padding: core.Symmetric(0, phone.Inset)}, Children: []core.Node{
				core.View{Style: core.Style{Height: core.Pt(48), JustifyContent: core.JustifyCenter}, Children: []core.Node{mark}},
				phone.Label(text, phone.TypeLabel.Merge(core.Style{TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(320)}), colors.Text, 0),
			}},
			core.View{Style: core.Style{Gap: 8}, Children: actions},
		}}
	}
	rescan := func(kind phone.Kind) core.Node {
		return core.Show{When: camera, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "settings-pair-scan", Kind: kind, Icon: lucide.QrCode, Text: func() string { return locales.PhSettingsScanAgain(cx) }, OnPress: scan}
		}}
	}
	link := func(cx *core.Scope) core.Node {
		kind := phone.Plain
		if !core.Untracked(cx, camera) {
			kind = phone.Primary
		}
		return phone.Button{TestID: "settings-pair-link", Kind: kind, Text: func() string { return locales.PhonePairingLink(cx) }, OnPress: paste}
	}
	return core.Show{When: func() bool { return phase() == joinRefused }, Then: func(cx *core.Scope) core.Node {
		return view("settings-pair-refused", theme.Icon(lucide.ShieldX, 40, colors.Danger), func() string { return locales.PhSettingsRefused(cx, name()) }, rescan(phone.Primary), link(cx))
	}, Else: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return phase() == joinUnreached }, Then: func(cx *core.Scope) core.Node {
			return view("settings-pair-unreached", theme.Icon(lucide.MonitorOff, 40, colors.Muted), func() string { return cmp.Or(help(), locales.PhSettingsNoAnswer(cx, name())) },
				phone.Button{TestID: "settings-pair-retry", Kind: phone.Primary, Text: func() string { return locales.PhSettingsRetry(cx) }, OnPress: retry}, rescan(phone.Secondary))
		}, Else: func(cx *core.Scope) core.Node {
			return view("settings-pair-joining", ui.Spinner{Size: 34, LineWidth: 3, Tint: colors.AccentText}, func() string { return locales.PhSettingsJoining(cx, name()) })
		}}
	}}
}

// addHostLink takes the link. Until there is one the camera is the first choice.
func addHostLink(cx *core.Scope, app *state.AppState, f AddHostForm, link *core.Memo[string], overTailnet *core.Memo[bool]) core.Node {
	colors := phone.ColorsOf(cx)
	bare := func() bool { return strings.HasPrefix(link.Get(), "ws://") || strings.HasPrefix(link.Get(), "wss://") }
	behind := func() bool { return anytls.IsURI(link.Get()) }
	namesDaemon := func() bool {
		t, err := anytls.ParseURI(link.Get())
		return err != nil || t.Daemon != ""
	}
	field := func(id string, value *core.Signal[string], label func() string) core.Node {
		return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{phone.Field{TestID: id, Exact: true, Value: value.Get, OnChange: func(v string) { value.Set(v); f.Err.Set("") }, OnSubmit: func() { f.Submit() }, Placeholder: label}}}
	}
	wait := func() bool { return link.Get() == "" || overTailnet.Get() && !f.TailnetReady.Get() }
	set := func(v string) { f.Link.Set(v); f.Err.Set("") }
	connect := func(kind phone.Kind) core.Node {
		return phone.Button{TestID: "add-host-submit", Kind: kind, Text: func() string { return locales.HostConnect(cx) }, Disabled: wait, OnPress: func() { f.Submit() }}
	}
	scan := func(kind phone.Kind) core.Node {
		return phone.Button{TestID: "add-host-scan", Kind: kind, Icon: lucide.QrCode, Text: func() string { return locales.SettingsPairingScan(cx) }, OnPress: f.Scan}
	}
	return core.View{Style: core.Style{Gap: 12, Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Top: 4, Bottom: 16}}, Children: []core.Node{
		core.Show{When: func() bool { l, _ := f.Scanned(); return l != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "add-host-scanned", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(phone.Target)}, Children: []core.Node{
				theme.Icon(lucide.Monitor, 21, colors.Muted),
				phone.Label(func() string { _, host := f.Scanned(); return host }, phone.TypeLabel.Merge(core.Style{FlexShrink: core.Shrink(1)}), colors.Text, 1),
			}}
		}, Else: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{phone.Field{TestID: "add-host-url", Mono: true, Keyboard: core.KeyboardURL, Value: f.Link.Get, OnChange: set, OnSubmit: func() { f.Submit() }, Placeholder: func() string { return locales.PhonePairingLink(cx) }}}}
		}},
		core.Show{When: func() bool { return behind() && !namesDaemon() }, Then: func(cx *core.Scope) core.Node {
			return field("add-host-anytls-daemon", f.AnyTLS.Daemon, func() string { return locales.HostAnyTLSDaemon(cx) })
		}},
		core.Show{When: behind, Then: func(cx *core.Scope) core.Node {
			return field("add-host-anytls-credential", f.AnyTLS.Credential, func() string { return locales.HostAnyTLSCredential(cx) })
		}},
		core.Show{When: func() bool { return bare() || behind() }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{phone.Field{TestID: "add-host-name", Value: f.Name.Get, OnChange: func(v string) { f.Name.Set(v) }, OnSubmit: func() { f.Submit() }, Placeholder: func() string { return locales.ProjectsName(cx) }}}}
		}},
		core.Show{When: func() bool { return f.Err.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "add-host-error", Children: []core.Node{phone.Label(f.Err.Get, phone.TypeBody, colors.Danger, 0)}}
		}},
		core.Show{When: func() bool { return app.AddHostOpen.Get() && overTailnet.Get() }, Then: func(cx *core.Scope) core.Node {
			f.TailnetReady.Set(false)
			return shellkit.TailnetPanel(cx, app, false, func(st protocol.TailnetStatus) {
				f.TailnetReady.Set(st.IP != "")
				if st.IP != "" && f.Err.GetUntracked() == locales.TailnetLoginNeeded(cx) {
					f.Err.Set("")
				}
			})
		}},
		core.View{Style: core.Style{Gap: 8, Margin: core.Edges{Top: 4}}, Children: []core.Node{
			core.Show{When: func() bool { return link.Get() == "" && cx.Env().CanScanCode() }, Then: func(*core.Scope) core.Node {
				return core.Group{scan(phone.Primary), connect(phone.Secondary)}
			}, Else: func(cx *core.Scope) core.Node {
				return core.Group{connect(phone.Primary), core.Show{When: cx.Env().CanScanCode, Then: func(*core.Scope) core.Node { return scan(phone.Secondary) }}}
			}},
		}},
	}}
}
