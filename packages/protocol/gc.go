package protocol

import (
	"errors"
	"fmt"
	"time"
)

// Garbage collection: the daemon removes what Kaji left on the disk and nothing needs any more, on a schedule, when the disk runs low, and on request.
const (
	// MsgGCRunReq collects now, or with DryRun only says what would go.
	MsgGCRunReq  = "gc.run.request"
	MsgGCRunResp = "gc.run.response"
)

const (
	DefaultGCIntervalHours = 6
	// DefaultGCLowDiskGB is above DefaultPlacementMinFreeDiskGB, so that space is freed before automatic placement passes the host over.
	DefaultGCLowDiskGB            = 15
	DefaultGCArchivedWorktreeDays = 7
	DefaultGCBuildCacheMaxGB      = 20
	DefaultGCTempHours            = 24
)

// GCConfig is the gc section of config.yaml. A daemon starts from DefaultGCConfig, so 0 is a value of its own: it switches a part off.
type GCConfig struct {
	// Auto collects by itself. Without it only `kaji gc` does.
	Auto bool `yaml:"auto"`
	// IntervalHours is the time between two scheduled collections.
	IntervalHours int `yaml:"interval_hours"`
	// LowDiskGB collects at once when a disk that Kaji uses has less free space than this; 0 never does.
	LowDiskGB int `yaml:"low_disk_gb"`
	// ArchivedWorktreeDays is how long the worktree of an archived workspace stays after the last activity there; 0 keeps all.
	ArchivedWorktreeDays int `yaml:"archived_worktree_days"`
	// BuildCacheMaxGB is the size each build and test cache is cut down to; 0 leaves them alone, also when the disk is low.
	BuildCacheMaxGB float64 `yaml:"build_cache_max_gb"`
	// TempHours is the age from which temporary files left by Kaji and by Go builds go; 0 keeps them.
	TempHours int `yaml:"temp_hours"`
}

// DefaultGCConfig returns the settings of a daemon that was not configured.
func DefaultGCConfig() GCConfig {
	return GCConfig{
		Auto:                 true,
		IntervalHours:        DefaultGCIntervalHours,
		LowDiskGB:            DefaultGCLowDiskGB,
		ArchivedWorktreeDays: DefaultGCArchivedWorktreeDays,
		BuildCacheMaxGB:      DefaultGCBuildCacheMaxGB,
		TempHours:            DefaultGCTempHours,
	}
}

// Validate rejects values the daemon cannot run with.
func (c GCConfig) Validate() error {
	switch {
	case c.IntervalHours < 1 || c.IntervalHours > 24*30:
		return fmt.Errorf("gc.interval_hours must be between 1 and %d, got %d; set gc.auto to false to switch the schedule off", 24*30, c.IntervalHours)
	case c.LowDiskGB < 0:
		return errors.New("gc.low_disk_gb must not be negative")
	case c.ArchivedWorktreeDays < 0 || c.ArchivedWorktreeDays > MaxWorkspaceCleanupDays:
		return fmt.Errorf("gc.archived_worktree_days must be between 0 and %d, got %d", MaxWorkspaceCleanupDays, c.ArchivedWorktreeDays)
	case !(c.BuildCacheMaxGB >= 0 && c.BuildCacheMaxGB <= 1<<20):
		return errors.New("gc.build_cache_max_gb must be 0 or a positive size")
	case c.TempHours < 0 || c.TempHours > 24*365:
		return fmt.Errorf("gc.temp_hours must be between 0 and %d, got %d", 24*365, c.TempHours)
	}
	return nil
}

// GCKind is a kind of thing that is collected.
type GCKind string

const (
	GCDaemonBuild GCKind = "daemon_build" // an installed daemon version
	GCDownload    GCKind = "download"     // a downloaded one
	GCWorktree    GCKind = "worktree"     // the worktree of a merged pull request or an archived workspace
	GCBuildCache  GCKind = "build_cache"  // the entries of a build or test cache that were not used for the longest time
	GCTemp        GCKind = "temp"         // temporary files of something that ended without removing them
)

// GCKinds lists every kind in the order it is shown.
var GCKinds = []GCKind{GCDaemonBuild, GCDownload, GCWorktree, GCBuildCache, GCTemp}

