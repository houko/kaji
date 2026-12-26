package screens

import (
	"fmt"
	"slices"

	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type swarmPod struct {
	group   string
	room    int
	people  []int
	total   int
	running int
}
type swarmWing []swarmPod

// Allocate whole teams before assigning desks. Keep membership and locations stable across status updates.
func swarmWings(m *protocol.StudioMission, hires int) []swarmWing {
	if m == nil || !m.NativeSwarm || len(m.Tasks) == 0 || len(m.Hires) != len(m.Tasks) {
		return nil
	}
	var groups []swarmPod
	for i, h := range m.Hires {
		group := h.Group
		if group == "" {
			group = h.Role
		}
		n := slices.IndexFunc(groups, func(g swarmPod) bool { return g.group == group })
		if n < 0 {
			n = len(groups)
			groups = append(groups, swarmPod{group: group})
		}
		groups[n].people = append(groups[n].people, i)
	}
	slices.SortStableFunc(groups, func(a, b swarmPod) int { return len(b.people) - len(a.people) })
	var wings []swarmWing
	var free []int
	for _, group := range groups {
		for left := group.people; len(left) > 0; {
			if len(free) == 0 {
				wings = append(wings, swarmWing{})
				for _, id := range []string{"engineering", "launch", "ops", "marketing", "design", "product", "data", "support", "security"} {
					index := slices.IndexFunc(companydata.Rooms, func(r companydata.StudioRoom) bool { return r.ID == id })
					if index >= 0 && studio.DeskCapacity(m.Level, id, hires) > 0 {
						free = append(free, index)
					}
				}
				if len(free) == 0 {
					return nil
				}
			}
			best, size := 0, 0
			for j, room := range free {
				capacity := studio.DeskCapacity(m.Level, companydata.Rooms[room].ID, hires)
				if size == 0 || (size < len(left) && capacity > size) || (size >= len(left) && capacity >= len(left) && capacity < size) {
					best, size = j, capacity
				}
			}
			n := min(size, len(left))
			pod := swarmPod{room: free[best], group: group.group, people: left[:n], total: len(group.people)}
			for _, i := range pod.people {
				if m.Tasks[i].Status == "running" {
					pod.running++
				}
			}
			wings[len(wings)-1] = append(wings[len(wings)-1], pod)
			free = slices.Delete(free, best, best+1)
			left = left[n:]
		}
	}
	return wings
}

func wingCrews(it protocol.BotItem, pods swarmWing, title func(companydata.StudioRoom) string) *[12]studio.Crew {
	var crews [12]studio.Crew
	for i, r := range companydata.Rooms {
		crews[i] = studio.Crew{Room: r.ID, Title: title(r), Active: -1}
	}
	m := it.Studio
	for desk, pod := range pods {
		c := &crews[pod.room]
		c.Title = fmt.Sprintf("%d · %s", desk+1, pod.group)
		c.Job = it.ID
		c.Report.Number = it.Number
		c.Report.Source = pod.group
		c.Workload.Tasks = len(pod.people)
		for seat, i := range pod.people {
			h, t := m.Hires[i], m.Tasks[i]
			c.Keys[seat], c.Employees[seat] = t.SessionID, h.EmployeeID
			c.Names[seat] = fmt.Sprintf("%02d · %s", i+1, h.Name)
			if h.Name == fmt.Sprintf("#%02d", i+1) {
				c.Names[seat] = fmt.Sprintf("%02d · %s", i+1, h.Role)
			}
			c.Looks[seat] = protocol.DefaultStudioLeadLook(c.Room, h.EmployeeID) + 1
			c.Report.Output[seat] = fmt.Sprintf("%02d %s %s", i+1, t.Status, h.Role)
			switch t.Status {
			case "running":
				c.Working[seat] = true
				c.Active = seat
				c.Workload.Running++
			case "blocked":
				c.Workload.Blocked++
			case "integrated":
				c.Workload.Integrated++
			}
		}
		c.Report.Tasks, c.Report.Running, c.Report.Blocked, c.Report.Integrated = c.Workload.Tasks, c.Workload.Running, c.Workload.Blocked, c.Workload.Integrated
		if c.Workload.Running > 0 {
			c.Phase = "building"
		} else if c.Workload.Blocked > 0 {
			c.Phase = "stopped"
		} else {
			c.Phase = "idle"
		}
	}
	return &crews
}
