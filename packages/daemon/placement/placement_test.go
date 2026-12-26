//go:build !js

package placement

import (
	"context"
	"errors"
	"maps"
	"math"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func ptr[T any](v T) *T { return &v }

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func idle() Reading {
	return Reading{Cores: 8, MemoryTotal: 32 << 30, CPUPercent: ptr(5.0), MemoryPercent: ptr(20.0), DiskFree: ptr(uint64(100 << 30))}
}

func TestCapsDefaultToTheMachine(t *testing.T) {
	for _, tc := range []struct {
		cores  int
		memory uint64
		want   int
	}{{8, 32 << 30, 8}, {16, 8 << 30, 4}, {4, 1 << 30, 1}, {0, 0, 1}, {6, 0, 6}} {
		if got := (protocol.PlacementConfig{}).Effective(tc.cores, tc.memory); got.MaxSessions != tc.want || got.MaxCPUPercent != 80 || got.MaxMemoryPercent != 85 || got.MinFreeDiskGB != 10 {
			t.Errorf("%d cores, %d bytes: %+v, want %d sessions", tc.cores, tc.memory, got, tc.want)
		}
	}
}

func TestGaugeRefusesAtEveryCap(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Reading, *protocol.PlacementConfig)
		want string
	}{
		{"idle", func(*Reading, *protocol.PlacementConfig) {}, ""},
		{"off", func(_ *Reading, c *protocol.PlacementConfig) { c.Disabled = true }, protocol.PlacementOff},
		{"draining", func(r *Reading, _ *protocol.PlacementConfig) { r.Draining = true }, protocol.PlacementDraining},
		{"sessions", func(r *Reading, c *protocol.PlacementConfig) { r.Running, c.MaxSessions = 2, 2 }, protocol.PlacementSessions},
		{"cpu", func(r *Reading, _ *protocol.PlacementConfig) { r.CPUPercent = ptr(200.0) }, protocol.PlacementCPU},
		{"own cpu cap", func(r *Reading, c *protocol.PlacementConfig) { r.CPUPercent, c.MaxCPUPercent = ptr(45.0), 40 }, protocol.PlacementCPU},
		{"memory", func(r *Reading, _ *protocol.PlacementConfig) { r.MemoryPercent = ptr(90.0) }, protocol.PlacementMemory},
		{"disk", func(r *Reading, _ *protocol.PlacementConfig) { r.DiskFree = ptr(uint64(1 << 30)) }, protocol.PlacementDisk},
		{"unknown readings", func(r *Reading, _ *protocol.PlacementConfig) { *r = Reading{Cores: 2} }, ""},
	} {
		r, cfg := idle(), protocol.PlacementConfig{}
		tc.edit(&r, &cfg)
		if l := NewGauge().Load(r, cfg); l.Reason != tc.want || l.Accepting != (tc.want == "") {
			t.Errorf("%s: %q, accepting %v, want %q", tc.name, l.Reason, l.Accepting, tc.want)
		}
	}
}

func TestGaugeReopensOnlyClearlyBelowTheCap(t *testing.T) {
	g := NewGauge()
	step := func(memory float64) bool {
		r := idle()
		r.MemoryPercent = &memory
		return g.Load(r, protocol.PlacementConfig{}).Accepting
	}
	for i, s := range []struct {
		memory float64
		want   bool
	}{{84, true}, {85, false}, {84, false}, {76, false}, {75, true}, {84, true}} {
		if got := step(s.memory); got != s.want {
			t.Errorf("step %d at %v%%: accepting %v, want %v", i, s.memory, got, s.want)
		}
	}
}

