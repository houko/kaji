package pages

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	orderui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// PhoneCompose is what the compose key opens over any page (ShellUIState.ComposeOpen), for the person, session or project ShellUIState.ComposeTo names. It keeps its text until the host has taken it.
func PhoneCompose(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio) core.Node {
	sh, h := app.Shell, app.Home
	closed := func() *core.Signal[bool] { return core.NewSignal(cx, false) }
	w := &orderui.WorkCompose{
		App: app, Form: s.Orders.Form, Desk: s.Control,
		To: core.NewSignal(cx, orderui.WorkTo{}), Recents: core.NewPersisted(cx, "kaji.phone.recipients."+app.ActiveHostID.GetUntracked(), []string(nil), core.PersistOptions{}),
		Lined: core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string]), All: core.NewSignal(cx, ""),
		Finding: closed(), Projects: closed(), Branches: closed(), Checking: closed(), Options: closed(), Text: &core.Ref{},
	}
	// What the host does not take of a text for everyone goes back into the page.
	w.Desk.BroadcastEnded = func(text string, taken bool) {
		switch kept := w.All.GetUntracked(); {
		case !taken && kept == "":
			w.All.Set(text)
		case taken && kept == text:
			w.All.Set("")
		}
	}
	// A task taken back from Home, and a shortcut, ask for the sessions' side by raising FocusDispatch.
	cx.Effect(func() {
		if h.FocusDispatch.Get() {
			cx.Untrack(func() {
				h.FocusDispatch.Set(false)
				if !sh.ComposeOpen.Get() {
					sh.OpenCompose(state.ComposeTarget{Provider: h.Config.Get().Provider})
				} else if w.To.Get().Provider == "" {
					w.Choose(cx, orderui.WorkAgent(h.Config.Get().Provider))
				}
				cx.Post(w.Text.Focus)
			})
		}
	})
	// A mission that goes on, and a new one of the orders page, open the page with the form as it is, and the host's answer to an order closes it.
	cx.Effect(func() {
		on := w.Form.Ordering.Get()
		cx.Untrack(func() {
			if open := sh.ComposeOpen.Get(); on != open && (on || w.To.Get().Order()) {
				sh.ComposeOpen.Set(on)
			}
		})
	})
	cx.Effect(func() {
		open, target := sh.ComposeOpen.Get(), sh.ComposeTo.Get()
		cx.Untrack(func() {
			if open {
				w.Lined.Set(nil)
				w.Found = h.Draft()
				w.Begin(cx, target)
				return
			}
			w.Form.Ordering.Set(false)
			w.Unfill()
			for _, part := range []*core.Signal[bool]{w.Finding, w.Projects, w.Branches, w.Checking, w.Options} {
				part.Set(false)
			}
			sh.ComposeTo.Set(state.ComposeTarget{})
			sh.ComposeDictate.Set(false)
		})
	})
	// The page may open before the host has said who there is. Who comes later joins the line, and is chosen if the page waits for them.
	cx.Effect(func() {
		if !sh.ComposeOpen.Get() {
			return
		}
		w.Sessions()
		w.People()
		h.Config.Get()
		cx.Untrack(func() {
			if w.To.Get().Key == "" {
				typed := h.Draft()
				w.Begin(cx, sh.ComposeTo.Get())
				// What was typed for nobody yet goes to who is chosen now. What waited here for a session stays.
				if to := w.To.Get(); typed != w.Found && to.Key != "" && to.Provider == "" {
					waiting := w.Read(to)
					w.Write(to, typed)
					w.Write(orderui.WorkTo{}, waiting)
				}
			} else {
				w.Line()
			}
		})
	})
	// Home keeps a draft per project. One typed before the host has named its projects comes along to the first that shows.
	placed := core.Untracked(cx, h.Project) != nil
	cx.Effect(func() {
		on := h.Project() != nil
		cx.Untrack(func() {
			if on && !placed && sh.ComposeOpen.Get() {
				if !h.HasUnassigned() {
					w.Found = h.Draft()
				}
				h.CarryUnassigned()
			}
			placed = on
		})
	})
	// The session starts with Home's settings, so its provider is always the ringed one: a provider picked in the options takes the ring along, and new defaults of the host give way to it.
	cx.Effect(func() {
		provider := h.Config.Get().Provider
		cx.Untrack(func() {
			to := w.To.Get()
			switch {
			case !sh.ComposeOpen.Get() || to.Provider == "" || provider == "" || provider == to.Provider:
			case !h.ConfigChosen() && slices.Contains(w.Sessions(), to):
				h.SetProvider(to.Provider)
			default:
				w.To.Set(orderui.WorkAgent(provider))
			}
		})
	})
	cx.Cleanup(w.Close)
	return core.Show{When: sh.ComposeOpen.Get, Then: func(cx *core.Scope) core.Node {
		return core.Modal{TestID: "compose", Animation: core.ModalSlide, Presentation: core.ModalFullScreen, LabelFunc: func() string { return locales.PhoneNewConversation(cx) },
			OnRequestClose: func(string) {
				if w.Finding.GetUntracked() {
					w.Finding.Set(false)
					return
				}
				w.Close()
			},
			Style: core.Style{FlexGrow: 1}, StyleFunc: theme.Filled(phone.ColorsOf(cx).Background),
			Children: []core.Node{phone.PushPage(cx, w.Page), w.Sheets(cx)},
		}
	}}
}
