//go:build !js

package hub

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// Note: why the fleet spreads this way is in .agents/notes/implemented/feature/2026-12-26-joining-once-meshes-the-fleet.md.

const (
	// fleetInterval is how often linked daemons compare their fleets even if nothing changed here.
	fleetInterval = 2 * time.Minute
	// fleetSettle lets several changes, such as the links of a starting daemon, go out together.
	fleetSettle      = 300 * time.Millisecond
	fleetCallTimeout = 15 * time.Second
	// fleetRetry is how long an unreachable host is left alone before the addresses others know are tried again.
	fleetRetry      = 5 * time.Minute
	fleetMaxMembers = 1000
	fleetMaxAddrs   = 8
	fleetMaxName    = 200
)

// ErrHostsPrivate refuses an exchange with a daemon that keeps its hosts to itself.
var ErrHostsPrivate = errors.New("this daemon keeps its connected hosts private")

// FleetConfig connects a Fleet to its daemon.
type FleetConfig struct {
	Store    *store.Store
	Links    *LinkManager
	ServerID string
	// Name is what this computer calls itself. The name another daemon gave it goes before.
	Name string
	// Enabled reports whether this daemon shares its hosts.
	Enabled func() bool
	// SelfAddresses lists the URLs under which peer may reach this daemon, the best first.
	SelfAddresses func(ctx context.Context, peer protocol.ConnectedHost) []string
	// ShareAddress returns the URL of a host as another computer can use it, or "" if it must stay here.
	ShareAddress func(ctx context.Context, h protocol.ConnectedHost) string
	Logger       *slog.Logger
}

// Fleet gives every daemon the same list of hosts. Over each link, whichever side opened it, two daemons exchange the members they know, so adding a host on one daemon makes it known to all.
type Fleet struct {
	cfg    FleetConfig
	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{}
	wg     sync.WaitGroup

	// mu makes reading the fleet and applying what another daemon said one step.
	mu     sync.Mutex
	closed bool
	// tried is when the addresses of a host were last tried; a zero time means that this is going on.
	tried map[string]time.Time
}

// NewFleet creates a Fleet, which does nothing before Start.
func NewFleet(cfg FleetConfig) *Fleet {
	ctx, cancel := context.WithCancel(context.Background())
	return &Fleet{cfg: cfg, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), tried: map[string]time.Time{}}
}

// ownedByOneDaemon reports whether h is a cloud node. Only the daemon that pays for it has its key and ends it.
func ownedByOneDaemon(h protocol.ConnectedHost) bool { return strings.HasPrefix(h.ID, "cloud-") }

// Start begins to exchange fleets over the links.
func (f *Fleet) Start() { f.wg.Go(f.run) }

// Close ends all exchanges.
func (f *Fleet) Close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	f.cancel()
	f.wg.Wait()
}

// Wake makes the fleet look for news to tell. It never blocks.
func (f *Fleet) Wake() {
	if f == nil {
		return
	}
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// Exchange talks to every linked daemon now, whether or not there is news.
func (f *Fleet) Exchange() { f.round(nil, true) }

// told is what a linked daemon last heard from this one.
type told struct {
	cli  *client.Client
	what string
}

func (f *Fleet) run() {
	heard := map[string]told{}
	tick := time.NewTicker(fleetInterval)
	defer tick.Stop()
	for {
		all := false
		select {
		case <-f.ctx.Done():
			return
		case <-tick.C:
			all = true
		case <-f.wake:
			select {
			case <-f.ctx.Done():
				return
			case <-time.After(fleetSettle):
			}
			// Wakes during the pause are covered by the round below.
			select {
			case <-f.wake:
			default:
			}
		}
		if f.cfg.Enabled() {
			heard = f.round(heard, all)
		}
	}
}

// round tells each linked daemon about the fleet that has not heard the current state, or every one, and applies the answers.
func (f *Fleet) round(heard map[string]told, all bool) map[string]told {
	members, err := f.members(f.ctx)
	if err != nil {
		f.cfg.Logger.Warn("read the fleet", "error", err)
		return heard
	}
	raw, _ := json.Marshal(members)
	what := string(raw)
	next := map[string]told{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, o := range f.cfg.Links.online() {
		if ownedByOneDaemon(o.host) || !o.cli.ServerInfo().Features.FleetSync {
			continue
		}
		now := told{cli: o.cli, what: what}
		if !all && heard[o.host.ID] == now {
			mu.Lock()
			next[o.host.ID] = now
			mu.Unlock()
			continue
		}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(f.ctx, fleetCallTimeout)
			defer cancel()
			req := protocol.FleetSync{ServerID: f.cfg.ServerID, Members: slices.Clone(members)}
			for i := range req.Members {
				if req.Members[i].ServerID == f.cfg.ServerID {
					req.Members[i].Addresses = f.cfg.SelfAddresses(ctx, o.host)
				}
			}
			var res protocol.FleetSync
			err := o.cli.Call(ctx, protocol.MsgHubFleetSyncReq, req, &res)
			if err == nil && res.ServerID != o.cli.ServerInfo().ServerID {
				err = errors.New("the answer came from another daemon")
			}
			if err == nil {
				err = f.apply(res)
			}
			if err != nil {
				// The next tick tries again.
				if f.ctx.Err() == nil {
					f.cfg.Logger.Warn("exchange the fleet", "host", o.host.Name, "error", err)
				}
				return
			}
			mu.Lock()
			next[o.host.ID] = now
			mu.Unlock()
		})
	}
	wg.Wait()
	return next
}

