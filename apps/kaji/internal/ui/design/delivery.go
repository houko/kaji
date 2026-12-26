package design

import (
	"sort"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func deliveryPanel(cx *core.Scope, app *state.AppState, review *core.Signal[*state.DesignDelivery], html func() string) core.Node {
	return core.Show{When: func() bool { return review.Get() != nil }, Then: func(cx *core.Scope) core.Node {
		d := *review.GetUntracked()
		d.Checks = append([]state.DesignCheck(nil), d.Checks...)
		rec := core.NewSignalFunc(cx, d, nil)
		active := core.NewSignal(cx, 0)
		colors := ui.ColorsOf(cx)
		update := func(change func(*state.DesignDelivery)) {
			r := rec.GetUntracked()
			r.Checks = append([]state.DesignCheck(nil), r.Checks...)
			change(&r)
			rec.Set(r)
			if !d.Submitted {
				app.SaveDelivery(r)
			}
		}
		field := func(id string, label func(*core.Scope) string, get func(state.DesignDelivery) string, set func(*state.DesignDelivery, string)) core.Node {
			text := func() string { return label(cx) }
			return core.View{Style: core.Style{Gap: 3}, Children: []core.Node{theme.Textf(text, 12, ui.Medium, colors.Muted), motion.Input{TestID: "delivery-" + id, LabelFunc: text, Value: func() string { return get(rec.Get()) }, OnChange: func(v string) { update(func(r *state.DesignDelivery) { set(r, v) }) }}}}
		}
		close := func() {
			if d.Submitted || app.SaveDelivery(rec.GetUntracked()) {
				review.Set(nil)
			}
		}
		labels := map[string]func(*core.Scope) string{"default": locales.DeliveryDefault, "running": locales.DeliveryRunning, "failure": locales.DeliveryFailed, "readonly": locales.DeliveryReadOnly}
		states := []string{"default", "running", "failure", "readonly"}
		status := func(outcome string) string {
			if outcome == "pass" {
				return locales.DeliveryPass(cx)
			}
			if outcome == "fail" {
				return locales.DeliveryFail(cx)
			}
			return locales.DeliveryPending(cx)
		}
		previous := core.NewSignal(cx, false)
		content := []core.Node{
			theme.Textf(func() string {
				desc := d.Source + " · " + d.Digest[:12]
				if d.Parent != "" {
					desc += " · " + locales.DeliveryOriginal(cx) + " " + d.Parent
				}
				if a := app.Session(d.Session); a != nil {
					desc += " · " + a.Title
				}
				return desc
			}, 12, ui.Medium, colors.Muted),
		}
		var history []string
		for _, r := range app.Deliveries.GetUntracked() {
			if r.Workspace == d.Workspace && r.Host == d.Host && r.Source == d.Source && r.Digest != d.Digest && r.Submitted {
				var b strings.Builder
				b.WriteString(r.Digest[:12])
				b.WriteString(" · ")
				b.WriteString(r.Task)
				for _, c := range r.Checks {
					b.WriteByte('\n')
					b.WriteString(labels[c.State](cx))
					b.WriteString(" · ")
					b.WriteString(c.Step)
					b.WriteString(" · ")
					b.WriteString(status(c.Result))
					b.WriteByte(' ')
					b.WriteString(c.Evidence)
				}
				history = append(history, b.String())
			}
		}
		if len(history) > 0 {
			sort.Strings(history)
			content = append(content, motion.Action{Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string { return locales.DeliveryHistory(cx) }, OnPress: func() { previous.Set(!previous.GetUntracked()) }},
				core.Show{When: previous.Get, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return strings.Join(history, "\n\n") }, 12, ui.Regular, colors.Muted)
				}})
		}
		if !d.Submitted {
			content = append(content, field("task", locales.DeliveryTask, func(r state.DesignDelivery) string { return r.Task }, func(r *state.DesignDelivery, v string) { r.Task = v }),
				field("stop", locales.DeliveryStop, func(r state.DesignDelivery) string { return r.Stop }, func(r *state.DesignDelivery, v string) { r.Stop = v }))
		} else {
			content = append(content, theme.Textf(func() string { return d.Task + " · " + d.Stop }, 14, ui.Medium, colors.Text))
		}
		tabs := []core.Node{}
		for _, key := range states {
			index := func(r state.DesignDelivery) int {
				for i, c := range r.Checks {
					if c.State == key {
						return i
					}
				}
				return -1
			}
			tabs = append(tabs, core.Show{When: func() bool { return !d.Submitted || index(rec.Get()) >= 0 }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "delivery-state-" + key, Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string {
					r := rec.Get()
					i := index(r)
					name := labels[key](cx)
					if i < 0 {
						return "+ " + name
					}
					if d.Submitted {
						name += " · " + status(r.Checks[i].Result)
					}
					if i == active.Get() {
						return "• " + name
					}
					return name
				}, OnPress: func() {
					i := index(rec.GetUntracked())
					if i < 0 && !d.Submitted {
						update(func(r *state.DesignDelivery) {
							i = len(r.Checks)
							r.Checks = append(r.Checks, state.DesignCheck{State: key})
						})
					}
					if i >= 0 {
						active.Set(i)
					}
				}}
			}})
		}
		content = append(content, core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: tabs}, core.Dynamic(func(cx *core.Scope) core.Node {
			i := active.Get()
			check := func() state.DesignCheck {
				r := rec.Get()
				if i >= len(r.Checks) {
					return state.DesignCheck{}
				}
				return r.Checks[i]
			}
			checkField := func(id string, l func(*core.Scope) string, f func(*state.DesignCheck) *string) core.Node {
				return field(id, l, func(r state.DesignDelivery) string {
					if i >= len(r.Checks) {
						return ""
					}
					return *f(&r.Checks[i])
				}, func(r *state.DesignDelivery, v string) {
					if i < len(r.Checks) {
						*f(&r.Checks[i]) = v
					}
				})
			}
			var fields []core.Node
			if !d.Submitted {
				fields = append(fields, checkField("change", locales.DeliveryChange, func(c *state.DesignCheck) *string { return &c.Change }),
					checkField("target", locales.DeliveryTarget, func(c *state.DesignCheck) *string { return &c.Target }),
					checkField("step", locales.DeliveryStep, func(c *state.DesignCheck) *string { return &c.Step }))
				if i > 0 {
					fields = append(fields, motion.Action{TestID: "delivery-discard", Style: core.Style{AlignSelf: core.AlignStart}, Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string { return locales.ShellDiscard(cx) }, OnPress: func() {
						active.Set(0)
						update(func(r *state.DesignDelivery) { r.Checks = append(r.Checks[:i], r.Checks[i+1:]...) })
					}})
				}
			} else {
				fields = append(fields, theme.Textf(func() string { c := check(); return c.Change + " → " + c.Target + "\n" + c.Step }, 14, ui.Regular, colors.Text),
					checkField("evidence", locales.DeliveryEvidence, func(c *state.DesignCheck) *string { return &c.Evidence }))
				var actions []core.Node
				for _, outcome := range []string{"pass", "fail", ""} {
					actions = append(actions, motion.Action{TestID: "delivery-result-" + outcome, Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { return status(outcome) }, Disabled: func() bool {
						return check().Result == outcome || outcome != "" && strings.TrimSpace(check().Evidence) == ""
					}, OnPress: func() { update(func(r *state.DesignDelivery) { r.Checks[i].Result = outcome }) }})
				}
				fields = append(fields, core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: actions})
			}
			return core.View{Style: core.Style{Gap: 8}, Children: fields}
		}))
		return core.View{TestID: "design-confirm", Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MaxWidth: core.Pt(540), Padding: core.All(14), Gap: 10}, Children: []core.Node{
			theme.Textf(func() string {
				if d.Submitted {
					return locales.DeliveryReview(cx)
				}
				return locales.DesignConfirm(cx)
			}, 15, ui.Semibold, colors.Text),
			core.Scroll{Style: fill, Children: []core.Node{core.View{Style: core.Style{Gap: 9}, Children: content}}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 8, JustifyContent: core.JustifyEnd}, Children: []core.Node{
				motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, OnPress: close},
				motion.Action{TestID: "design-confirm-implement", TextFunc: func() string {
					if d.Submitted {
						return locales.DeliverySave(cx)
					}
					return locales.DesignImplement(cx)
				}, Disabled: func() bool { return !rec.Get().Ready() }, OnPress: func() {
					r := rec.GetUntracked()
					if d.Submitted {
						if app.SaveDelivery(r) {
							review.Set(nil)
						}
						return
					}
					if d.Session != app.SelectedSessionID.GetUntracked() || !app.SubmitDelivery(r, html()) {
						app.NotifyError(locales.DeliveryStale(cx))
						return
					}
					review.Set(nil)
				}},
			}},
		}}
	}}
}
