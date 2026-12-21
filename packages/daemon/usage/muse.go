//go:build !js

package usage

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/msp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MuseObservation converts a usage/read result into the Muse snapshot's windows and plan: the current window named by its length, and the weekly window. Ported from Paseo plugins/muse-provider/server/usage.ts.
func MuseObservation(u msp.Usage) (Observation, bool) {
	if u.Usage == nil {
		return Observation{}, false
	}
	durationSeconds := int64(math.Round(u.Usage.Window.WindowDurationMins * 60))
	name := ReportedWindow(durationSeconds, WindowName{ID: "window", Label: "Current window"}, "", "")
	return Observation{
		Provider: "muse",
		Plan:     u.Usage.Tier,
		Windows: []protocol.UsageMetric{
			{
				ID:              name.ID,
				Label:           name.Label,
				ShortLabel:      name.ShortLabel,
				UsedPercent:     u.Usage.Window.UsedPercent,
				ResetAt:         msToISO(u.Usage.Window.ResetsAtMs),
				DurationSeconds: durationSeconds,
				Summary:         true,
			},
			{
				ID:              "weekly",
				Label:           "Weekly",
				ShortLabel:      "wk",
				UsedPercent:     u.Usage.Weekly.UsedPercent,
				ResetAt:         msToISO(u.Usage.Weekly.ResetsAtMs),
				DurationSeconds: 7 * 86400,
				Summary:         true,
			},
		},
	}, true
}

func msToISO(ms float64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(int64(ms)).UTC().Format(time.RFC3339)
}

// probeMuse starts a short-lived `muse serve` host and reads the account's usage windows.
func (s *Service) probeMuse(ctx context.Context, agg localAgg) protocol.UsageSnapshot {
	snap := baseSnap("muse", "Muse Code", agg)
	bin, err := exec.LookPath(s.binary("muse"))
	if err != nil {
		return fallbackLocal(snap, agg, protocol.UsageErrorNotInstalled, "Muse Code is not installed")
	}
	conn, err := msp.Start(msp.Options{Binary: bin, Timeout: 3 * time.Second})
	if err != nil {
		snap.Status = "error"
		snap.Error = err.Error()
		return snap
	}
	defer func() { _ = conn.Close() }()
	go func() {
		for range conn.Notifications() {
		}
	}()
	if _, err := conn.Initialize(ctx, 10*time.Second); err != nil {
		snap.Status = "error"
		snap.Error = err.Error()
		return snap
	}
	var u msp.Usage
	if err := conn.Request(ctx, "usage/read", map[string]any{}, &u); err != nil {
		snap.Status = "error"
		snap.Error = err.Error()
		return snap
	}
	obs, ok := MuseObservation(u)
	if !ok {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoQuota, "No usage quota reported")
	}
	snap.Status = "ok"
	snap.Plan = obs.Plan
	snap.Metrics = obs.Windows
	snap.UsedPercent = obs.Windows[0].UsedPercent
	snap.ResetAt = obs.Windows[0].ResetAt
	return snap
}