// Receive applies what another daemon said and answers with the fleet as this one knows it.
func (f *Fleet) Receive(ctx context.Context, in protocol.FleetSync) (protocol.FleetSync, error) {
	if !f.cfg.Enabled() {
		return protocol.FleetSync{}, ErrHostsPrivate
	}
	if in.ServerID == "" || in.ServerID == f.cfg.ServerID {
		return protocol.FleetSync{}, errors.New("a fleet exchange needs the serverId of another daemon")
	}
	if err := f.apply(in); err != nil {
		return protocol.FleetSync{}, err
	}
	members, err := f.members(ctx)
	if err != nil {
		return protocol.FleetSync{}, err
	}
	for _, m := range members {
		if m.ServerID == in.ServerID && m.Left() {
			// A removed daemon only learns that it was removed.
			m.Addresses = nil
			members = []protocol.FleetMember{m}
			break
		}
	}
	return protocol.FleetSync{ServerID: f.cfg.ServerID, Members: members}, nil
}

// members returns every daemon this one knows of in the order of their IDs, this one without addresses.
func (f *Fleet) members(ctx context.Context) ([]protocol.FleetMember, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	hosts, err := f.cfg.Store.ListConnectedHosts()
	if err != nil {
		return nil, err
	}
	self := protocol.FleetMember{ServerID: f.cfg.ServerID}
	for _, h := range hosts {
		if h.ServerID == "" || h.FromFleet || ownedByOneDaemon(h) {
			continue
		}
		// Hosts from before there was a fleet have no times yet. Whoever added a host also put this daemon into the fleet.
		added := h.CreatedAt.UnixMilli()
		self.JoinedAt = max(self.JoinedAt, added)
		if err := f.cfg.Store.MergeFleetMember(protocol.FleetMember{ServerID: h.ServerID, JoinedAt: added}); err != nil {
			return nil, err
		}
	}
	if err := f.cfg.Store.MergeFleetMember(self); err != nil {
		return nil, err
	}
	known, err := f.cfg.Store.FleetMembers()
	if err != nil {
		return nil, err
	}
	byServer := map[string]protocol.ConnectedHost{}
	for _, h := range hosts {
		if h.ServerID != "" && !ownedByOneDaemon(h) {
			byServer[h.ServerID] = h
		}
	}
	out := make([]protocol.FleetMember, 0, len(known))
	for id, m := range known {
		if h, ok := byServer[id]; ok && !m.Left() {
			m.Name = h.Name
			if u := f.cfg.ShareAddress(ctx, h); u != "" {
				m.Addresses = []string{u}
			}
		}
		if id == f.cfg.ServerID && m.Name == "" {
			m.Name = f.cfg.Name
		}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b protocol.FleetMember) int { return strings.Compare(a.ServerID, b.ServerID) })
	return out, nil
}

