package screens

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// moveSheet gives a permanent employee another department or floor.
func (c *controlPhone) moveSheet(cx *core.Scope, emp func() controlEmployee, open *core.Signal[bool]) core.Node {
	d := c.deps
	level := func() int { return max(0, min(c.moveLevel.Get(), d.floors()-1)) }
	changed := func() bool { at := teamPlace(emp()); return c.moveRoom.Get() != at.Room || level() != at.Level }
	return c.roomSheet(cx, "studio-ctrl-move", open, func() string { return locales.PhoneMoveTitle(cx, emp().Name) }, c.moveLevel, c.moveRoom,
		phone.Button{TestID: "studio-ctrl-move-apply", Kind: phone.Primary, Text: func() string { return locales.PhoneMoveTo(cx, c.place(c.moveRoom.Get(), level())) }, Busy: d.game.Busy.Get, Disabled: func() bool { return !changed() || !c.online() }, OnPress: func() {
			updated, _, ok := reassignEmployeePayload(core.Untracked(cx, emp), core.Untracked(cx, level), c.moveRoom.GetUntracked(), newBeamID())
			if !ok {
				return
			}
			d.game.Employ(updated, func(protocol.StudioEmployee) {
				open.Set(false)
				d.app.NotifyInfo(locales.StudioControlMoved(cx))
			})
		}})
}

// roomSheet chooses a department on a floor. With apply it stays until that is pressed, else the choice closes it.
func (c *controlPhone) roomSheet(cx *core.Scope, id string, open *core.Signal[bool], title func() string, at *core.Signal[int], room *core.Signal[string], apply core.Node) core.Node {
	d := c.deps
	level := func() int { return max(0, min(at.Get(), d.floors()-1)) }
	kids := []core.Node{
		core.Show{When: func() bool { return d.floors() > 1 }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Symmetric(6, phone.Inset)}, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
				levels := make([]int, d.floors())
				for i := range levels {
					levels[i] = i
				}
				floor := func(l int) string { return fmt.Sprintf("%dF", l+1) }
				return phone.Segments(cx, id+"-floor-", levels, floor, func(l int) string { return fmt.Sprint(l + 1) }, level, at.Set)
			})}}
		}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			return phone.Actions(cx, c.departments(cx, id+"-room-", level(), func(r string) bool { return room.Get() == r }, func(r string) {
				room.Set(r)
				if apply == nil {
					open.Set(false)
				}
			})...)
		}),
	}
	if apply != nil {
		kids = append(kids, core.View{Style: core.Style{Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{apply}})
	}
	return phone.Sheet{TestID: id + "-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: title, Children: kids}
}

// departments lists the rooms of floor level that take orders, with who works there.
func (c *controlPhone) departments(cx *core.Scope, prefix string, level int, current func(string) bool, pick func(string)) []core.Node {
	var out []core.Node
	for _, r := range rooms {
		if !r.assignable() {
			continue
		}
		out = append(out, phone.ActionRow{TestID: prefix + r.id, Icon: studio.StationIcon(c.deps.kind(), r.id, level), Text: func() string { return c.deps.roomName(r.id, level) }, Value: func() string {
			var names []string
			for _, p := range c.deps.game.Staff.Get() {
				if p.Room == r.id && p.Level == level {
					names = append(names, p.Name)
				}
			}
			return strings.Join(names, ", ")
		}, Checked: func() bool { return current(r.id) }, OnPress: func() { pick(r.id) }})
	}
	return out
}

// controlTarget is who a new order goes to: a department on a floor, everyone, or, when empty, the least busy department.
type controlTarget struct {
	Everyone bool
	Room     string
	Level    int
}
