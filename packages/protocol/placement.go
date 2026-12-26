package protocol

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Placement across hosts: every daemon reports its live load and enforces its own caps, and the daemon a client talks to starts new work on the least loaded of the hosts it is linked to, itself included.
const (
	// MsgHostLoadReq reads the live load of the daemon that answers.
	MsgHostLoadReq  = "host.load.get.request"
	MsgHostLoadResp = "host.load.get.response"
	// MsgHostReserveReq asks a daemon to keep room for a workspace that is about to be created there. The daemon refuses when it has reached a cap or cannot do the work.
	MsgHostReserveReq  = "host.load.reserve.request"
	MsgHostReserveResp = "host.load.reserve.response"
	// MsgPlacementStatusReq lists the hosts new work can go to, as the daemon that answers sees them.
	MsgPlacementStatusReq  = "placement.get_status.request"
	MsgPlacementStatusResp = "placement.get_status.response"
)

// Defaults of PlacementConfig.
const (
	DefaultPlacementMaxCPUPercent    = 80
	DefaultPlacementMaxMemoryPercent = 85
	DefaultPlacementMinFreeDiskGB    = 10
	// What one more session is expected to use, by which the room that a machine has left is counted.
	DefaultPlacementSessionCores    = 1.0
	DefaultPlacementSessionMemoryGB = 2.0
	DefaultPlacementSessionDiskGB   = 2.0
)

// PlacementConfig caps what automatic placement may start on this machine, so that the other work on it keeps its share. It does not limit what a user starts on this host by choosing it. A zero cap means its default.
type PlacementConfig struct {
	// Disabled keeps automatically placed work off this machine.
	Disabled bool `json:"disabled,omitempty" yaml:"disabled,omitempty"`
	// MaxSessions is how many sessions may run at once, however idle the machine is; 0 allows one per core, and at most one per 2 GB of memory. How many can start now depends on what else runs on the machine, see HostLoad.Slots.
	MaxSessions int `json:"maxSessions,omitempty" yaml:"max_sessions,omitempty"`
	// MaxCPUPercent and MaxMemoryPercent are how busy the whole machine may be, whatever keeps it busy.
	MaxCPUPercent    int `json:"maxCpuPercent,omitempty" yaml:"max_cpu_percent,omitempty"`
	MaxMemoryPercent int `json:"maxMemoryPercent,omitempty" yaml:"max_memory_percent,omitempty"`
	// MinFreeDiskGB is the free space that must be left on every volume with workspaces and on the one new worktrees go to.
	MinFreeDiskGB int `json:"minFreeDiskGb,omitempty" yaml:"min_free_disk_gb,omitempty"`
	// SessionCores, SessionMemoryGB and SessionDiskGB are what one more session is expected to take. Divided into the room that is left below the caps, they give the number of sessions that can start now.
	// They are sent when they are 0 too, for the reason that Labels are.
	SessionCores    float64 `json:"sessionCores" yaml:"session_cores,omitempty"`
	SessionMemoryGB float64 `json:"sessionMemoryGb" yaml:"session_memory_gb,omitempty"`
	SessionDiskGB   float64 `json:"sessionDiskGb" yaml:"session_disk_gb,omitempty"`
	// Labels describe the machine to work that needs a certain kind, such as gpu=yes. They come on top of HostLabelOS and HostLabelArch and win over them.
	// Labels and Taints are sent when they are empty too: a config that leaves them out comes from a client that does not know them and must not clear them.
	Labels map[string]string `json:"labels" yaml:"labels,omitempty"`
	// Taints, each key or key=value, keep off all placed work that does not tolerate them. Work a user starts here by choosing the host ignores them.
	Taints []string `json:"taints" yaml:"taints,omitempty"`
}

