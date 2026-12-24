package state

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// usageResetGrace is how long after a window's reset it is read again, so the reading does not race the provider's own rollover.
	usageResetGrace = 30 * time.Second
	// usageReturnAge is how old the last reading must be for coming back to the app to ask for a new one.
	usageReturnAge = 5 * time.Minute
)

// UsagePin is a window the user pinned to the sidebar usage summary. It matches the window with that ID in the provider's snapshot.
type UsagePin struct {
	Provider string `json:"provider"`
	WindowID string `json:"windowId"`
}

// UsagePaceKind classifies how a quota window is being spent relative to its length.
type UsagePaceKind int

const (
	// UsagePaceUnknown means there is not enough to forecast: no reading time, a passed reset, or too little of the window elapsed.
	UsagePaceUnknown UsagePaceKind = iota
	// UsagePaceReached means the window is fully used.
	UsagePaceReached
	// UsagePaceRunsOut means the average pace so far would use the window up before it resets, at UsagePace.At.
	UsagePaceRunsOut
	// UsagePaceOnTrack means the projected use at reset stays below 90%.
	UsagePaceOnTrack
	// UsagePaceTight means the projected use at reset is between 90% and 100%.
	UsagePaceTight
)

// UsagePace is the forecast for one window.
type UsagePace struct {
	Kind UsagePaceKind
	At   time.Time
}

// ComputeUsagePace estimates when a window runs out from its average pace as of the reading at observedAt; now only expires the estimate. Ported from Paseo app usage/pace.ts.
func ComputeUsagePace(m protocol.UsageMetric, observedAt, now time.Time) UsagePace {
	if observedAt.IsZero() {
		return UsagePace{}
	}
	reset, resetErr := time.Parse(time.RFC3339, m.ResetAt)
	if resetErr == nil && !reset.After(now) {
		return UsagePace{}
	}
	used := m.UsedPercent
	if used >= 100 {
		return UsagePace{Kind: UsagePaceReached}
	}
	if resetErr != nil || m.DurationSeconds <= 0 || used < 0 || math.IsNaN(used) {
		return UsagePace{}
	}
	duration := time.Duration(m.DurationSeconds) * time.Second
	elapsed := observedAt.Sub(reset.Add(-duration))
	// Wait for an initial sample without holding back multi-day forecasts for several hours.
	minimumElapsed := max(time.Minute, min(duration/100, time.Hour))
	if !observedAt.Before(reset) || elapsed < minimumElapsed {
		return UsagePace{}
	}
	projected := used / elapsed.Seconds() * duration.Seconds()
	if projected > 100 {
		runsOut := observedAt.Add(time.Duration((100 - used) / used * float64(elapsed)))
		return UsagePace{Kind: UsagePaceRunsOut, At: runsOut}
	}
	if projected >= 90 {
		return UsagePace{Kind: UsagePaceTight}
	}
	return UsagePace{Kind: UsagePaceOnTrack}
}

// UsageTone is the severity a usage window renders with.
type UsageTone int

const (
	UsageToneDefault UsageTone = iota
	UsageToneWarning
	UsageToneDanger
)

// UsageWindowTone derives a window's tone from its used share, raised by a runs-out or tight forecast. Thresholds match Paseo usage/tone.ts.
func UsageWindowTone(m protocol.UsageMetric, pace UsagePace) UsageTone {
	switch pace.Kind {
	case UsagePaceReached, UsagePaceRunsOut:
		return UsageToneDanger
	case UsagePaceTight:
		return UsageToneWarning
	}
	if m.UsedPercent > 90 {
		return UsageToneDanger
	}
	if m.UsedPercent >= 70 {
		return UsageToneWarning
	}
	return UsageToneDefault
}

// IsUsageWindow reports whether a metric is a quota window with a percentage, which can be pinned and forecast, rather than a counter or balance.
func IsUsageWindow(m protocol.UsageMetric) bool {
	return m.ID != "" && m.Unit == "" && (m.UsedPercent > 0 || m.ResetAt != "" || m.DurationSeconds > 0)
}

// UsageWindowReset reports whether a window has reset since it was read, so its used share is over.
func UsageWindowReset(m protocol.UsageMetric, now time.Time) bool {
	reset, err := time.Parse(time.RFC3339, m.ResetAt)
	return err == nil && !reset.After(now)
}

// UsageKept reports whether a snapshot shows an earlier reading because a later one failed.
func UsageKept(snap protocol.UsageSnapshot) bool {
	return snap.Status == "error" && slices.ContainsFunc(snap.Metrics, func(m protocol.UsageMetric) bool { return m.ResetAt != "" })
}

// KeepUsageFresh reads usage again while cx is on screen, in the two cases where what it shows went out of date by itself: a pinned window has reset, or the user comes back to the app and the last reading is old. now is the clock that wakes it. Reading asks every usage source, so nothing else asks on a schedule, and nothing does while the app is in the background.
func (s *AppState) KeepUsageFresh(cx *core.Scope, now *core.Signal[time.Time]) {
	away, returned := false, false
	cx.Effect(func() {
		now.Get()
		connected := s.ConnStatus.Get() == "connected"
		if cx.Env().Lifecycle() == core.LifecycleBackground {
			away = true
			return
		}
		returned = returned || away
		away = false
		if !connected {
			return
		}
		cx.Untrack(func() {
			if s.usageOutOfDate(cx.Now(), returned) && !s.UsageRefreshing() {
				s.RefreshUsage(false)
			}
		})
		returned = false
	})
}

