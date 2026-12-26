package orders

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// moveSheet gives a permanent employee another department or floor.
func (c *ControlPhone) MoveSheet(cx *core.Scope, emp func() companydata.ControlEmployee, open *core.Signal[bool]) core.Node {
	d := c.Deps
	level := func() int { return max(0, min(c.MoveLevel.Get(), d.Floors()-1)) }
	changed := func() bool { at := TeamPlace(emp()); return c.MoveRoom.Get() != at.Room || level() != at.Level }
	return c.RoomSheet(cx, "studio-ctrl-move", open, func() string { return locales.PhoneMoveTitle(cx, emp().Name) }, c.MoveLevel, c.MoveRoom,
		phone.Button{TestID: "studio-ctrl-move-apply", Kind: phone.Primary, Text: func() string { return locales.PhoneMoveTo(cx, c.Place(c.MoveRoom.Get(), level())) }, Busy: d.Game.Busy.Get, Disabled: func() bool { return !changed() || !c.online() }, OnPress: func() {
			updated, _, ok := companydata.ReassignEmployeePayload(core.Untracked(cx, emp), core.Untracked(cx, level), c.MoveRoom.GetUntracked(), companydata.NewBeamID())
			if !ok {
				return
			}
			d.Game.Employ(updated, func(protocol.StudioEmployee) {
				open.Set(false)
				d.App.NotifyInfo(locales.StudioControlMoved(cx))
			})
		}})
}

// roomSheet chooses a department on a floor. With apply it stays until that is pressed, else the choice closes it.
func (c *ControlPhone) RoomSheet(cx *core.Scope, id string, open *core.Signal[bool], title func() string, at *core.Signal[int], room *core.Signal[string], apply core.Node) core.Node {
	d := c.Deps
	level := func() int { return max(0, min(at.Get(), d.Floors()-1)) }
	kids := []core.Node{
		core.Show{When: func() bool { return d.Floors() > 1 }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Symmetric(6, phone.Inset)}, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
				levels := make([]int, d.Floors())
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
func (c *ControlPhone) departments(cx *core.Scope, prefix string, level int, current func(string) bool, pick func(string)) []core.Node {
	var out []core.Node
	for _, r := range companydata.Rooms {
		if !r.Assignable() {
			continue
		}
		out = append(out, phone.ActionRow{TestID: prefix + r.ID, Icon: studio.StationIcon(c.Deps.Kind(), r.ID, level), Text: func() string { return c.Deps.RoomName(r.ID, level) }, Value: func() string {
			var names []string
			for _, p := range c.Deps.Game.Staff.Get() {
				if p.Room == r.ID && p.Level == level {
					names = append(names, p.Name)
				}
			}
			return strings.Join(names, ", ")
		}, Checked: func() bool { return current(r.ID) }, OnPress: func() { pick(r.ID) }})
	}
	return out
}