// antigravityUsage is the JSON `agy -p /usage --output-format json` prints.
type antigravityUsage struct {
	Status   string `json:"status"`
	Error    string `json:"error"`
	Response string `json:"response"`
	Command  *struct {
		Name string `json:"name"`
		Data struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string   `json:"id"`
					Name              string   `json:"name"`
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         *string  `json:"reset_time"`
					Disabled          bool     `json:"disabled"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

var (
	apiKeySignIn         = regexp.MustCompile(`(?i)GEMINI_API_KEY|api[ _-]?key`)
	antigravityRemaining = regexp.MustCompile(`(?i)(?:\s+Limit)?\s+Remaining$`)
	antigravityModels    = regexp.MustCompile(`(?i)(?:^|\s+)models$`)
)

// errAntigravityAPIKey marks an agy signed in with an API key, which has no subscription quota.
var errAntigravityAPIKey = errors.New("Antigravity reports quota only for Google sign-in. API key billing has no subscription quota.")

// parseAntigravityUsage maps agy's usage buckets to windows, as Paseo plugins/antigravity-provider/server/usage.ts does.
func parseAntigravityUsage(out []byte) ([]protocol.UsageMetric, error) {
	var data antigravityUsage
	if err := json.Unmarshal(out, &data); err != nil {
		return nil, errors.New("agy returned unreadable usage output")
	}
	if data.Status != "SUCCESS" {
		msg := data.Error
		if msg == "" {
			msg = data.Response
		}
		if msg == "" {
			msg = "agy usage returned " + data.Status
		}
		if apiKeySignIn.MatchString(msg) {
			return nil, errAntigravityAPIKey
		}
		return nil, errors.New(msg)
	}
	if data.Command == nil {
		return nil, errors.New("agy did not return usage data")
	}
	groups := data.Command.Data.Groups
	includeGroup := len(groups) > 1
	var windows []protocol.UsageMetric
	for _, g := range groups {
		groupLabel := strings.TrimSpace(antigravityModels.ReplaceAllString(strings.TrimSpace(g.Name), ""))
		for _, b := range g.Buckets {
			if !b.Disabled && b.RemainingFraction == nil {
				continue
			}
			label := []string{}
			if groupLabel != "" {
				label = append(label, groupLabel)
			}
			windowLabel := strings.TrimSpace(antigravityRemaining.ReplaceAllString(strings.TrimSpace(b.Name), ""))
			if strings.EqualFold(strings.TrimSpace(b.Window), "5h") {
				windowLabel = "5h"
			}
			label = append(label, windowLabel)
			m := protocol.UsageMetric{
				ID:              b.ID,
				ShortLabel:      antigravityShortLabel(includeGroup, groupLabel, b.Window),
				DurationSeconds: antigravityDuration(b.Window),
				Summary:         !b.Disabled && b.Window == "weekly",
			}
			if b.Disabled {
				label = append(label, "Disabled")
			} else {
				m.UsedPercent = (1 - *b.RemainingFraction) * 100
				if b.ResetTime != nil {
					// agy reports the Unix epoch as the reset time of a window nobody has used yet.
					if t, err := time.Parse(time.RFC3339, *b.ResetTime); err == nil && t.Unix() > 0 {
						m.ResetAt = *b.ResetTime
					}
				}
			}
			m.Label = strings.Join(label, " · ")
			windows = append(windows, m)
		}
	}
	if len(windows) == 0 {
		return nil, errors.New("No usage quota reported by agy")
	}
	return windows, nil
}

func antigravityShortLabel(includeGroup bool, group, window string) string {
	period := strings.TrimSpace(window)
	switch strings.ToLower(period) {
	case "weekly":
		period = "wk"
	case "monthly":
		period = "mo"
	}
	if includeGroup && group != "" {
		return group + " " + period
	}
	return period
}

func antigravityDuration(window string) int64 {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "5h":
		return 5 * 3600
	case "weekly":
		return 7 * 86400
	}
	return 0
}

// probeAntigravity runs `agy -p /usage`. Each run refreshes the quota on Google's backend, which publishes no safe polling interval, so it only runs when the user asks for a refresh; other snapshots reuse the last reading.
func (s *Service) probeAntigravity(ctx context.Context, agg localAgg, force bool) protocol.UsageSnapshot {
	snap := baseSnap("antigravity", "Antigravity", agg)
	if !force {
		if prev, ok := s.cachedSnapshot("antigravity"); ok {
			prev.InputTokens, prev.OutputToken, prev.CostUSD, prev.Sessions = agg.inTok, agg.outTok, agg.cost, agg.sessions
			return prev
		}
		snap.Error = "Refresh to read Antigravity usage"
		return snap
	}
	bin, err := exec.LookPath(s.binary("agy"))
	if err != nil {
		return fallbackLocal(snap, agg, protocol.UsageErrorNotInstalled, "Antigravity (agy) is not installed")
	}
	out, err := exec.CommandContext(ctx, bin, "-p", "/usage", "--output-format", "json").Output()
	if err != nil {
		snap.Status = "error"
		snap.Error = "Antigravity usage command failed or timed out. Check that agy is signed in."
		return snap
	}
	windows, err := parseAntigravityUsage(out)
	if errors.Is(err, errAntigravityAPIKey) {
		return fallbackLocal(snap, agg, "", err.Error())
	}
	if err != nil {
		snap.Status = "error"
		snap.Error = err.Error()
		return snap
	}
	snap.Status = "ok"
	snap.Metrics = windows
	for _, w := range windows {
		if w.Summary {
			snap.UsedPercent, snap.ResetAt = w.UsedPercent, w.ResetAt
			break
		}
	}
	return snap
}

func (s *Service) cachedSnapshot(provider string) (protocol.UsageSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.cached {
		if c.Provider == provider {
			return c, true
		}
	}
	return protocol.UsageSnapshot{}, false
}

// binary returns the configured executable for a CLI, or its name for a PATH lookup.
func (s *Service) binary(name string) string {
	s.mu.Lock()
	lookup := s.binaries
	s.mu.Unlock()
	if lookup != nil {
		if p := lookup(name); p != "" {
			return p
		}
	}
	return name
}

// SetBinaryLookup sets how usage-source CLIs (muse, agy) resolve their configured executable by command name. It is consulted on every probe, so a changed provider binary path applies without a restart; an empty result falls back to a PATH lookup.
func (s *Service) SetBinaryLookup(lookup func(name string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.binaries = lookup
}