func TestGaugeSmoothsCPU(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	load := func(cpu float64) protocol.HostLoad {
		r := idle()
		r.CPUPercent = &cpu
		return g.Load(r, protocol.PlacementConfig{})
	}
	load(10)
	c.t = c.t.Add(2 * time.Second)
	if l := load(100); !l.Accepting || *l.CPUPercent > 30 {
		t.Errorf("a short burst reads %v%%, accepting %v", *l.CPUPercent, l.Accepting)
	}
	for range 15 {
		c.t = c.t.Add(2 * time.Second)
		load(100)
	}
	if l := load(100); l.Accepting {
		t.Errorf("half a minute at full load still accepts work at %v%%", *l.CPUPercent)
	}
	for range 5 {
		c.t = c.t.Add(2 * time.Second)
		load(5)
	}
	if l := load(5); !l.Accepting {
		t.Errorf("ten idle seconds after the load the host is still closed at %v%%", *l.CPUPercent)
	}
	c.t = c.t.Add(2 * time.Minute)
	if l := load(10); *l.CPUPercent != 10 {
		t.Errorf("an old reading still counts: %v%%", *l.CPUPercent)
	}
}

func TestGaugeRidesOutAShortBuild(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	r := idle()
	r.CPUPercent = ptr(40.0)
	g.Load(r, protocol.PlacementConfig{})
	r.CPUPercent = ptr(100.0)
	for range 5 {
		c.t = c.t.Add(3 * time.Second)
		if l := g.Load(r, protocol.PlacementConfig{}); !l.Accepting {
			t.Fatalf("a build of 15 seconds closed the host at %v%%", *l.CPUPercent)
		}
	}
	for range 60 {
		c.t = c.t.Add(3 * time.Second)
		g.Load(r, protocol.PlacementConfig{MaxCPUPercent: 100})
	}
	if l := g.Load(r, protocol.PlacementConfig{MaxCPUPercent: 100}); l.Accepting {
		t.Errorf("a cap of 100 is never reached: %v%%", *l.CPUPercent)
	}
}

func TestReservationsHoldTheirRoom(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	cfg := protocol.PlacementConfig{MaxSessions: 2}
	var mu sync.Mutex
	var ids []string
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if id, _ := g.Reserve(idle(), cfg); id != "" {
				mu.Lock()
				ids = append(ids, id)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(ids) != 2 {
		t.Fatalf("%d reservations for 2 sessions", len(ids))
	}
	g.Release(ids[0])
	id, load := g.Reserve(idle(), cfg)
	if id == "" || load.Reserved != 2 || load.Score != 1 {
		t.Errorf("after a release: %q, %+v", id, load)
	}
	c.t = c.t.Add(reservationTTL + time.Second)
	if l := g.Load(idle(), cfg); l.Reserved != 0 || !l.Accepting {
		t.Errorf("abandoned reservations stay: %+v", l)
	}
}

type fakeSource struct {
	mu    sync.Mutex
	hosts []Host
	loads map[string]protocol.HostLoad
	errs  map[string]error
}

func (f *fakeSource) Hosts() []Host { return f.hosts }

func (f *fakeSource) Load(_ context.Context, id string) (protocol.HostLoad, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loads[id], f.errs[id]
}

func (f *fakeSource) set(id string, score float64, reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads[id] = protocol.HostLoad{Score: score, Reason: reason, Accepting: reason == ""}
}

func newFake(c *clock, ids ...string) (*fakeSource, *Placer) {
	f := &fakeSource{loads: map[string]protocol.HostLoad{}, errs: map[string]error{}}
	for _, id := range ids {
		f.hosts = append(f.hosts, Host{ID: id, Name: "host " + id, Online: true})
	}
	p := NewPlacer(f)
	p.now = c.now
	return f, p
}

func TestPlacerFollowsLoadWithoutFlapping(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "", "a", "b")
	next := func() string {
		t.Helper()
		c.t = c.t.Add(Interval)
		order := p.Order(t.Context(), anyWork)
		if len(order) == 0 {
			return "none"
		}
		return order[0].ID
	}
	f.set("", .5, "")
	f.set("a", .2, "")
	f.set("b", .3, "")
	if got := next(); got != "a" {
		t.Fatalf("the least loaded is a, got %q", got)
	}
	// Two hosts that trade places by a little keep the choice.
	for i := range 10 {
		f.set("a", .2+.1*float64(i%2), "")
		f.set("b", .3-.1*float64(i%2), "")
		if got := next(); got != "a" {
			t.Fatalf("round %d: the choice flapped to %q", i, got)
		}
	}
	f.set("a", .6, "")
	f.set("b", .2, "")
	if got := next(); got != "b" {
		t.Errorf("a clearly less loaded host is not taken: %q", got)
	}
	f.set("b", .1, protocol.PlacementMemory)
	if got := next(); got != "" {
		t.Errorf("a full host keeps the choice: %q", got)
	}
	f.set("", 1, protocol.PlacementCPU)
	f.set("a", 1, protocol.PlacementCPU)
	if got := next(); got != "none" {
		t.Errorf("work goes to %q while all are full", got)
	}
}