// Effective is the config with its defaults filled in and its caps in range, for a machine with that many cores and bytes of memory.
func (c PlacementConfig) Effective(cores int, memoryTotal uint64) PlacementConfig {
	if c.MaxSessions <= 0 {
		c.MaxSessions = max(cores, 1)
		if memoryTotal > 0 {
			c.MaxSessions = max(min(c.MaxSessions, int(memoryTotal/(DefaultPlacementSessionMemoryGB*(1<<30)))), 1)
		}
	}
	percent := func(v, def int) int {
		if v <= 0 {
			return def
		}
		return min(v, 100)
	}
	c.MaxCPUPercent = percent(c.MaxCPUPercent, DefaultPlacementMaxCPUPercent)
	c.MaxMemoryPercent = percent(c.MaxMemoryPercent, DefaultPlacementMaxMemoryPercent)
	if c.MinFreeDiskGB <= 0 {
		c.MinFreeDiskGB = DefaultPlacementMinFreeDiskGB
	}
	estimate := func(v, def float64) float64 {
		if v > 0 {
			return v
		}
		return def
	}
	// By default a session takes at most half of what the caps of a small machine leave to use, or an idle one would show no slot.
	c.SessionCores = estimate(c.SessionCores, min(DefaultPlacementSessionCores, float64(max(cores, 1))*float64(c.MaxCPUPercent)/100/2))
	memory := DefaultPlacementSessionMemoryGB
	if memoryTotal > 0 {
		memory = min(memory, float64(memoryTotal)/(1<<30)*float64(c.MaxMemoryPercent)/100/2)
	}
	c.SessionMemoryGB = estimate(c.SessionMemoryGB, memory)
	c.SessionDiskGB = estimate(c.SessionDiskGB, DefaultPlacementSessionDiskGB)
	return c
}

// ParseHostLabels reads labels written as key=value in a comma-separated list. An empty list gives nil.
func ParseHostLabels(list string) (labels map[string]string, err error) {
	for rest := list; rest != ""; {
		var item string
		if idx := strings.IndexByte(rest, ','); idx >= 0 {
			item, rest = rest[:idx], rest[idx+1:]
		} else {
			item, rest = rest, ""
		}
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		k, v, ok := strings.Cut(item, "=")
		if !ok {
			return nil, fmt.Errorf("label %q: write it as key=value", item)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if old, dup := labels[k]; dup && old != v {
			return nil, fmt.Errorf("label %q has two values, %q and %q", k, old, v)
		}
		if labels == nil {
			labels = make(map[string]string, strings.Count(list, ",")+1)
		}
		labels[k] = v
	}
	return labels, ValidateHostLabels(labels)
}

// FormatHostLabels writes labels in the form ParseHostLabels reads, in the order of their keys.
func FormatHostLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	total := len(labels) - 1
	for k, v := range labels {
		keys = append(keys, k)
		total += len(k) + 1 + len(v)
	}
	slices.Sort(keys)
	var b strings.Builder
	b.Grow(total)
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(labels[k])
	}
	return b.String()
}

// ParseHostTaints reads taints written as key or key=value in a comma-separated list. An empty list gives nil.
func ParseHostTaints(list string) (taints []string, err error) {
	for rest := list; rest != ""; {
		var item string
		if idx := strings.IndexByte(rest, ','); idx >= 0 {
			item, rest = rest[:idx], rest[idx+1:]
		} else {
			item, rest = rest, ""
		}
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !slices.Contains(taints, item) {
			taints = append(taints, item)
		}
	}
	return taints, ValidateHostTaints(taints)
}

// Reasons why a host takes no automatically placed work.
const (
	PlacementOff      = "off"      // PlacementConfig.Disabled
	PlacementDraining = "draining" // the daemon is about to be replaced
	PlacementSessions = "sessions"
	PlacementCPU      = "cpu"
	PlacementMemory   = "memory"
	PlacementDisk     = "disk"
	PlacementOffline  = "offline"
	PlacementOutdated = "outdated" // the daemon predates placement
	PlacementNoAnswer = "no_answer"
	PlacementNoAgents = "no_agents" // no provider is ready
	PlacementNoGit    = "no_git"    // without git the host can neither clone a project nor make a worktree
	// These depend on the work, so no host has them for all of it.
	PlacementNoProject  = "no_project"
	PlacementNoProvider = "no_provider"
	PlacementOtherBase  = "other_base"
	PlacementLabels     = "labels" // the host lacks a label the work needs
	PlacementTaint      = "taint"  // the work does not tolerate a taint of the host
)