// What started a collection.
const (
	GCTriggerScheduled = "scheduled"
	GCTriggerLowDisk   = "low_disk"
	GCTriggerManual    = "manual"
)

// GCItem is one thing that went, or would go.
type GCItem struct {
	Kind  GCKind `json:"kind"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	// Files counts the entries of a build cache that go, and TotalBytes is what the cache held before.
	Files      int   `json:"files,omitempty"`
	TotalBytes int64 `json:"totalBytes,omitempty"`
	// ShortBytes is how much more of a build cache was to go, but was used too recently.
	ShortBytes int64 `json:"shortBytes,omitempty"`
	// WorkspaceID and Title are set for a worktree.
	WorkspaceID string `json:"workspaceId,omitempty"`
	Title       string `json:"title,omitempty"`
}

// GCKept is the worktree of an archived workspace or of a merged pull request that stays.
type GCKept struct {
	Path        string                    `json:"path"`
	WorkspaceID string                    `json:"workspaceId"`
	Title       string                    `json:"title,omitempty"`
	Keep        WorkspaceCleanupKeepCause `json:"keep"`
	DaysLeft    int                       `json:"daysLeft,omitempty"`
	// PullRequest is the URL of the merged pull request, empty when the workspace was only archived.
	PullRequest string `json:"pullRequest,omitempty"`
	// Error is set instead of Keep when the worktree could not be removed.
	Error string `json:"error,omitempty"`
}

// Why says in plain words why the worktree stays.
func (k GCKept) Why() string {
	if k.Error != "" {
		return k.Error
	}
	return k.Keep.Text()
}

// GCRunRequest starts a collection.
type GCRunRequest struct {
	DryRun bool `json:"dryRun,omitempty"`
}

// GCReport says what a collection removed, or with DryRun would remove.
type GCReport struct {
	Trigger    string    `json:"trigger"`
	DryRun     bool      `json:"dryRun,omitempty"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
	// FreedBytes sums the sizes of the items. DiskFree tells what the disk of the Kaji home made of it, which can be less: snapshots and clones keep space in use.
	FreedBytes     int64    `json:"freedBytes"`
	DiskFreeBefore uint64   `json:"diskFreeBefore"`
	DiskFree       uint64   `json:"diskFree"`
	Items          []GCItem `json:"items"`
	Kept           []GCKept `json:"kept,omitempty"`
	// Errors are what could not be collected; the rest was.
	Errors []string `json:"errors,omitempty"`
}

// Summary returns the report without its lists.
func (r GCReport) Summary() GCSummary {
	s := GCSummary{Trigger: r.Trigger, At: r.FinishedAt, FreedBytes: r.FreedBytes, DiskFree: r.DiskFree, Freed: map[GCKind]int64{}}
	for _, it := range r.Items {
		s.Freed[it.Kind] += it.Bytes
	}
	return s
}

// GCSummary is a collection as the daemon status, the control center and the host.gc event report it.
type GCSummary struct {
	Trigger    string    `json:"trigger"`
	At         time.Time `json:"at"`
	FreedBytes int64     `json:"freedBytes"`
	// Freed splits FreedBytes by kind.
	Freed    map[GCKind]int64 `json:"freed"`
	DiskFree uint64           `json:"diskFree"`
}

// GCStatus is the state of garbage collection in the daemon status.
type GCStatus struct {
	Auto    bool `json:"auto"`
	Running bool `json:"running,omitempty"`
	// LastRunAt is when the last collection ended, whether or not it found anything; Errors is what went wrong in it.
	LastRunAt *time.Time `json:"lastRunAt,omitempty"`
	Errors    []string   `json:"errors,omitempty"`
	NextRunAt *time.Time `json:"nextRunAt,omitempty"`
	// LastFreed is the last collection that freed space.
	LastFreed       *GCSummary `json:"lastFreed,omitempty"`
	TotalFreedBytes int64      `json:"totalFreedBytes"`
	// MergedKept are the worktrees of merged pull requests that are still there.
	MergedKept []GCKept `json:"mergedKept,omitempty"`
}