func (s *AppState) usageOutOfDate(now time.Time, returned bool) bool {
	if returned && now.Sub(s.usageReadAt) > usageReturnAge {
		return true
	}
	for _, w := range s.PinnedUsage() {
		reset, err := time.Parse(time.RFC3339, w.Metric.ResetAt)
		if err != nil {
			continue
		}
		if due := reset.Add(usageResetGrace); !now.Before(due) && s.usageReadAt.Before(due) {
			return true
		}
	}
	return false
}

// EffectiveUsagePins returns the user's pins, or every summary window of a snapshot with a quota while the user has not chosen any. Reactive on UsagePinsPref and UsageSnapshots.
func (s *AppState) EffectiveUsagePins() []UsagePin {
	if pins := s.UsagePinsPref.Get(); pins != nil {
		return pins
	}
	return defaultUsagePins(s.UsageSnapshots.Get())
}

func defaultUsagePins(snaps []protocol.UsageSnapshot) []UsagePin {
	var pins []UsagePin
	for _, snap := range snaps {
		if snap.Status == "unavailable" {
			continue
		}
		for _, m := range snap.Metrics {
			if m.Summary && IsUsageWindow(m) {
				pins = append(pins, UsagePin{Provider: snap.Provider, WindowID: m.ID})
			}
		}
	}
	return pins
}

// IsUsagePinned reports whether the provider's window is in the sidebar summary.
func (s *AppState) IsUsagePinned(provider, windowID string) bool {
	for _, p := range s.EffectiveUsagePins() {
		if p.Provider == provider && p.WindowID == windowID {
			return true
		}
	}
	return false
}

// ToggleUsagePin adds or removes a window from the sidebar summary. The first toggle turns the default selection into an explicit one so the rest stay as they were.
func (s *AppState) ToggleUsagePin(provider, windowID string) {
	err := s.UsagePinsPref.Update(func(current []UsagePin) []UsagePin {
		if current == nil {
			current = defaultUsagePins(s.UsageSnapshots.GetUntracked())
		}
		next := make([]UsagePin, 0, len(current)+1)
		removed := false
		for _, p := range current {
			if p.Provider == provider && p.WindowID == windowID {
				removed = true
				continue
			}
			next = append(next, p)
		}
		if !removed {
			next = append(next, UsagePin{Provider: provider, WindowID: windowID})
		}
		return next
	})
	if err != nil {
		s.NotifyError(err.Error())
	}
}

// PinnedUsageWindow is one pinned window with data, as the sidebar summary shows it.
type PinnedUsageWindow struct {
	Key           string
	Provider      string
	ProviderLabel string
	Label         string
	ShortLabel    string
	Metric        protocol.UsageMetric
	// Snapshot is what the window was read with, which says when that was and what went wrong since.
	Snapshot protocol.UsageSnapshot
}

// PinnedUsage lists pinned windows that have data, in snapshot order then metric order. Reactive.
func (s *AppState) PinnedUsage() []PinnedUsageWindow {
	pins := s.EffectiveUsagePins()
	var out []PinnedUsageWindow
	for _, snap := range s.UsageSnapshots.Get() {
		if snap.Status == "unavailable" {
			continue
		}
		for _, m := range snap.Metrics {
			if !IsUsageWindow(m) || !containsPin(pins, snap.Provider, m.ID) {
				continue
			}
			short := m.ShortLabel
			if short == "" {
				short = m.Label
			}
			out = append(out, PinnedUsageWindow{
				Key:           snap.Provider + "/" + m.ID,
				Provider:      snap.Provider,
				ProviderLabel: snap.Label,
				Label:         snap.Label + " " + m.Label,
				ShortLabel:    short,
				Metric:        m,
				Snapshot:      snap,
			})
		}
	}
	return out
}

func containsPin(pins []UsagePin, provider, windowID string) bool {
	for _, p := range pins {
		if p.Provider == provider && p.WindowID == windowID {
			return true
		}
	}
	return false
}

// UpsertUsageSnapshot replaces the snapshot of the same provider, or appends it, after a live usage push.
func (s *AppState) UpsertUsageSnapshot(snap protocol.UsageSnapshot) {
	cur := s.UsageSnapshots.GetUntracked()
	next := make([]protocol.UsageSnapshot, 0, len(cur)+1)
	found := false
	for _, u := range cur {
		if u.Provider == snap.Provider {
			next = append(next, snap)
			found = true
			continue
		}
		next = append(next, u)
	}
	if !found {
		next = append(next, snap)
	}
	s.UsageSnapshots.Set(next)
}

// UsageSnapshotFor returns the snapshot of a provider, if the usage sources report one. Reactive.
func (s *AppState) UsageSnapshotFor(provider string) (protocol.UsageSnapshot, bool) {
	for _, u := range s.UsageSnapshots.Get() {
		if u.Provider == provider {
			return u, true
		}
	}
	return protocol.UsageSnapshot{}, false
}
