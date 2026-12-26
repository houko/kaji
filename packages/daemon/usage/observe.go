//go:build !js

package usage

import (
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Observation is account usage a running session reported in its own stream (Claude rate_limit_event, Codex account/rateLimits/updated). It carries data only and never triggers a fetch, so a session's work never spends the vendor's usage endpoint rate limit.
type Observation struct {
	// Provider is the usage snapshot id the observation belongs to ("claude", "codex").
	Provider string
	// Windows update matching windows by ID; windows the observation does not name keep their polled values.
	Windows []protocol.UsageMetric
	// Balances replace the balance with the same ID or are appended.
	Balances []protocol.UsageMetric
	// Plan replaces the snapshot plan when non-empty.
	Plan string
}

// Observe merges an observation into the cached snapshot of its provider and returns the updated snapshot. It changes nothing (ok=false) when no snapshot with a quota is cached or nothing in the observation matched, mirroring mergeObservedReport in Paseo's usage-source runtime. The cache keeps its fetch time so the next TTL refresh still polls windows the observation cannot report.
func (s *Service) Observe(obs Observation) (protocol.UsageSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.findCachedIndexLocked(obs.Provider)
	if idx < 0 {
		return protocol.UsageSnapshot{}, false
	}
	snap := s.cached[idx]
	if !hasQuota(snap) {
		return protocol.UsageSnapshot{}, false
	}
	next, ok, resetChanged := mergeObservation(snap, obs)
	if !ok {
		return protocol.UsageSnapshot{}, false
	}
	next.FetchedAt = time.Now().UTC()
	s.cached[idx] = next
	if resetChanged {
		s.updateResetMetaOnObserveLocked(snap.Metrics, next.Metrics)
	}
	return next, true
}

// updateResetMetaOnObserveLocked keeps cached earliest-reset metadata coherent after Observe
// without forcing the next Snapshot() to upgrade to an exclusive lock and rescan all providers.
func (s *Service) updateResetMetaOnObserveLocked(prevMetrics, nextMetrics []protocol.UsageMetric) {
	if !s.resetMetaValid {
		return
	}
	if s.hasNextReset {
		// Invalidate only if a metric whose ResetAt changed (or was replaced) held the cached minimum.
		for i := range prevMetrics {
			ra := prevMetrics[i].ResetAt
			if ra == "" {
				continue
			}
			if i < len(nextMetrics) && nextMetrics[i].ID == prevMetrics[i].ID && nextMetrics[i].ResetAt == ra {
				continue
			}
			if sec, ok := parseRFC3339UTCSecond(ra); ok {
				if sec == s.nextResetUTCSec {
					s.resetMetaValid = false
					return
				}
			} else {
				s.resetMetaValid = false
				return
			}
		}
	}
	cachedSec := s.cachedAt.Unix()
	for i := range nextMetrics {
		ra := nextMetrics[i].ResetAt
		if ra == "" {
			continue
		}
		if i < len(prevMetrics) && prevMetrics[i].ID == nextMetrics[i].ID && prevMetrics[i].ResetAt == ra {
			continue
		}
		if sec, ok := parseRFC3339UTCSecond(ra); ok {
			if sec > cachedSec && (!s.hasNextReset || sec < s.nextResetUTCSec) {
				s.hasNextReset = true
				s.nextResetUTCSec = sec
				s.nextResetAt = time.Unix(sec, 0).UTC()
				if !s.nextResetIsUTC {
					s.nextResetIsUTC = true
				}
			}
			continue
		}
		if at, err := time.Parse(time.RFC3339, ra); err == nil {
			if at.After(s.cachedAt) && (!s.hasNextReset || at.Before(s.nextResetAt)) {
				s.hasNextReset = true
				s.nextResetAt = at
				s.nextResetUTCSec = at.Unix()
				s.nextResetIsUTC = false
			}
		}
	}
}

func (s *Service) findCachedIndexLocked(provider string) int {
	if s.cachedIdx != nil {
		if idx, ok := s.cachedIdx[provider]; ok && idx < len(s.cached) && s.cached[idx].Provider == provider {
			return idx
		}
	}
	for i := range s.cached {
		if s.cached[i].Provider == provider {
			if s.cachedIdx == nil {
				s.cachedIdx = make(map[string]int, len(s.cached))
			}
			s.cachedIdx[provider] = i
			return i
		}
	}
	return -1
}

// hasQuota reports whether a snapshot says what the account has used: a successful reading, or windows kept from one after a later reading failed.
func hasQuota(snap protocol.UsageSnapshot) bool {
	return snap.Status == "ok" || snap.Status == "error" && slices.ContainsFunc(snap.Metrics, func(m protocol.UsageMetric) bool { return m.ID != "" && m.Unit == "" })
}

// Windows returns the usage windows last read for the provider, nil when none are cached.
func (s *Service) Windows(provider string) []protocol.UsageMetric {
	snap, ok := s.cachedSnapshot(provider)
	if !ok || !hasQuota(snap) {
		return nil
	}
	return snap.Metrics
}

func mergeObservation(snap protocol.UsageSnapshot, obs Observation) (protocol.UsageSnapshot, bool, bool) {
	matched := false
	resetChanged := false
	var metrics []protocol.UsageMetric
	ensureCloned := func() {
		if metrics == nil {
			metrics = make([]protocol.UsageMetric, len(snap.Metrics), len(snap.Metrics)+len(obs.Balances))
			copy(metrics, snap.Metrics)
		}
	}
	if len(obs.Windows) > 0 {
		for i := range snap.Metrics {
			id := snap.Metrics[i].ID
			if id == "" {
				continue
			}
			for j := range obs.Windows {
				w := &obs.Windows[j]
				if w.ID != id {
					continue
				}
				ensureCloned()
				matched = true
				m := metrics[i]
				m.UsedPercent = w.UsedPercent
				if w.ResetAt != "" && w.ResetAt != m.ResetAt {
					m.ResetAt = w.ResetAt
					resetChanged = true
				}
				if m.DurationSeconds == 0 && w.DurationSeconds > 0 {
					m.DurationSeconds = w.DurationSeconds
				}
				metrics[i] = m
				// The snapshot headline mirrors its first window.
				if i == 0 {
					snap.UsedPercent = m.UsedPercent
					snap.ResetAt = m.ResetAt
				}
				break
			}
		}
	}
	for _, b := range obs.Balances {
		ensureCloned()
		replaced := false
		for i := range metrics {
			if metrics[i].ID != "" && metrics[i].ID == b.ID {
				if metrics[i].ResetAt != b.ResetAt {
					resetChanged = true
				}
				metrics[i] = b
				replaced = true
				break
			}
		}
		if !replaced {
			if b.ResetAt != "" {
				resetChanged = true
			}
			metrics = append(metrics, b)
		}
		matched = true
	}
	planChanged := obs.Plan != "" && obs.Plan != snap.Plan
	if !matched && !planChanged {
		return snap, false, false
	}
	if obs.Plan != "" {
		snap.Plan = obs.Plan
	}
	if metrics != nil {
		snap.Metrics = metrics
	}
	return snap, true, resetChanged
}
