//go:build !js

package welcome

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// budget is how long the welcome waits for everything it asks. A healthy daemon needs a small part of it.
const budget = 1500 * time.Millisecond

// States of the daemon.
const (
	daemonRunning     = "running"
	daemonStopped     = "stopped"
	daemonSilent      = "silent"      // it did not answer in time
	daemonUnreachable = "unreachable" // Problem says why
)

// Status is what the welcome tells about the daemon and its hosts, and what kaji --json prints.
type Status struct {
	Version string `json:"version"`
	Daemon  string `json:"daemon"`
	// Remote is set when --host or $KAJI_HOST chose the daemon.
	Remote        bool   `json:"remote,omitempty"`
	Address       string `json:"address,omitempty"`
	DaemonVersion string `json:"daemonVersion,omitempty"`
	Problem       string `json:"problem,omitempty"`
	// Hosts is nil when the daemon did not tell about its hosts, or not in time.
	Hosts *Hosts `json:"hosts,omitempty"`
	// Providers is nil when the daemon did not tell about them, or not in time.
	Providers *Providers `json:"providers,omitempty"`
}

// Hosts sums up the daemon's computer and the ones connected to it.
type Hosts struct {
	Online  int `json:"online"`
	Total   int `json:"total"`
	Running int `json:"runningSessions"`
	// Next is the host that gets the next work, or empty when none has room.
	Next    string   `json:"next,omitempty"`
	NextOwn bool     `json:"nextIsDaemonHost,omitempty"`
	NextCPU *float64 `json:"nextCpuPercent,omitempty"`
	// List has the daemon's computer first, then the host that gets the next work.
	List []Host `json:"list"`
}

// Host is one computer.
type Host struct {
	Name    string   `json:"name"`
	Own     bool     `json:"daemonHost,omitempty"`
	Online  bool     `json:"online"`
	CPU     *float64 `json:"cpuPercent,omitempty"`
	Running int      `json:"runningSessions"`
	Next    bool     `json:"next,omitempty"`
	// Reason is one of the protocol's reasons why the host gets no work now.
	Reason string `json:"reason,omitempty"`
}

// Providers has the names of the enabled agents that are installed. The demo agent is left out, because it does no work.
type Providers struct {
	Ready []string `json:"ready"`
	// Use is the ID of the first ready one, for --provider.
	Use string `json:"use,omitempty"`
	// Failing ones are installed but reported a problem when they were asked for their models.
	Failing []string `json:"failing,omitempty"`
}

// collect returns what fn reported last before it ended or the time was up. fn may be stuck in a call that cannot be canceled, so nothing waits for it.
func collect(limit time.Duration, first Status, fn func(ctx context.Context, report func(Status))) Status {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	reports, done := make(chan Status), make(chan struct{})
	go func() {
		defer close(done)
		fn(ctx, func(s Status) {
			select {
			case reports <- s:
			case <-ctx.Done():
			}
		})
	}()
	last := first
	for {
		select {
		case last = <-reports:
		case <-done:
			return last
		case <-ctx.Done():
			return last
		}
	}
}

// ask finds the daemon and asks it about its hosts. It creates no home and starts nothing.
func ask(ctx context.Context, report func(Status)) {
	st := Status{Version: server.Version, Daemon: daemonSilent}
	host, err := cmdutil.RemoteHost()
	if err != nil {
		st.Daemon, st.Problem = daemonUnreachable, err.Error()
		report(st)
		return
	}
	if host != "" {
		st.Remote = true
		// Unlike the value of the flag, this has no password and no pairing secret.
		st.Address = strings.TrimSuffix(strings.TrimPrefix(cmdutil.ShownWSURL(), "ws://"), "/ws")
	} else {
		home, err := config.ResolveHomeDir(cmdutil.FlagHome)
		if err != nil {
			st.Daemon, st.Problem = daemonUnreachable, err.Error()
			report(st)
			return
		}
		rec, ok := config.RunningDaemon(home)
		if !ok {
			st.Daemon = daemonStopped
			report(st)
			return
		}
		st.Address = rec.ListenAddr
	}
	report(st)
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		if ctx.Err() == nil {
			st.Daemon = daemonUnreachable
			st.Problem, _, _ = strings.Cut(err.Error(), "\n")
			report(st)
		}
		return
	}
	defer cl.Close()
	info := cl.ServerInfo()
	st.Daemon, st.DaemonVersion = daemonRunning, info.Version
	report(st)
	// Both at once, so that one that is slow does not hold back the other.
	hosts, providers := make(chan *Hosts, 1), make(chan *Providers, 1)
	go func() {
		var sum *Hosts
		if info.Features.Placement {
			if placed, err := cl.PlacementStatus(ctx); err == nil {
				sum = sumUp(placed)
			}
		}
		hosts <- sum
	}()
	go func() {
		var sum *Providers
		if list, err := cl.ListProviders(ctx); err == nil {
			sum = sortProviders(list)
		}
		providers <- sum
	}()
	for range 2 {
		select {
		case st.Hosts = <-hosts:
		case st.Providers = <-providers:
		}
		report(st)
	}
}

func sortProviders(list []protocol.ProviderSnapshotEntry) *Providers {
	sum := &Providers{Ready: []string{}}
	for _, p := range list {
		if !p.Enabled || p.Provider == "demo" {
			continue
		}
		name := cmp.Or(p.Label, p.Provider)
		switch {
		case p.Status == protocol.ProviderStatusError, p.Status == protocol.ProviderStatusReady && p.CatalogError != "":
			sum.Failing = append(sum.Failing, name)
		case p.Status == protocol.ProviderStatusReady:
			sum.Ready = append(sum.Ready, name)
			sum.Use = cmp.Or(sum.Use, p.Provider)
		}
	}
	return sum
}

func sumUp(placed protocol.PlacementStatus) *Hosts {
	sum := &Hosts{Total: len(placed.Hosts)}
	for _, h := range placed.Hosts {
		host := Host{Name: cmp.Or(h.Name, h.ID, h.ServerID), Own: h.ID == "", Next: h.Next, Reason: h.Reason}
		host.Online = h.Reason != protocol.PlacementOffline && h.Reason != protocol.PlacementNoAnswer
		if host.Online {
			sum.Online++
			if h.Load != nil {
				host.Running, host.CPU = h.Load.Running, h.Load.CPUPercent
				sum.Running += host.Running
			}
		}
		if host.Next {
			sum.Next, sum.NextOwn, sum.NextCPU = host.Name, host.Own, host.CPU
		}
		sum.List = append(sum.List, host)
	}
	rank := func(h Host) int {
		switch {
		case h.Own:
			return 0
		case h.Next:
			return 1
		case h.Online:
			return 2
		}
		return 3
	}
	slices.SortStableFunc(sum.List, func(a, b Host) int { return rank(a) - rank(b) })
	return sum
}
