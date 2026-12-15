package shell

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/apps/kaji/locales"
)

// Slots store only navigation keys. Activating one resolves the current
// host and current workspace at that moment. A slot cannot issue an order.
type equipment struct {
	open  *core.Signal[bool]
	page  *core.Signal[int]
	slots *core.Persisted[[]string]
}

func newEquipment(cx *core.Scope) *equipment {
	return &equipment{open: core.NewSignal(cx, false), page: core.NewSignal(cx, 0), slots: core.NewPersisted(cx, "kaji.sky.equipment", []string(nil), core.PersistOptions{})}
}

type relic struct {
	id, title, group string
	icon             func() *core.SVG
	activate         func()
}

func (e *equipment) equip(id string) {
	ids := slices.Clone(e.slots.GetUntracked())
	if i := slices.Index(ids, id); i >= 0 {
		ids = slices.Delete(ids, i, i+1)
	} else if len(ids) < 3 {
		ids = append(ids, id)
	}
	_ = e.slots.Set(ids)
}

func (j *journey) openDistrict(d location) {
	a := j.app
	if !a.CompactLayout.GetUntracked() {
		j.desk(d.nav)
		return
	}
	j.setJournal(true)
	a.SidebarOpen.Set(false)
	a.Shell.MoreOpen.Set(false)
	switch d.nav {
	case state.NavHome:
		a.Shell.SelectMobileTab(state.MobileTabHome)
	case state.NavWorkspace:
		a.Shell.SelectMobileTab(state.MobileTabSpaces)
	case state.NavBotHub:
		a.Shell.SelectMobileTab(state.MobileTabBots)
	default:
		a.Shell.OpenMoreDestination(d.nav)
	}
}

func (j *journey) relics(page int) []relic {
	cx, a := j.cx, j.app
	var out []relic
	switch page {
	case 0:
		for _, d := range campus {
			out = append(out, relic{d.room, d.title(cx), d.journal(cx), d.icon, func() { j.openDistrict(d) }})
		}
	case 1:
		for _, k := range shellkit.WorkspacePanes {
			icon, title := shellkit.PaneMeta(cx, k)
			out = append(out, relic{"pane-" + string(k), title(), locales.CampusAtelier(cx), icon, func() {
				j.setJournal(true)
				a.OpenPane(k)
			}})
		}
	case 2:
		for _, sec := range state.SettingsSections {
			name, group, icon := screens.SettingsSectionInfo(cx, sec)
			if group == "" {
				group = locales.CampusRelay(cx)
			}
			out = append(out, relic{"setting-" + sec.ID, name, group, icon, func() {
				j.openDistrict(place(state.NavSettings))
				a.OpenSetting(sec.ID)
			}})
		}
	}
	return out
}

func (j *journey) gearKey(id string, size core.Points) core.Node {
	return orb(id, lucide.Backpack, func() string { return locales.CampusEquip(j.cx) }, size, false, func() { j.gear.open.Set(true) })
}

func (j *journey) hotbar(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		ids := j.gear.slots.Get()
		if len(ids) == 0 {
			return core.View{}
		}
		all := map[string]relic{}
		for page := 0; page < 3; page++ {
			for _, r := range j.relics(page) {
				all[r.id] = r
			}
		}
		var slots []core.Node
		for _, id := range ids {
			if r, ok := all[id]; ok {
				slots = append(slots, orb("slot-"+id, r.icon, func() string { return r.title }, 40, false, r.activate))
			}
		}
		return core.View{TestID: "gear-hotbar", Style: core.Style{Direction: core.Row, Gap: 6, Padding: core.All(5), Background: veil, CornerRadius: 25}, Children: slots}
	})
}