// HostLoad is how busy a machine is, measured against its caps.
type HostLoad struct {
	Cores int `json:"cores"`
	// CPUPercent is the busy share of all cores, smoothed over some seconds. Only where that is unknown is it the one-minute load average per core, which may be above 100.
	CPUPercent *float64 `json:"cpuPercent"`
	// Load1 is the one-minute load average, nil where the system keeps none or the daemon does not tell.
	Load1         *float64 `json:"load1,omitempty"`
	MemoryPercent *float64 `json:"memoryPercent"`
	// DiskFree is the free space of the fullest volume with workspaces.
	DiskFree *uint64 `json:"diskFree"`
	// Running counts the sessions at work and Reserved the ones that are about to start.
	Running  int `json:"running"`
	Reserved int `json:"reserved"`
	// Workers counts the processes that hold session sessions, idle ones included.
	Workers int `json:"workers"`
	// Queued counts the messages and schedule runs that wait for their turn.
	Queued int `json:"queued"`
	// Caps are the caps in effect, with all labels and taints of the host.
	Caps PlacementConfig `json:"caps"`
	// Slots is how many more sessions fit into what the machine has left now of its caps, whatever uses the rest. Caps.MaxSessions is only its upper limit. It is 0 for a machine that does not accept work and nil from a daemon that predates it.
	Slots *int `json:"slots,omitempty"`
	// Score is the share of its caps that the machine uses, by the cap that is closest: 1 is full. More processes at work or waiting than there are cores raise it to their number per core. New work goes to the lowest score among the machines with a free slot.
	Score     float64 `json:"score"`
	Accepting bool    `json:"accepting"`
	// Reason says why the machine does not accept work.
	Reason      string    `json:"reason,omitempty"`
	CollectedAt time.Time `json:"collectedAt"`
}

// HasRoom reports whether a session fits now, as far as the machine tells.
func (l *HostLoad) HasRoom() bool { return l.Slots == nil || *l.Slots > 0 }

// LoadPerCore is the one-minute load average per core, 0 when it is not known.
func (l *HostLoad) LoadPerCore() float64 {
	if l.Load1 == nil || l.Cores <= 0 {
		return 0
	}
	return *l.Load1 / float64(l.Cores)
}

// HostReserveRequest describes the work a host is asked to keep room for.
type HostReserveRequest struct {
	// RemoteURL finds the host's own checkout of the project.
	RemoteURL string `json:"remoteUrl,omitempty"`
	// BaseBranch and BaseCommit are where the new worktree starts. A host whose worktree would start elsewhere refuses, so that work never starts without commits that were not pushed.
	BaseBranch string `json:"baseBranch,omitempty"`
	BaseCommit string `json:"baseCommit,omitempty"`
	// Provider is the provider the session needs, or empty.
	Provider string `json:"provider,omitempty"`
	HostRules
}

// HostReserveResponse is a reservation, or the reason why there is none.
type HostReserveResponse struct {
	ID string `json:"id,omitempty"`
	// ProjectID is the host's project for the requested remote.
	ProjectID string   `json:"projectId,omitempty"`
	Reason    string   `json:"reason,omitempty"`
	Load      HostLoad `json:"load"`
}

// PlacementRequest asks the daemon to choose the host of a new workspace. Only a new worktree of a project with an origin can leave the daemon's own host. A chosen host without the project clones it first, see PlacedWorktreeTimeout.
type PlacementRequest struct {
	// Provider is the provider the workspace is for, when the request has no InitialSession that names it.
	Provider string `json:"provider,omitempty"`
	HostRules
}

// PlacedHost is the connected host a workspace was created on.
type PlacedHost struct {
	ID       string `json:"id"`
	ServerID string `json:"serverId,omitempty"`
	Name     string `json:"name"`
}