// apply takes over what another daemon said: it adds the hosts that are new here, removes those that left and looks for a better address of learned hosts that do not answer.
func (f *Fleet) apply(in protocol.FleetSync) error {
	if len(in.Members) > fleetMaxMembers {
		return errors.New("the fleet of the other daemon is too large")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return context.Canceled
	}
	st := f.cfg.Store
	merge := func(m protocol.FleetMember) error {
		known := protocol.FleetMember{ServerID: m.ServerID, JoinedAt: m.JoinedAt, RemovedAt: m.RemovedAt}
		if m.ServerID == f.cfg.ServerID {
			// This computer then introduces itself with the name its user gave it on the other one.
			known.Name = fleetName(m.Name)
		}
		return st.MergeFleetMember(known)
	}
	// The sender first: one that was removed has no say about the others, only about having joined again.
	for _, m := range in.Members {
		if m.ServerID == in.ServerID {
			if err := merge(m); err != nil {
				return err
			}
		}
	}
	known, err := st.FleetMembers()
	if err != nil || known[in.ServerID].Left() {
		return err
	}
	for _, m := range in.Members {
		if m.ServerID != "" && m.ServerID != in.ServerID {
			if err := merge(m); err != nil {
				return err
			}
		}
	}
	if known, err = st.FleetMembers(); err != nil {
		return err
	}
	hosts, err := st.ListConnectedHosts()
	if err != nil {
		return err
	}
	selfLeft := known[f.cfg.ServerID].Left()
	changed := false
	here := map[string]protocol.ConnectedHost{}
	taken := map[string]bool{}
	for _, h := range hosts {
		if h.ServerID != "" && !ownedByOneDaemon(h) && (known[h.ServerID].Left() || selfLeft && h.FromFleet) {
			if err := st.DeleteConnectedHost(h.ID); err != nil {
				return err
			}
			changed = true
			continue
		}
		taken[h.ID], taken[h.URL] = true, true
		if h.ServerID != "" {
			here[h.ServerID] = h
		}
	}
	live := f.cfg.Links.Overlay(hosts)
	for _, m := range in.Members {
		if selfLeft || m.ServerID == "" || m.ServerID == f.cfg.ServerID || known[m.ServerID].Left() {
			continue
		}
		addrs := fleetAddresses(m.Addresses)
		if len(addrs) == 0 {
			continue
		}
		if h, ok := here[m.ServerID]; ok {
			i := slices.IndexFunc(live, func(l protocol.ConnectedHost) bool { return l.ID == h.ID })
			if h.FromFleet && !h.Disabled && (live[i].Status == LinkOffline || live[i].Status == LinkError) && (len(addrs) > 1 || addrs[0] != h.URL) {
				f.findAddress(h, addrs, m.ServerID == in.ServerID)
			}
			continue
		}
		if slices.ContainsFunc(addrs, func(u string) bool { return taken[u] }) {
			// The user added this host here, and it has not answered yet.
			continue
		}
		h := protocol.ConnectedHost{ID: "host-" + strings.TrimPrefix(m.ServerID, "kaji-"), Name: fleetName(m.Name), URL: addrs[0], ServerID: m.ServerID, Status: "unknown", FromFleet: true}
		if h.Name == "" {
			h.Name = anytls.Redact(h.URL)
		}
		if taken[h.ID] {
			h.ID = "host-" + uuid.NewString()[:8]
		}
		if h, err = st.SaveConnectedHost(h); err != nil {
			return err
		}
		f.cfg.Logger.Info("learned of a host", "host", h.Name, "serverId", h.ServerID, "from", in.ServerID)
		taken[h.ID], taken[h.URL], here[h.ServerID] = true, true, h
		changed = true
		if len(addrs) > 1 {
			f.findAddress(h, addrs, true)
		}
	}
	if changed {
		f.cfg.Links.Sync()
		f.Wake()
	}
	return nil
}

// findAddress tries the addresses of a learned host in the background and saves the first in order at which that very daemon answers. The caller holds mu.
func (f *Fleet) findAddress(h protocol.ConnectedHost, addrs []string, now bool) {
	if at, ok := f.tried[h.ServerID]; ok && (at.IsZero() || !now && time.Since(at) < fleetRetry) {
		return
	}
	f.tried[h.ServerID] = time.Time{}
	f.wg.Go(func() {
		answered := make([]bool, len(addrs))
		var wg sync.WaitGroup
		for i, u := range addrs {
			wg.Go(func() { answered[i] = f.cfg.Links.answers(f.ctx, u, h.ServerID) })
		}
		wg.Wait()
		f.mu.Lock()
		defer f.mu.Unlock()
		f.tried[h.ServerID] = time.Now()
		best := slices.Index(answered, true)
		if best < 0 || f.closed {
			return
		}
		// What was saved meanwhile wins: the host may be gone, or the user may have changed it.
		cur, ok := f.cfg.Links.storedHost(h.ID)
		if !ok || !cur.FromFleet || cur.ServerID != h.ServerID || cur.URL != h.URL || cur.URL == addrs[best] {
			return
		}
		cur.URL = addrs[best]
		if _, err := f.cfg.Store.SaveConnectedHost(cur); err != nil {
			f.cfg.Logger.Warn("save the address of a host", "host", cur.Name, "error", err)
			return
		}
		f.cfg.Links.Sync()
		f.Wake()
	})
}

// fleetAddresses keeps the addresses that name a daemon and nothing else. One with a credential or a key file does not belong in an exchange.
func fleetAddresses(in []string) []string {
	var out []string
	for _, raw := range in {
		u, err := hostURL(raw)
		if err != nil || anytls.IsURI(u) || slices.Contains(out, u) {
			continue
		}
		if t, err := sshtunnel.ParseURI(u); strings.HasPrefix(u, "ssh://") && (err != nil || t.IdentityFile != "") {
			continue
		}
		if out = append(out, u); len(out) == fleetMaxAddrs {
			break
		}
	}
	return out
}

func fleetName(name string) string {
	r := []rune(strings.TrimSpace(name))
	return string(r[:min(len(r), fleetMaxName)])
}
