package state

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/protocol"
)

// Usage screen tabs.
const (
	UsageTabQuotas    = "quotas"
	UsageTabResources = "resources"
)

// Resource list sort orders (Orca resource-row-sort).
const (
	ResourceSortMemory = "memory"
	ResourceSortCPU    = "cpu"
	ResourceSortName   = "name"
)

// How long a dismissed host pressure notice stays hidden (T3 Code hostPressureDismissals).
const (
	PressureHideUntilClear = "clear"
	PressureHideHour       = "hour"
	PressureHideTomorrow   = "tomorrow"
)

// PressureDismissal hides one pressure episode on this device. A different kind or a new episode (another Since) shows the notice again.
type PressureDismissal struct {
	Kind  string    `json:"kind"`
	Since time.Time `json:"since"`
	// Until is when the notice returns while the episode lasts; zero keeps it hidden until the episode clears.
	Until time.Time `json:"until"`
}

// HostMachine is a saved host's machine status as the Hosts settings list shows it.
type HostMachine struct {
	Status *protocol.MachineStatus
	// NeedsUpdate marks a host whose daemon predates machine.status.
	NeedsUpdate bool
}

// ResourcesState holds host status and resource pressure: the active host's pressure notice and its per-device dismissal, the Usage screen's Resources tab, and the machine status of every saved host.
type ResourcesState struct {
	app *AppState

	Pressure  *core.Signal[*protocol.HostPressure]
	Dismissal *core.Persisted[PressureDismissal]

	UsageTab    *core.Signal[string]
	Snapshot    *core.Signal[*protocol.ResourcesSnapshot]
	SnapshotErr *core.Signal[string]
	Sort        *core.Signal[string]
	// EndTarget is the process tree the End confirmation asks about; nil when closed.
	EndTarget *core.Signal[*protocol.ResourceUsage]

	Machines *core.Signal[map[string]HostMachine]
}

func newResourcesState(cx *core.Scope, app *AppState) *ResourcesState {
	return &ResourcesState{
		app:         app,
		Pressure:    core.NewSignal(cx, (*protocol.HostPressure)(nil)),
		Dismissal:   core.NewPersisted(cx, "kaji.hostPressureDismissal", PressureDismissal{}, core.PersistOptions{}),
		UsageTab:    core.NewSignal(cx, UsageTabQuotas),
		Snapshot:    core.NewSignal(cx, (*protocol.ResourcesSnapshot)(nil)),
		SnapshotErr: core.NewSignal(cx, ""),
		Sort:        core.NewSignal(cx, ResourceSortMemory),
		EndTarget:   core.NewSignal(cx, (*protocol.ResourceUsage)(nil)),
		Machines:    core.NewSignalFunc(cx, map[string]HostMachine(nil), nil),
	}
}

// PressureDismissed reports whether d hides p at now.
func PressureDismissed(d PressureDismissal, p *protocol.HostPressure, now time.Time) bool {
	if p == nil || d.Kind != p.Kind || !d.Since.Equal(p.Since) {
		return false
	}
	return d.Until.IsZero() || now.Before(d.Until)
}

// NewPressureDismissal hides p for the chosen span starting at now; tomorrow means the next local midnight.
func NewPressureDismissal(p *protocol.HostPressure, span string, now time.Time) PressureDismissal {
	d := PressureDismissal{Kind: p.Kind, Since: p.Since}
	switch span {
	case PressureHideHour:
		d.Until = now.Add(time.Hour)
	case PressureHideTomorrow:
		y, m, day := now.Date()
		d.Until = time.Date(y, m, day+1, 0, 0, 0, 0, now.Location())
	}
	return d
}

// Notice returns the pressure notice the sidebar shows, nil when the host is fine or the user hid this episode. Reactive; while pressure lasts the daemon pushes it every sample, which re-evaluates a timed dismissal.
func (r *ResourcesState) Notice() *protocol.HostPressure {
	p := r.Pressure.Get()
	if PressureDismissed(r.Dismissal.Get(), p, time.Now()) {
		return nil
	}
	return p
}

// DismissNotice hides the current pressure episode on this device.
func (r *ResourcesState) DismissNotice(span string) {
	p := r.Pressure.GetUntracked()
	if p == nil {
		return
	}
	if err := r.Dismissal.Set(NewPressureDismissal(p, span, time.Now())); err != nil {
		r.app.NotifyError(err.Error())
	}
}

// applyPressureEvent stores a host.pressure push (runs on the UI goroutine).
func (r *ResourcesState) applyPressureEvent(ev protocol.HostPressureEvent) {
	r.Pressure.Set(ev.Pressure)
}

// loadPressure reads the active host's current pressure after connecting, since host.pressure is only pushed on the next sample.
func (r *ResourcesState) loadPressure(cl *client.Client) {
	r.app.Scope.Post(func() { r.Pressure.Set(nil) })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		snap, err := cl.ResourcesSnapshot(ctx)
		if err != nil {
			return
		}
		r.app.Scope.Post(func() {
			if r.app.Client() == cl {
				r.Pressure.Set(snap.Pressure)
			}
		})
	}()
}

// RefreshSnapshot loads the active host's resource snapshot for the Resources tab.
func (r *ResourcesState) RefreshSnapshot() {
	cl := r.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		snap, err := cl.ResourcesSnapshot(ctx)
		r.app.Scope.Post(func() {
			if r.app.Client() != cl {
				return
			}
			if err != nil {
				r.SnapshotErr.Set(err.Error())
				return
			}
			r.SnapshotErr.Set("")
			r.Snapshot.Set(&snap)
			r.Pressure.Set(snap.Pressure)
		})
	}()
}

