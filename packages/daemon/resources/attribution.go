package resources

import (
	"cmp"
	"slices"
	"sync"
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

type ownerKey struct {
	kind  string
	scope string
	id    string
}

// key identifies the owner; script IDs repeat across workspaces, so the workspace is part of it, or the directory for one that is no workspace.
func (o Owner) key() ownerKey {
	return ownerKey{kind: o.Kind, scope: cmp.Or(o.WorkspaceID, o.Cwd), id: o.ID}
}

// startSlack absorbs the delay between starting a process and recording it, and clock adjustments between the two.
const startSlack = 3 * time.Second

// attribution is the result of summing owner process trees.
type attribution struct {
	usage []protocol.ResourceUsage
	// gone lists owners whose root process is not running, or whose PID was reused.
	gone []Owner
}

// pidMap is a reusable open-addressed hash table for positive int32 PIDs (0 marks empty).
type pidMap struct {
	keys []int32
	vals []int32
	mask uint32
}

func (m *pidMap) reset(n int) {
	need := 16
	for need < n*2 {
		need <<= 1
	}
	if cap(m.keys) < need {
		m.keys = make([]int32, need)
		m.vals = make([]int32, need)
	} else {
		m.keys = m.keys[:need]
		m.vals = m.vals[:need]
		clear(m.keys)
	}
	m.mask = uint32(need - 1)
}

func (m *pidMap) set(pid int32, idx int32) {
	mask := m.mask
	slot := (uint32(pid) * 2654435761) & mask
	for {
		k := m.keys[slot]
		if k == 0 || k == pid {
			m.keys[slot] = pid
			m.vals[slot] = idx
			return
		}
		slot = (slot + 1) & mask
	}
}

func (m *pidMap) get(pid int32) (int32, bool) {
	mask := m.mask
	slot := (uint32(pid) * 2654435761) & mask
	for {
		k := m.keys[slot]
		if k == pid {
			return m.vals[slot], true
		}
		if k == 0 {
			return 0, false
		}
		slot = (slot + 1) & mask
	}
}

type validOwner struct {
	owner   Owner
	rootIdx int32
}

type attrScratch struct {
	pidTable    pidMap
	firstChild  []int32
	nextSibling []int32
	rootBits    []uint64
	valid       []validOwner
	stack       []int32
	byOwner     map[ownerKey]int
	elapsed     []time.Duration
}

var attrScratchPool = sync.Pool{
	New: func() any {
		return &attrScratch{
			stack:   make([]int32, 0, 64),
			byOwner: make(map[ownerKey]int, 32),
		}
	},
}

// attribute sums each owner's process tree from one process listing taken at now. A process belongs to the nearest owner root above it. A child must have started after its parent, which keeps a reused parent PID (common on Windows) from adopting unrelated processes. cpu returns a process's CPU percent.
func attribute(procs []procInfo, owners []Owner, now time.Time, cpu func(procInfo) float64) attribution {
	var res attribution
	if len(owners) == 0 {
		return res
	}
	n := len(procs)
	sc := attrScratchPool.Get().(*attrScratch)
	defer func() {
		clear(sc.valid)
		sc.valid = sc.valid[:0]
		clear(sc.byOwner)
		sc.stack = sc.stack[:0]
		sc.elapsed = sc.elapsed[:0]
		attrScratchPool.Put(sc)
	}()

	sc.pidTable.reset(n)
	for i := range procs {
		if pid := procs[i].PID; pid > 0 {
			sc.pidTable.set(int32(pid), int32(i))
		}
	}

	words := (n + 63) / 64
	if cap(sc.rootBits) < words {
		sc.rootBits = make([]uint64, words)
	} else {
		sc.rootBits = sc.rootBits[:words]
		clear(sc.rootBits)
	}
	rootBits := sc.rootBits
	valid := sc.valid[:0]
	for _, o := range owners {
		if o.PID <= 0 {
			res.gone = append(res.gone, o)
			continue
		}
		idx, ok := sc.pidTable.get(int32(o.PID))
		if !ok {
			res.gone = append(res.gone, o)
			continue
		}
		if !o.StartedAt.IsZero() {
			started := now.Add(-procs[idx].Elapsed)
			if d := started.Sub(o.StartedAt); d > startSlack || d < -startSlack {
				res.gone = append(res.gone, o)
				continue
			}
		}
		rootBits[idx>>6] |= 1 << (uint(idx) & 63)
		valid = append(valid, validOwner{owner: o, rootIdx: idx})
	}
	sc.valid = valid
	if len(valid) == 0 {
		return res
	}

	// Build flat 1-based linked-list child adjacency (0 == none), avoiding per-parent slice allocations.
	if cap(sc.firstChild) < n {
		sc.firstChild = make([]int32, n)
		sc.nextSibling = make([]int32, n)
	} else {
		sc.firstChild = sc.firstChild[:n]
		sc.nextSibling = sc.nextSibling[:n]
		clear(sc.firstChild)
	}
	firstChild := sc.firstChild
	nextSibling := sc.nextSibling
	for i := range procs {
		ppid := procs[i].PPID
		if ppid > 0 && ppid != procs[i].PID {
			if pIdx, ok := sc.pidTable.get(int32(ppid)); ok {
				nextSibling[i] = firstChild[pIdx]
				firstChild[pIdx] = int32(i + 1)
			}
		}
	}

	byOwner := sc.byOwner
	usage := make([]protocol.ResourceUsage, 0, len(valid))
	elapsed := sc.elapsed[:0]
	stack := sc.stack[:0]
	for _, v := range valid {
		o := v.owner
		root := &procs[v.rootIdx]
		k := o.key()
		aggIdx, ok := byOwner[k]
		if !ok {
			aggIdx = len(usage)
			byOwner[k] = aggIdx
			usage = append(usage, protocol.ResourceUsage{Kind: o.Kind, ID: o.ID, Name: o.Name, WorkspaceID: o.WorkspaceID, Cwd: o.Cwd})
			elapsed = append(elapsed, 0)
		}
		u := &usage[aggIdx]
		// The oldest root identifies the owner, so resources.end can check it against the same rule.
		if u.PID == 0 || root.Elapsed > elapsed[aggIdx] {
			u.PID, elapsed[aggIdx] = o.PID, root.Elapsed
		}
		stack = append(stack[:0], v.rootIdx)
		for len(stack) > 0 {
			idx := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			p := procs[idx]
			u.Processes++
			u.MemoryBytes += p.RSS
			u.CPUPercent += cpu(p)
			for c1 := firstChild[idx]; c1 != 0; c1 = nextSibling[c1-1] {
				cIdx := c1 - 1
				if (rootBits[cIdx>>6] & (1 << (uint(cIdx) & 63))) != 0 {
					continue
				}
				child := &procs[cIdx]
				if p.Elapsed > 0 && child.Elapsed > p.Elapsed+startSlack {
					continue
				}
				stack = append(stack, cIdx)
			}
		}
	}
	sc.stack = stack
	sc.elapsed = elapsed
	slices.SortStableFunc(usage, func(a, b protocol.ResourceUsage) int {
		return cmp.Compare(b.MemoryBytes, a.MemoryBytes)
	})
	res.usage = usage
	return res
}
