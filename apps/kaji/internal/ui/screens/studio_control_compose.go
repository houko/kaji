package screens

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// controlTarget is who a new order goes to: a department on a floor, everyone, or, when empty, the least busy department.
type controlTarget struct {
	Room     string
	Level    int
	Everyone bool
}

// sendLevel is the floor an order without a department goes to: the one in scope, the first for all of them.
func (c *controlPhone) sendLevel() int {
	if c.allFloors.Get() {
		return 0
	}
	return c.deps.floorIndex.Get()
}

// needsCheck reports whether the host refuses the order without a command that verifies it: project work of the departments that change or ship code, unless the demo team does it.
func (c *controlPhone) needsCheck() bool {
	t := c.target.Get()
	return !t.Everyone && c.deps.projectID() != "" && (t.Room == "engineering" || t.Room == "launch") && c.deps.defaultStarter(t.Room, t.Level).Provider != "demo"
}

// compose is the sheet that gives a new order, or speaks to everyone. It keeps its text until the host has taken it.
func (c *controlPhone) compose(cx *core.Scope) core.Node {
	d, colors, sh := c.deps, c.colors, c.app.Shell
	open := func() bool { return sh.ComposeOpen.Get() && sh.MobileTab() == state.MobileTabControl }
	everyone := func() bool { return c.target.Get().Everyone }
	var before controlTarget
	empty := func() bool { return strings.TrimSpace(c.dispatchText.Get()) == "" }
	blocked := func() bool { return !c.online() || d.game.Busy.Get() || !d.game.Ready.Get() }
	sent := func(text string) func() {
		return func() {
			if strings.TrimSpace(c.dispatchText.GetUntracked()) == text {
				c.dispatchText.Set("")
				c.check.Set("")
			}
			sh.ComposeOpen.Set(false)
		}
	}
	dispatch := func() {
		text := strings.TrimSpace(c.dispatchText.GetUntracked())
		t := c.target.GetUntracked()
		check := ""
		if core.Untracked(cx, c.needsCheck) {
			if check = strings.TrimSpace(c.check.GetUntracked()); check == "" {
				return
			}
		}
		if t.Room == "" {
			t.Level = core.Untracked(cx, c.sendLevel)
			t.Room = pickAutoDispatchRoom(c.roster(), t.Level, d.projectID() != "")
		}
		c.dispatch(protocol.StudioOrder{Room: t.Room, Level: t.Level, Brief: text, Check: check}, "dispatch", sent(text))
	}
	broadcast := func() {
		text := strings.TrimSpace(c.dispatchText.GetUntracked())
		c.broadcastText.Set(text)
		c.sendBroadcast(false)
		sent(text)()
	}
	meeting := func() {
		text := strings.TrimSpace(c.dispatchText.GetUntracked())
		c.dispatch(protocol.StudioOrder{Room: "meeting", Level: core.Untracked(cx, c.sendLevel), Brief: nonEmptyStr(text, locales.PhoneMeeting(cx))}, "broadcast", sent(text))
	}
	name := func() string {
		switch t := c.target.Get(); {
		case t.Everyone:
			return locales.PhoneEveryone(cx)
		case t.Room == "":
			return locales.StudioControlAutoRoom(cx)
		default:
			return c.place(t.Room, t.Level)
		}
	}
	icon := func() *core.SVG {
		t := c.target.Get()
		if t.Room == "" {
			return lucide.Sparkles()
		}
		return studio.StationIcon(d.kind(), t.Room, t.Level)()
	}
	bold := core.Style{FontSize: 16, LineHeight: 22, FontWeight: ui.Semibold}
	line := func(kids ...core.Node) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: phone.Inset, Right: 6}}, Children: kids}
	}
	to := phone.Label(func() string { return locales.PhoneTo(cx) }, phone.TypeBody, colors.Faint, 1)
	space := core.View{Style: core.Style{FlexGrow: 1}}
	return phone.Sheet{TestID: "studio-ctrl-compose", Open: open, OnClose: func() { sh.ComposeOpen.Set(false) }, NoTitle: true, Title: func() string { return locales.PhoneNewOrder(cx) }, Children: []core.Node{
		core.Show{When: everyone, Then: func(cx *core.Scope) core.Node {
			return line(to, theme.Icon(lucide.UsersRound, 18, colors.Muted), phone.Label(name, bold, colors.Text, 1), space,
				phone.IconButton{TestID: "studio-ctrl-everyone-off", Icon: lucide.X, Label: func() string { return locales.ActionClose(cx) }, OnPress: func() { c.target.Set(before) }})
		}, Else: func(cx *core.Scope) core.Node {
			return line(to, phone.Picker(cx, "studio-ctrl-dispatch-target", icon, name, bold, func() { c.recipients.Set(true) }), space,
				base.Button{TestID: "studio-ctrl-everyone", LabelFunc: func() string { return locales.PhoneEveryone(cx) }, OnPress: func(core.PressEvent) {
					before = c.target.GetUntracked()
					c.target.Set(controlTarget{Everyone: true})
				}, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(0, 10), FlexShrink: core.NoShrink}, Children: []core.Node{
					theme.Icon(lucide.UsersRound, 18, colors.Muted), phone.Label(func() string { return locales.PhoneEveryone(cx) }, phone.TypeButton.Merge(core.Style{FontWeight: ui.Medium}), colors.Muted, 1),
				}})
		}},
		ui.Input{TestID: "studio-ctrl-dispatch-input", AutoFocus: true, Multiline: true, Value: c.dispatchText.Get, OnChange: c.dispatchText.Set, LabelFunc: func() string { return locales.PhoneNewOrder(cx) }, PlaceholderFunc: func() string {
			if everyone() {
				return locales.StudioControlBroadcastPlaceholder(cx)
			}
			return locales.StudioControlDispatchPlaceholder(cx)
		}, Style: phone.TypeCompose.Merge(core.Style{MinHeight: core.Pt(108), MaxHeight: core.Pt(300), Padding: core.Symmetric(6, phone.Inset), BorderWidth: core.Zero, CornerRadius: core.Zero}), StyleFunc: func() core.Style {
			return core.Style{Background: core.Transparent, BorderColor: core.Transparent}
		}},
		core.Show{When: c.needsCheck, Then: func(cx *core.Scope) core.Node {
			label := func() string { return locales.StudioCheck(cx) }
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(0, phone.Inset), Borders: core.Edges{Top: 1}}, StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
			}, Children: []core.Node{
				theme.Icon(lucide.Terminal, 18, colors.Muted),
				ui.Input{TestID: "studio-ctrl-check", Value: c.check.Get, OnChange: c.check.Set, PlaceholderFunc: label, LabelFunc: label,
					Style: phone.TypeMono.Merge(core.Style{FontSize: 14, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Height: core.Pt(phone.Target), Padding: core.Edges{Left: core.Zero, Right: core.Zero}, BorderWidth: core.Zero}), StyleFunc: func() core.Style {
						return core.Style{Background: core.Transparent, BorderColor: core.Transparent}
					}},
			}}
		}},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12, Padding: core.Edges{Top: 8, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
			core.Show{When: everyone, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					phone.Button{TestID: "studio-ctrl-summon", Icon: lucide.Presentation, Text: func() string { return locales.PhoneMeeting(cx) }, Disabled: blocked, OnPress: meeting},
					phone.Button{TestID: "studio-ctrl-broadcast-send", Kind: phone.Primary, Text: func() string { return locales.StudioControlBroadcast(cx) }, Disabled: func() bool { return blocked() || empty() }, OnPress: broadcast},
				}
			}, Else: func(cx *core.Scope) core.Node {
				return core.Group{
					c.projectPicker(cx),
					phone.Button{TestID: "studio-ctrl-dispatch-send", Kind: phone.Primary, Text: func() string { return locales.StudioControlDispatch(cx) }, Busy: d.game.Busy.Get, Disabled: func() bool {
						return blocked() || empty() || c.needsCheck() && strings.TrimSpace(c.check.Get()) == ""
					}, OnPress: dispatch},
				}
			}},
		}},
	}}
}