// ConfirmEnd asks before ending a process tree.
func (r *ResourcesState) ConfirmEnd(u protocol.ResourceUsage) {
	r.EndTarget.Set(&u)
}

// End stops the confirmed process tree through the daemon's own kill path and refreshes the list.
func (r *ResourcesState) End() {
	u := r.EndTarget.GetUntracked()
	r.EndTarget.Set(nil)
	cl := r.app.Client()
	if u == nil || cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := cl.EndResource(ctx, *u)
		r.app.Scope.Post(func() {
			if err != nil {
				r.app.NotifyError(err.Error())
			}
		})
		r.app.Scope.Post(r.RefreshSnapshot)
	}()
}

// ResourceGroup is the process trees of one workspace, labeled with its project.
type ResourceGroup struct {
	Key     string
	Project string
	Title   string
	Usage   []protocol.ResourceUsage
	Memory  uint64
}

// GroupResourceUsage groups usage by workspace in sort order, heaviest group first; rows without a known workspace share one group with an empty Title. Ported from Orca resource-chat-row-groups and resource-row-sort.
func GroupResourceUsage(usage []protocol.ResourceUsage, workspaces []protocol.Workspace, projects []protocol.Project, sortBy string) []ResourceGroup {
	projectName := map[string]string{}
	for _, p := range projects {
		projectName[p.ID] = p.Name
	}
	wsByID := map[string]protocol.Workspace{}
	for _, w := range workspaces {
		wsByID[w.ID] = w
	}
	less := func(a, b protocol.ResourceUsage) bool {
		switch sortBy {
		case ResourceSortCPU:
			if a.CPUPercent != b.CPUPercent {
				return a.CPUPercent > b.CPUPercent
			}
		case ResourceSortName:
			if a.Name != b.Name {
				return a.Name < b.Name
			}
		}
		if a.MemoryBytes != b.MemoryBytes {
			return a.MemoryBytes > b.MemoryBytes
		}
		return a.ID < b.ID
	}
	byKey := map[string]*ResourceGroup{}
	var groups []*ResourceGroup
	for _, u := range usage {
		key := u.WorkspaceID
		w, known := wsByID[key]
		if !known {
			key = ""
		}
		g := byKey[key]
		if g == nil {
			g = &ResourceGroup{Key: key}
			if known {
				g.Title, g.Project = w.Title, projectName[w.ProjectID]
			}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.Usage = append(g.Usage, u)
		g.Memory += u.MemoryBytes
	}
	out := make([]ResourceGroup, 0, len(groups))
	for _, g := range groups {
		sort.SliceStable(g.Usage, func(i, j int) bool { return less(g.Usage[i], g.Usage[j]) })
		out = append(out, *g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		// The group of rows without a workspace goes last.
		if (out[i].Key == "") != (out[j].Key == "") {
			return out[j].Key == ""
		}
		if sortBy == ResourceSortName {
			return out[i].Project+out[i].Title < out[j].Project+out[j].Title
		}
		return less(out[i].Usage[0], out[j].Usage[0])
	})
	return out
}

// RefreshHostMachines asks every connected saved host for its machine status; the Hosts settings list calls it when shown and as hosts connect. The active host answers through the app's client, the others through their background sessions. A host that is no longer connected, or fails to answer, loses its status rather than keep a stale one. Runs on the UI goroutine.
func (r *ResourcesState) RefreshHostMachines() {
	clients := map[string]*client.Client{}
	if cl := r.app.Client(); cl != nil {
		clients[r.app.ActiveHostID.GetUntracked()] = cl
	}
	r.app.hostExt.mu.Lock()
	for id, b := range r.app.hostExt.bg {
		if b.cli != nil {
			clients[id] = b.cli
		}
	}
	r.app.hostExt.mu.Unlock()
	r.setHostMachines(func(m map[string]HostMachine) {
		for id := range m {
			if clients[id] == nil {
				delete(m, id)
			}
		}
	})
	for id, cl := range clients {
		go func(id string, cl *client.Client) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			st, err := cl.MachineStatus(ctx)
			var hm HostMachine
			switch {
			case err == nil:
				hm.Status = &st
			case protocol.IsUnsupportedRPCError(err):
				hm.NeedsUpdate = true
			}
			r.app.Scope.Post(func() {
				r.setHostMachines(func(m map[string]HostMachine) {
					if hm.Status == nil && !hm.NeedsUpdate {
						delete(m, id)
						return
					}
					m[id] = hm
				})
			})
		}(id, cl)
	}
}

// setHostMachines applies edit to a copy of the host machine statuses and publishes it.
func (r *ResourcesState) setHostMachines(edit func(map[string]HostMachine)) {
	next := map[string]HostMachine{}
	for k, v := range r.Machines.GetUntracked() {
		next[k] = v
	}
	edit(next)
	r.Machines.Set(next)
}

// FormatBytes renders a byte count with binary units, as memory and disk sizes are shown.
func FormatBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	value := float64(n) / float64(div)
	if value >= 100 {
		return fmt.Sprintf("%.0f %cB", value, "KMGTP"[exp])
	}
	return fmt.Sprintf("%.1f %cB", value, "KMGTP"[exp])
}

// SetHostPressureWarnings turns the active daemon's host pressure sampler on or off through its config.
func (s *AppState) SetHostPressureWarnings(on bool) {
	cl := s.Client()
	if cl == nil {
		return
	}
	cfg := s.DaemonConfig.GetUntracked()
	cfg.HostPressureWarnings = on
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := cl.SetDaemonConfig(ctx, cfg)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.DaemonConfig.Set(saved)
		})
	}()
}