func TestPlacerSkipsHostsItCannotJudge(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "", "gone", "old", "silent")
	f.hosts[1].Online = false
	f.errs["old"] = errors.New(`unsupported RPC "host.load.get.request"`)
	for _, id := range []string{"gone", "old", "silent"} {
		f.set(id, 0, "")
	}
	f.set("", .9, "")
	p.Refresh(t.Context())
	f.mu.Lock()
	f.errs["silent"] = context.DeadlineExceeded
	f.mu.Unlock()
	for range 4 {
		c.t = c.t.Add(Interval)
		p.Refresh(t.Context())
	}
	want := map[string]string{"": "", "gone": protocol.PlacementOffline, "old": protocol.PlacementOutdated, "silent": protocol.PlacementNoAnswer}
	for _, h := range p.Status(t.Context()).Hosts {
		if h.Reason != want[h.ID] || h.Next != (h.ID == "") {
			t.Errorf("%q: reason %q, next %v", h.ID, h.Reason, h.Next)
		}
	}
	if order := p.Order(t.Context(), anyWork); len(order) != 1 || order[0].ID != "" {
		t.Errorf("order %+v", order)
	}
}

// Several daemons that place work at the same moment, each with its own view, must fill a fleet to its caps and not beyond.
func TestIndependentPlacersRespectTheCaps(t *testing.T) {
	const hosts, placers, work = 4, 5, 12
	c := &clock{time.Unix(1000, 0)}
	cfg := protocol.PlacementConfig{MaxSessions: 3}
	gauges := map[string]*Gauge{}
	var ids []string
	for i := range hosts {
		id := string(rune('a' + i))
		ids, gauges[id] = append(ids, id), NewGauge()
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	placed := map[string]int{}
	for range placers {
		src := &gaugeSource{ids: ids, gauges: gauges, cfg: cfg}
		p := NewPlacer(src)
		p.now = c.now
		p.Refresh(t.Context())
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range work {
				for _, h := range p.Order(context.Background(), anyWork) {
					id, load := gauges[h.ID].Reserve(idle(), cfg)
					p.Note(h.ID, load)
					if id != "" {
						mu.Lock()
						placed[h.ID]++
						mu.Unlock()
						break
					}
				}
			}
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if placed[id] != cfg.MaxSessions {
			t.Errorf("host %s runs %d sessions, its cap is %d", id, placed[id], cfg.MaxSessions)
		}
	}
}

type gaugeSource struct {
	ids    []string
	gauges map[string]*Gauge
	cfg    protocol.PlacementConfig
}

func (s *gaugeSource) Hosts() (out []Host) {
	for _, id := range s.ids {
		out = append(out, Host{ID: id, Online: true})
	}
	return out
}

func (s *gaugeSource) Load(_ context.Context, id string) (protocol.HostLoad, error) {
	return s.gauges[id].Load(idle(), s.cfg), nil
}

func TestScoreIsTheTightestCap(t *testing.T) {
	r := idle()
	r.Running, r.Queued, r.CPUPercent, r.MemoryPercent = 1, 1, ptr(20.0), ptr(68.0)
	if l := NewGauge().Load(r, protocol.PlacementConfig{MaxSessions: 4}); math.Abs(l.Score-.8) > 1e-9 {
		t.Errorf("score %v, want memory's 68/85", l.Score)
	}
}

func TestGaugeStaggeredReservationExpiry(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	cfg := protocol.PlacementConfig{MaxSessions: 3}

	id1, l1 := g.Reserve(idle(), cfg)
	if id1 == "" || l1.Reserved != 1 || !l1.Accepting {
		t.Fatalf("first reserve: %q %+v", id1, l1)
	}
	c.t = c.t.Add(time.Minute)
	id2, l2 := g.Reserve(idle(), cfg)
	if id2 == "" || l2.Reserved != 2 || !l2.Accepting {
		t.Fatalf("second reserve: %q %+v", id2, l2)
	}
	// Advance past first reservation TTL but before second reservation TTL.
	c.t = c.t.Add(time.Minute + 5*time.Second)
	l3 := g.Load(idle(), cfg)
	if l3.Reserved != 1 || !l3.Accepting {
		t.Fatalf("after first expiry: %+v, want Reserved=1", l3)
	}
	// Advance past second reservation TTL.
	c.t = c.t.Add(time.Minute + 5*time.Second)
	l4 := g.Load(idle(), cfg)
	if l4.Reserved != 0 || !l4.Accepting {
		t.Fatalf("after second expiry: %+v, want Reserved=0", l4)
	}
}

func TestPlacerPrunesRemovedHosts(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "", "a", "b")
	f.set("", 0.5, "")
	f.set("a", 0.2, "")
	f.set("b", 0.3, "")
	p.Refresh(t.Context())
	if len(p.Order(t.Context(), anyWork)) != 3 {
		t.Fatalf("expected 3 hosts")
	}
	// Remove host "a" from source.
	f.hosts = []Host{f.hosts[0], f.hosts[2]}
	c.t = c.t.Add(Interval)
	p.Refresh(t.Context())
	order := p.Order(t.Context(), anyWork)
	if len(order) != 2 || order[0].ID != "b" {
		t.Fatalf("unexpected order after removal: %+v", order)
	}
	if _, still := p.readings["a"]; still {
		t.Fatal("removed host reading was not pruned")
	}
}

