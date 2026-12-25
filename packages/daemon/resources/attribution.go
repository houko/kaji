package resources

import (
	"cmp"
	"sort"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// procInfo is one process as the platform lists it.
type procInfo struct {
	PID     int
	PPID    int
	RSS     uint64 // resident bytes
	CPUTime time.Duration
	Elapsed time.Duration
}

// Owner is a process tree root Kaji started on behalf of a session, terminal or script. A session may own several roots (a long-lived harness plus a one-off helper); their trees are summed.
type Owner struct {
	Kind        string
	ID          string
	Name        string
	WorkspaceID string
	Cwd         string
	PID         int
	// StartedAt, when set, must match the root's start time: agent harnesses are tracked without exit hooks, so a mismatch means the PID now belongs to another process.
	StartedAt time.Time
}

// key identifies the owner; script IDs repeat across workspaces, so the workspace is part of it, or the directory for one that is no workspace.
func (o Owner) key() string {
	return o.Kind + "\x00" + cmp.Or(o.WorkspaceID, o.Cwd) + "\x00" + o.ID
}

// startSlack absorbs the delay between starting a process and recording it, and clock adjustments between the two.
const startSlack = 3 * time.Second

// attribution is the result of summing owner process trees.
type attribution struct {
	usage []protocol.ResourceUsage
	// gone lists owners whose root process is not running, or whose PID was reused.
	gone []Owner
}

// attribute sums each owner's process tree from one process listing taken at now. A process belongs to the nearest owner root above it. A child must have started after its parent, which keeps a reused parent PID (common on Windows) from adopting unrelated processes. cpu returns a process's CPU percent.
func attribute(procs []procInfo, owners []Owner, now time.Time, cpu func(procInfo) float64) attribution {
	byPID := make(map[int]procInfo, len(procs))
	children := make(map[int][]int, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
		if p.PPID > 0 && p.PPID != p.PID {
			children[p.PPID] = append(children[p.PPID], p.PID)
		}
	}
	var res attribution
	roots := map[int]bool{}
	var valid []Owner
	for _, o := range owners {
		p, ok := byPID[o.PID]
		if !ok || o.PID <= 0 {
			res.gone = append(res.gone, o)
			continue
		}
		if !o.StartedAt.IsZero() {
			started := now.Add(-p.Elapsed)
			if d := started.Sub(o.StartedAt); d > startSlack || d < -startSlack {
				res.gone = append(res.gone, o)
				continue
			}
		}
		roots[o.PID] = true
		valid = append(valid, o)
	}

	type agg struct {
		usage   protocol.ResourceUsage
		elapsed time.Duration
	}
	byOwner := map[string]*agg{}
	var order []string
	for _, o := range valid {
		root := byPID[o.PID]
		a := byOwner[o.key()]
		if a == nil {
			a = &agg{usage: protocol.ResourceUsage{Kind: o.Kind, ID: o.ID, Name: o.Name, WorkspaceID: o.WorkspaceID, Cwd: o.Cwd}}
			byOwner[o.key()] = a
			order = append(order, o.key())
		}
		// The oldest root identifies the owner, so resources.end can check it against the same rule.
		if a.usage.PID == 0 || root.Elapsed > a.elapsed {
			a.usage.PID, a.elapsed = o.PID, root.Elapsed
		}
		stack := []int{o.PID}
		for len(stack) > 0 {
			pid := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			p := byPID[pid]
			a.usage.Processes++
			a.usage.MemoryBytes += p.RSS
			a.usage.CPUPercent += cpu(p)
			for _, c := range children[pid] {
				child := byPID[c]
				if roots[c] || (p.Elapsed > 0 && child.Elapsed > p.Elapsed+startSlack) {
					continue
				}
				stack = append(stack, c)
			}
		}
	}
	for _, k := range order {
		res.usage = append(res.usage, byOwner[k].usage)
	}
	sort.SliceStable(res.usage, func(i, j int) bool { return res.usage[i].MemoryBytes > res.usage[j].MemoryBytes })
	return res
}