func (j *journey) equipmentMenu(cx *core.Scope) core.Node {
	e := j.gear
	closeMenu := func() { e.open.Set(false) }
	var tabs []core.Node
	for i, section := range []struct {
		title func(*core.Scope) string
		icon  func() *core.SVG
	}{
		{locales.CampusRoutes, lucide.Compass}, {locales.CampusAtelier, lucide.Hammer}, {locales.CampusRelay, lucide.Radio},
	} {
		selected := func() bool { return e.page.Get() == i }
		label := func() string { return section.title(cx) }
		tabs = append(tabs, motion.Button{TestID: fmt.Sprintf("gear-page-%d", i), LabelFunc: label, Selected: selected, OnPress: func(core.PressEvent) { e.page.Set(i) },
			Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Padding: core.All(5), Gap: 3, CornerRadius: 14, AlignItems: core.AlignCenter},
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{Background: core.RGBA(0x72e8d0, .14)}
				}
				return core.Style{}
			},
			Children: []core.Node{motion.Crest(section.icon, 32, selected), core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: ivory()}}},
		})
	}
	return motion.Dialog{Open: e.open.Get, OnOpenChange: func(open bool, _ base.Reason) { e.open.Set(open) }, TestID: "gear-inventory", Bare: true, LabelFunc: func() string { return locales.CampusEquip(cx) },
		Style: core.Style{Width: core.Pct(94), MaxWidth: core.Pt(842), Height: core.Pct(88), MaxHeight: core.Pt(720), Background: ocean},
		Children: []core.Node{core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.All(14), Gap: 10}, Children: []core.Node{
			motion.Sky(mint), motion.Trim(),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
				ui.Icon(lucide.Backpack, 24, amber),
				core.Text{ContentFunc: func() string { return locales.CampusEquip(cx) }, MaxLines: 1, Style: core.Style{FontSize: 19, Color: amber(), FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1)}},
				ui.Icon(lucide.Pin, 14, mint), ui.Textf(func() string { return fmt.Sprintf("%d / 3", len(e.slots.Get())) }, 14, ui.Medium, mint),
				orb("gear-close", lucide.X, func() string { return locales.ActionClose(cx) }, 36, false, closeMenu),
			}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 5, FlexShrink: core.NoShrink}, Children: tabs},
			core.Dynamic(func(cx *core.Scope) core.Node {
				var cards []core.Node
				for _, item := range j.relics(e.page.Get()) {
					equipped := func() bool { return slices.Contains(e.slots.Get(), item.id) }
					cards = append(cards, core.View{Style: core.Style{Width: core.Pct(50), Padding: core.All(4)}, StyleFunc: func() core.Style {
						w := cx.Env().Window().Width
						if w > 780 {
							return core.Style{Width: core.Pct(25)}
						}
						if w > 520 {
							return core.Style{Width: core.Pct(33.3)}
						}
						return core.Style{}
					}, Children: []core.Node{
						core.View{Style: core.Style{Gap: 4, CornerRadius: 15, BorderWidth: 1, Background: core.RGBA(0x193451, .94)}, StyleFunc: func() core.Style {
							if equipped() {
								return core.Style{BorderColor: amber(), Background: core.RGB(0x1e505e)}
							}
							return core.Style{BorderColor: core.RGB(0x54758c)}
						}, Children: []core.Node{
							motion.Button{TestID: "gear-" + item.id, LabelFunc: func() string { return item.title }, OnPress: func(core.PressEvent) { closeMenu(); item.activate() },
								Style: core.Style{Padding: core.Symmetric(10, 6), Gap: 5, AlignItems: core.AlignCenter, MinHeight: core.Pt(115)},
								Children: []core.Node{equipmentArt(item, e.page.GetUntracked(), equipped), core.Text{Content: item.title, MaxLines: 2, Style: core.Style{FontSize: 14, TextAlign: core.TextAlignCenter, FontWeight: core.FontWeightSemibold, Color: ivory()}},
									core.Text{Content: item.group, MaxLines: 1, Style: core.Style{FontSize: 11, Color: mint()}},
								},
							},
							motion.Button{TestID: "equip-" + item.id, LabelFunc: func() string {
								if equipped() {
									return locales.ActionUnpin(cx) + " " + item.title
								}
								return locales.ActionPin(cx) + " " + item.title
							},
								Selected: equipped, Disabled: func() bool { return !equipped() && len(e.slots.Get()) >= 3 }, OnPress: func(core.PressEvent) { e.equip(item.id) },
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 13, Gap: 5, MinHeight: core.Pt(38), Background: core.RGBA(0x051429, .44), Disabled: &core.Style{Opacity: core.Alpha(.38)}},
								Children: []core.Node{ui.Icon(lucide.Pin, 13, amber), ui.Textf(func() string {
									if equipped() {
										return locales.ActionUnpin(cx)
									}
									return locales.ActionPin(cx)
								}, 12, ui.Medium, amber)},
							},
						}},
					}})
				}
				return core.Scroll{TestID: "gear-items", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap}, Children: cards}}}
			}),
		}}},
	}
}

func equipmentArt(item relic, page int, equipped func() bool) core.Node {
	switch page {
	case 0:
		return motion.Miniature(item.id, 116, 76)
	case 1:
		return motion.Miniature(item.id, 76, 76)
	}
	return motion.Crest(item.icon, 46, equipped)
}