func TestGaugeReservationIDsUnique(t *testing.T) {
	g := NewGauge()
	cfg := protocol.PlacementConfig{MaxSessions: 2000}
	const workers, perWorker = 8, 64
	var mu sync.Mutex
	seen := make(map[string]struct{}, workers*perWorker)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perWorker {
				id, _ := g.Reserve(idle(), cfg)
				if id == "" {
					t.Errorf("expected reservation ID")
					return
				}
				mu.Lock()
				if _, dup := seen[id]; dup {
					t.Errorf("duplicate reservation ID %q", id)
				}
				seen[id] = struct{}{}
				mu.Unlock()
				g.Release(id)
			}
		}()
	}
	wg.Wait()
	if len(seen) != workers*perWorker {
		t.Fatalf("got %d unique IDs, want %d", len(seen), workers*perWorker)
	}
}

func TestLoadCarriesLabelsAndTaints(t *testing.T) {
	g := NewGauge()
	if l := g.Load(idle(), protocol.PlacementConfig{}); !maps.Equal(l.Caps.Labels, map[string]string{"os": runtime.GOOS, "arch": runtime.GOARCH}) || len(l.Caps.Taints) != 0 {
		t.Errorf("without a config: %+v", l.Caps)
	}
	cfg := protocol.PlacementConfig{Labels: map[string]string{"gpu": "yes", "os": "nixos"}, Taints: []string{"ci"}}
	first := g.Load(idle(), cfg)
	want := map[string]string{"os": "nixos", "arch": runtime.GOARCH, "gpu": "yes"}
	if !maps.Equal(first.Caps.Labels, want) || !slices.Equal(first.Caps.Taints, []string{"ci"}) {
		t.Errorf("configured: %+v", first.Caps)
	}
	if !first.Accepting {
		t.Error("a taint closes the host for all work")
	}
	if len(cfg.Labels) != 2 {
		t.Errorf("the config now has %v", cfg.Labels)
	}
	// Changes to the config, even in its own memory, reach the next load and not the ones handed out.
	cfg.Labels["gpu"], cfg.Taints[0] = "no", "slow"
	_, second := g.Reserve(idle(), cfg)
	if second.Caps.Labels["gpu"] != "no" || second.Caps.Taints[0] != "slow" {
		t.Errorf("changed: %+v", second.Caps)
	}
	if !maps.Equal(first.Caps.Labels, want) || first.Caps.Taints[0] != "ci" {
		t.Errorf("an earlier load changed to %+v", first.Caps)
	}
	if l := g.Load(idle(), protocol.PlacementConfig{}); len(l.Caps.Labels) != 2 || l.Caps.Labels["os"] != runtime.GOOS || len(l.Caps.Taints) != 0 {
		t.Errorf("cleared: %+v", l.Caps)
	}
}

