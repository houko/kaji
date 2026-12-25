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
	for i := range s.cached {
		snap := s.cached[i]
		if snap.Provider != obs.Provider || !hasQuota(snap) {
			continue
		}
		next, ok := mergeObservation(snap, obs)
		if !ok {
			return protocol.UsageSnapshot{}, false
		}
		next.FetchedAt = time.Now().UTC()
		s.cached[i] = next
		return next, true
	}
	return protocol.UsageSnapshot{}, false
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

func mergeObservation(snap protocol.UsageSnapshot, obs Observation) (protocol.UsageSnapshot, bool) {
	matched := false
	metrics := append([]protocol.UsageMetric(nil), snap.Metrics...)
	for i, m := range metrics {
		if m.ID == "" {
			continue
		}
		for _, w := range obs.Windows {
			if w.ID != m.ID {
				continue
			}
			matched = true
			m.UsedPercent = w.UsedPercent
			if w.ResetAt != "" {
				m.ResetAt = w.ResetAt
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
	for _, b := range obs.Balances {
		replaced := false
		for i, m := range metrics {
			if m.ID != "" && m.ID == b.ID {
				metrics[i] = b
				replaced = true
				break
			}
		}
		if !replaced {
			metrics = append(metrics, b)
		}
		matched = true
	}
	planChanged := obs.Plan != "" && obs.Plan != snap.Plan
	if !matched && !planChanged {
		return snap, false
	}
	if obs.Plan != "" {
		snap.Plan = obs.Plan
	}
	snap.Metrics = metrics
	return snap, true
}