// projectPicker picks the project the order works in. The desktop takes the office's project; a phone has no office to walk to, so the sheet names it.
func (c *controlPhone) projectPicker(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	label := func() string { return c.projectName(cx, c.deps.projectID()) }
	return ui.Menu{
		TestID: "studio-ctrl-project", Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, LabelFunc: label,
		Trigger: ui.Button{Variant: ui.ButtonGhost, Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}}, Face: phone.PickerFace(cx, lucide.Folder, label, core.Style{}),
		Children: []core.Node{
			core.Each(c.app.Projects.Get, func(p protocol.Project) string { return p.ID }, func(cx *core.Scope, p func() protocol.Project, _ func() int) core.Node {
				return ui.MenuItem{TestID: "studio-ctrl-project-" + p().ID, TextFunc: func() string { return p().Name }, Checked: func() bool { return c.deps.projectID() == p().ID }, OnSelect: func() { c.project.Set(p().ID) }}
			}),
			ui.MenuItem{TestID: "studio-ctrl-project-practice", TextFunc: func() string { return locales.StudioPractice(cx) }, Checked: func() bool { return c.deps.projectID() == "" }, OnSelect: func() { c.project.Set(practiceProject) }},
		},
	}
}

// recipient chooses who the order goes to. A search finds people too, whose page takes over what is written.
func (c *controlPhone) recipient(cx *core.Scope) core.Node {
	d, colors := c.deps, c.colors
	query, searching := core.NewSignal(cx, ""), core.NewSignal(cx, false)
	done := func() { c.recipients.Set(false); searching.Set(false); query.Set("") }
	pick := func(t controlTarget) { c.target.Set(t); done() }
	search := func() string { return locales.SidebarSearch(cx) }
	open := func() bool { return c.recipients.Get() && c.app.Shell.ComposeOpen.Get() }
	return phone.Sheet{TestID: "studio-ctrl-recipient", Open: open, OnClose: done, NoTitle: true, Title: func() string { return locales.PhoneTo(cx) }, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: phone.Inset, Right: 6}}, Children: []core.Node{
			core.Show{When: searching.Get, Then: func(cx *core.Scope) core.Node {
				return phone.Field{TestID: "studio-ctrl-recipient-field", Value: query.Get, OnChange: query.Set, Placeholder: search}
			}, Else: func(cx *core.Scope) core.Node {
				return core.Text{Role: core.RoleHeader, ContentFunc: func() string { return locales.PhoneTo(cx) }, Style: phone.TypeName.Merge(core.Style{FlexGrow: 1}), StyleFunc: theme.Colored(colors.Text)}
			}},
			phone.IconButton{TestID: "studio-ctrl-recipient-search", Icon: func() *core.SVG {
				if searching.Get() {
					return lucide.X()
				}
				return lucide.Search()
			}, Label: search, OnPress: func() { query.Set(""); searching.Update(func(v bool) bool { return !v }) }},
		}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			q := strings.ToLower(strings.TrimSpace(query.Get()))
			if q != "" {
				var rows []core.Node
				for l := range d.floors() {
					for _, r := range rooms {
						if r.assignable() && strings.Contains(strings.ToLower(d.roomName(r.id, l)), q) {
							rows = append(rows, phone.ActionRow{TestID: fmt.Sprintf("studio-ctrl-found-%s-%d", r.id, l+1), Icon: studio.StationIcon(d.kind(), r.id, l), Text: func() string { return c.place(r.id, l) }, OnPress: func() { pick(controlTarget{Room: r.id, Level: l}) }})
						}
					}
				}
				for _, e := range c.now() {
					if matchControl(e, "", q) {
						rows = append(rows, phone.ActionRow{TestID: "studio-ctrl-found-" + e.ID, Icon: lucide.User, Text: func() string { return e.Name }, Value: func() string { return c.department(e) }, Push: true, OnPress: func() {
							text := c.dispatchText.GetUntracked()
							done()
							c.app.Shell.ComposeOpen.Set(false)
							c.openStaff(e)
							c.commandText.Set(text)
							c.dispatchText.Set("")
						}})
					}
				}
				return phone.Actions(cx, rows...)
			}
			kids := []core.Node{phone.Actions(cx,
				phone.ActionRow{TestID: "studio-ctrl-dispatch-auto", Icon: lucide.Sparkles, Text: func() string { return locales.StudioControlAutoRoom(cx) }, Checked: func() bool { return c.target.Get() == controlTarget{} }, OnPress: func() { pick(controlTarget{}) }},
				phone.ActionRow{TestID: "studio-ctrl-dispatch-everyone", Icon: lucide.UsersRound, Text: func() string { return locales.PhoneEveryone(cx) }, OnPress: func() { pick(controlTarget{Everyone: true}) }},
			)}
			for l := range d.floors() {
				prefix, head := "studio-ctrl-dispatch-", func() string { return locales.PhoneDepartments(cx) }
				if d.floors() > 1 {
					prefix, head = fmt.Sprintf("studio-ctrl-dispatch-%d-", l+1), func() string { return fmt.Sprintf("%dF", l+1) }
				}
				kids = append(kids, phone.SectionHeader(cx, head, nil), phone.Actions(cx, c.departments(cx, prefix, l, func(id string) bool {
					t := c.target.Get()
					return t.Room == id && t.Level == l
				}, func(id string) { pick(controlTarget{Room: id, Level: l}) })...))
			}
			return core.View{Children: kids}
		}),
	}}
}