func TestPlacerFollowsHostRules(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "", "ci", "gpu", "old")
	set := func(id string, score float64, caps protocol.PlacementConfig) {
		f.loads[id] = protocol.HostLoad{Score: score, Accepting: true, Caps: caps}
	}
	set("", .9, protocol.PlacementConfig{Labels: map[string]string{"os": "linux"}})
	set("ci", .1, protocol.PlacementConfig{Labels: map[string]string{"os": "linux"}, Taints: []string{"ci"}})
	set("gpu", .5, protocol.PlacementConfig{Labels: map[string]string{"os": "linux", "gpu": "yes"}})
	// A daemon that predates labels reports none.
	set("old", .6, protocol.PlacementConfig{})
	gpu := map[string]string{"gpu": "yes"}
	for _, tc := range []struct {
		name  string
		rules protocol.HostRules
		want  []string
	}{
		{"no rules", protocol.HostRules{}, []string{"gpu", "old", ""}},
		{"tolerated taint", protocol.HostRules{Tolerations: []string{"ci"}}, []string{"ci", "gpu", "old", ""}},
		{"label", protocol.HostRules{NodeSelector: gpu}, []string{"gpu"}},
		{"label everyone but the old host has", protocol.HostRules{NodeSelector: map[string]string{"os": "linux"}}, []string{"gpu", ""}},
		{"label nobody has", protocol.HostRules{NodeSelector: map[string]string{"gpu": "no"}}, nil},
		{"no rules again", protocol.HostRules{}, []string{"gpu", "old", ""}},
	} {
		var got []string
		for _, h := range p.Order(t.Context(), tc.rules) {
			got = append(got, h.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		// Work with rules does not move the host that gets the next work without any.
		for _, h := range p.Status(t.Context()).Hosts {
			if h.Next != (h.ID == "gpu") {
				t.Errorf("%s: next of %q is %v", tc.name, h.ID, h.Next)
			}
		}
	}

	f.hosts[1].Online = false
	c.t = c.t.Add(Interval)
	reasons := func(st protocol.PlacementStatus) map[string]string {
		out := map[string]string{}
		for _, h := range st.Hosts {
			out[h.ID] = h.Reason
		}
		return out
	}
	if got, want := reasons(p.Status(t.Context())), map[string]string{"": "", "ci": protocol.PlacementOffline, "gpu": "", "old": ""}; !maps.Equal(got, want) {
		t.Errorf("status %v, want %v", got, want)
	}
	if got, want := reasons(p.StatusFor(t.Context(), protocol.HostRules{NodeSelector: gpu})), map[string]string{"": protocol.PlacementLabels, "ci": protocol.PlacementLabels, "gpu": "", "old": protocol.PlacementLabels}; !maps.Equal(got, want) {
		t.Errorf("status for the gpu %v, want %v", got, want)
	}
	if got := reasons(p.StatusFor(t.Context(), protocol.HostRules{Tolerations: []string{"ci"}})); got["ci"] != protocol.PlacementOffline {
		t.Errorf("a host that may come back says %q", got["ci"])
	}
}