// PlacementHost is a host new work can go to.
type PlacementHost struct {
	// ID is the connected host's ID, or empty for the daemon that answers.
	ID       string `json:"id"`
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	// Load is the last reading, nil before the first and for a host that is out of reach.
	Load *HostLoad `json:"load,omitempty"`
	// Reason says why the host gets no work now; empty means that it can.
	Reason string `json:"reason,omitempty"`
	// Next marks the host that gets the next work.
	Next bool `json:"next,omitempty"`
}

// PlacementStatus lists the hosts, the daemon that answers first.
type PlacementStatus struct {
	Hosts []PlacementHost `json:"hosts"`
	// Why says in one line why the next host is next, or why none is.
	Why string `json:"why,omitempty"`
	// Last is the last work this daemon placed, nil before the first since it started.
	Last *PlacementDecision `json:"last,omitempty"`
}

// PlacementDecision is where work was placed and why. The host that Next marks may have refused it, for example because it could not clone the project.
type PlacementDecision struct {
	At   time.Time `json:"at"`
	Host string    `json:"host"`
	// Why names the hosts that were passed over too, in one line.
	Why string `json:"why"`
}

// PlacementReasonText says in plain words why a host gets no work, with the numbers behind it as far as load has them. rules are those of the work, or none.
func PlacementReasonText(reason string, load *HostLoad, rules HostRules) string {
	var l HostLoad
	if load != nil {
		l = *load
	}
	caps := l.Caps
	_, detail := rules.Mismatch(caps.Labels, caps.Taints)
	switch reason {
	case PlacementLabels:
		return "lacks the label " + detail
	case PlacementTaint:
		return "has the taint " + detail + ", which the work does not tolerate"
	case PlacementOff:
		return "takes no automatic work (placement.disabled)"
	case PlacementDraining:
		return "its daemon is being replaced"
	case PlacementSessions:
		return fmt.Sprintf("runs %d sessions, its cap", caps.MaxSessions)
	case PlacementCPU:
		return overCap("CPU", l.CPUPercent, caps.MaxCPUPercent)
	case PlacementMemory:
		return overCap("memory", l.MemoryPercent, caps.MaxMemoryPercent)
	case PlacementDisk:
		if l.DiskFree == nil {
			return "too little disk space is free"
		}
		return fmt.Sprintf("%d GB of disk space is free, and %d GB must stay free", *l.DiskFree>>30, caps.MinFreeDiskGB)
	case PlacementOffline:
		return "offline"
	case PlacementOutdated:
		return "its daemon is too old; update it"
	case PlacementNoProject:
		return "does not have the project"
	case PlacementNoGit:
		return "git is not installed, so it cannot get a project"
	case PlacementNoProvider:
		return "the agent this work needs is not ready there; install it or sign in"
	case PlacementNoAgents:
		return "no agent is ready; install one or sign in"
	case PlacementOtherBase:
		return "the base branch is at another commit there, for example because commits were not pushed"
	}
	return "did not answer"
}

// overCap names a reading that reached its cap. The host stays closed until the reading is clearly below it, so it may be under the cap again.
func overCap(what string, used *float64, limit int) string {
	if used == nil {
		return fmt.Sprintf("%s reached its cap of %d%%", what, limit)
	}
	words := fmt.Sprintf("%s is %.0f%% used and its cap is %d%%", what, *used, limit)
	if *used < float64(limit) {
		words += ", which it reached a moment ago"
	}
	return words
}

// PlacementCapacity adds up what the hosts can do: the sessions that run, those that can start now, and the caps, which only an idle fleet would reach.
func PlacementCapacity(hosts []PlacementHost) (running, slots, limit int) {
	for _, h := range hosts {
		if h.Load == nil {
			continue
		}
		running += h.Load.Running + h.Load.Reserved
		limit += h.Load.Caps.MaxSessions
		if h.Reason == "" && h.Load.Slots != nil {
			slots += *h.Load.Slots
		}
	}
	return running, slots, limit
}
