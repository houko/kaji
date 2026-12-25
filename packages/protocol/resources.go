package protocol

import (
	"encoding/json"
	"strings"
	"time"
)

// Host status and resource pressure: a read-only per-machine status queried when hosts are listed (Cindy device-link machineStatus.ts), the memory and CPU each session, terminal and script process tree uses (Orca resource manager), and the host pressure notice pushed when memory, disk or CPU runs short (T3 Code resourceTelemetry).
const (
	MsgMachineStatusReq      = "machine.status.request"
	MsgMachineStatusResp     = "machine.status.response"
	MsgResourcesSnapshotReq  = "resources.snapshot.request"
	MsgResourcesSnapshotResp = "resources.snapshot.response"
	MsgResourcesEndReq       = "resources.end.request"
	MsgResourcesEndResp      = "resources.end.response"
	MsgHostPressureEvent     = "host.pressure"
)

// MachineStatus reports facts about the daemon's machine; the client or session decides how to use them. A nil field is unknown on this platform or could not be read; it is never faked.
type MachineStatus struct {
	Cores int `json:"cores"`
	// CPUBusyPercent is the share of all cores busy since the host's previous reading, a window of a quarter second to about a minute.
	CPUBusyPercent *float64 `json:"cpuBusyPercent"`
	// Load1 is the one-minute load average; nil on Windows.
	Load1 *float64 `json:"load1"`
	// MemoryTotal and MemoryAvailable are bytes; available includes reclaimable cache.
	MemoryTotal     *uint64      `json:"memoryTotal"`
	MemoryAvailable *uint64      `json:"memoryAvailable"`
	Disks           []DiskStatus `json:"disks,omitempty"`
	OnBattery       *bool        `json:"onBattery"`
	// IdleSeconds is the time since the last keyboard or mouse input, which tells whether someone is using the machine.
	IdleSeconds     *int64    `json:"idleSeconds"`
	RunningSessions int       `json:"runningSessions"`
	CollectedAt     time.Time `json:"collectedAt"`
}

// Disk roles: the volume holding the user's home directory and any other volume holding workspaces.
const (
	DiskRoleHome       = "home"
	DiskRoleWorkspaces = "workspaces"
)

// DiskStatus is the free (available to the daemon's user) and total bytes of one volume.
type DiskStatus struct {
	Role  string `json:"role"`
	Path  string `json:"path"`
	Free  uint64 `json:"free"`
	Total uint64 `json:"total"`
}

// LowestDiskFree returns the disk with the least free space, if any was read.
func (m MachineStatus) LowestDiskFree() (DiskStatus, bool) {
	var out DiskStatus
	found := false
	for _, d := range m.Disks {
		if d.Total == 0 {
			continue
		}
		if !found || d.Free < out.Free {
			out, found = d, true
		}
	}
	return out, found
}

// ParseMachineStatus decodes a machine.status response one field at a time, so a field of an unexpected type becomes nil instead of failing the whole status and fields a newer peer adds are ignored.
func ParseMachineStatus(raw json.RawMessage) (MachineStatus, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return MachineStatus{}, err
	}
	var out MachineStatus
	decode := func(key string, dst any) {
		if v, ok := fields[key]; ok {
			_ = json.Unmarshal(v, dst)
		}
	}
	decode("cores", &out.Cores)
	decode("cpuBusyPercent", &out.CPUBusyPercent)
	decode("load1", &out.Load1)
	decode("memoryTotal", &out.MemoryTotal)
	decode("memoryAvailable", &out.MemoryAvailable)
	decode("onBattery", &out.OnBattery)
	decode("idleSeconds", &out.IdleSeconds)
	decode("runningSessions", &out.RunningSessions)
	decode("collectedAt", &out.CollectedAt)
	if v, ok := fields["disks"]; ok {
		var disks []json.RawMessage
		if json.Unmarshal(v, &disks) == nil {
			for _, d := range disks {
				var ds DiskStatus
				if json.Unmarshal(d, &ds) == nil {
					out.Disks = append(out.Disks, ds)
				}
			}
		}
	}
	return out, nil
}

// IsUnsupportedRPCError reports whether err is a daemon's answer to a request type it does not know, which means the peer runs an older Kaji that needs an update.
func IsUnsupportedRPCError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "unsupported RPC")
}

// Resource owner kinds: what started a process tree.
const (
	ResourceKindSession  = "session"
	ResourceKindTerminal = "terminal"
	ResourceKindScript   = "script"
)

// ResourceUsage is the memory and CPU of one process tree Kaji started for a session, terminal or script.
type ResourceUsage struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	// PID is the root process of the tree; resources.end only stops the owner while it still has this root.
	PID       int `json:"pid"`
	Processes int `json:"processes"`
	// MemoryBytes is the resident memory of every process in the tree.
	MemoryBytes uint64 `json:"memoryBytes"`
	// CPUPercent is the CPU the tree used since the previous sample, in percent of one core.
	CPUPercent float64 `json:"cpuPercent"`
}

// ResourcesSnapshot is returned by resources.snapshot.
type ResourcesSnapshot struct {
	Machine     MachineStatus   `json:"machine"`
	Usage       []ResourceUsage `json:"usage"`
	Pressure    *HostPressure   `json:"pressure,omitempty"`
	CollectedAt time.Time       `json:"collectedAt"`
}

// Host pressure kinds, in the order a single notice prefers them when several apply.
const (
	PressureDisk   = "disk"
	PressureMemory = "memory"
	PressureCPU    = "cpu"
)

// Host pressure severities.
const (
	PressureWarning = "warning"
	PressureSevere  = "severe"
)

// HostPressure is the one problem the host pressure notice shows. Since starts the episode: a new episode or a different kind re-shows a dismissed notice.
type HostPressure struct {
	Kind        string     `json:"kind"`
	Severity    string     `json:"severity"`
	Since       time.Time  `json:"since"`
	SevereSince *time.Time `json:"severeSince,omitempty"`
	// Heaviest lists the process trees using the most of the scarce resource, heaviest first; empty for disk, which is not attributed.
	Heaviest []ResourceUsage `json:"heaviest,omitempty"`
}

// HostPressureEvent is pushed as host.pressure whenever a sample finds pressure, and once more with a nil Pressure when it clears.
type HostPressureEvent struct {
	Pressure *HostPressure `json:"pressure"`
}

// ResourcesEndRequest stops one resource owner through its own kill path (session stop, terminal kill, script stop). Kind, ID and WorkspaceID name the owner as the snapshot listed it, and PID must still be its root process.
type ResourcesEndRequest struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	PID         int    `json:"pid"`
}
