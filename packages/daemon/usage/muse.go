//go:build !js

package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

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
func (s *Service) probeMuse(ctx context.Context, agg localAgg) reading {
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

// optFloat64 decodes a nullable JSON number without a per-field heap allocation.
type optFloat64 struct {
	val float64
	set bool
}

func (o *optFloat64) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		o.val, o.set = 0, false
		return nil
	}
	v, err := strconv.ParseFloat(unsafe.String(unsafe.SliceData(b), len(b)), 64)
	if err != nil {
		return err
	}
	o.val, o.set = v, true
	return nil
}

type antigravityBucket struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Window            string     `json:"window"`
	RemainingFraction optFloat64 `json:"remaining_fraction"`
	ResetTime         string     `json:"reset_time"`
	Disabled          bool       `json:"disabled"`
}

type antigravityGroup struct {
	Name    string              `json:"name"`
	Buckets []antigravityBucket `json:"buckets"`
}

type antigravityCommand struct {
	Name string `json:"name"`
	Data struct {
		Groups []antigravityGroup `json:"groups"`
	} `json:"data"`
}

// antigravityUsage is the JSON `agy -p /usage --output-format json` prints.
type antigravityUsage struct {
	Status   string              `json:"status"`
	Error    string              `json:"error"`
	Response string              `json:"response"`
	Command  *antigravityCommand `json:"command"`
}

var antigravityUsagePool = sync.Pool{
	New: func() any {
		return &antigravityUsage{Command: &antigravityCommand{}}
	},
}

var apiKeySignIn = regexp.MustCompile(`(?i)GEMINI_API_KEY|api[ _-]?key`)

// trimModelsSuffix strips a trailing case-insensitive `(?:^|\s+)models` suffix.
func trimModelsSuffix(s string) string {
	s = strings.TrimSpace(s)
	const suffix = "models"
	if len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix) {
		prefix := s[:len(s)-len(suffix)]
		if len(prefix) == 0 || prefix[len(prefix)-1] == ' ' || prefix[len(prefix)-1] == '\t' {
			return strings.TrimSpace(prefix)
		}
	}
	return s
}

// trimRemainingSuffix strips a trailing case-insensitive `(?:\s+Limit)?\s+Remaining` suffix.
func trimRemainingSuffix(s string) string {
	s = strings.TrimSpace(s)
	const rem = "remaining"
	if len(s) > len(rem) && strings.EqualFold(s[len(s)-len(rem):], rem) {
		prefix := s[:len(s)-len(rem)]
		if prefix[len(prefix)-1] == ' ' || prefix[len(prefix)-1] == '\t' {
			s = strings.TrimSpace(prefix)
			const lim = "limit"
			if len(s) > len(lim) && strings.EqualFold(s[len(s)-len(lim):], lim) {
				p2 := s[:len(s)-len(lim)]
				if p2[len(p2)-1] == ' ' || p2[len(p2)-1] == '\t' {
					s = strings.TrimSpace(p2)
				}
			}
		}
	}
	return s
}

// errAntigravityAPIKey marks an agy signed in with an API key, which has no subscription quota.
var errAntigravityAPIKey = errors.New("Antigravity reports quota only for Google sign-in. API key billing has no subscription quota.")

// parseAntigravityUsage maps agy's usage buckets to windows, as Paseo plugins/antigravity-provider/server/usage.ts does.
func parseAntigravityUsage(out []byte) ([]protocol.UsageMetric, error) {
	data := antigravityUsagePool.Get().(*antigravityUsage)
	cmd := data.Command
	data.Status = ""
	data.Error = ""
	data.Response = ""
	if cmd == nil {
		cmd = &antigravityCommand{}
	}
	cmd.Name = ""
	for i := range cmd.Data.Groups {
		cmd.Data.Groups[i].Name = ""
		clear(cmd.Data.Groups[i].Buckets)
		cmd.Data.Groups[i].Buckets = cmd.Data.Groups[i].Buckets[:0]
	}
	cmd.Data.Groups = cmd.Data.Groups[:0]
	data.Command = nil
	defer func() {
		if data.Command != nil {
			cmd = data.Command
		}
		if cap(cmd.Data.Groups) <= 64 {
			data.Command = cmd
			antigravityUsagePool.Put(data)
		}
	}()

	// Pre-attach cmd only when "command" appears with an object; otherwise nil check preserves exact missing-command error.
	if bytes.Contains(out, []byte(`"command"`)) {
		data.Command = cmd
	}
	if err := json.Unmarshal(out, data); err != nil {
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
	if data.Command == nil || (data.Command.Name == "" && len(data.Command.Data.Groups) == 0 && !bytes.Contains(out, []byte(`"command":{`))) {
		if data.Command == nil {
			return nil, errors.New("agy did not return usage data")
		}
	}
	groups := data.Command.Data.Groups
	includeGroup := len(groups) > 1
	totalBuckets := 0
	for i := range groups {
		totalBuckets += len(groups[i].Buckets)
	}
	windows := make([]protocol.UsageMetric, 0, totalBuckets)
	// Pack all computed Label and ShortLabel strings into a single builder to avoid per-bucket string allocations.
	type span struct{ l0, l1, s0, s1 int }
	var spansBuf [32]span
	spans := spansBuf[:0]
	var sb strings.Builder
	sb.Grow(totalBuckets * 40)

	for i := range groups {
		g := &groups[i]
		groupLabel := trimModelsSuffix(g.Name)
		for j := range g.Buckets {
			b := &g.Buckets[j]
			if !b.Disabled && !b.RemainingFraction.set {
				continue
			}
			windowLabel := trimRemainingSuffix(b.Name)
			trimmedWin := strings.TrimSpace(b.Window)
			if strings.EqualFold(trimmedWin, "5h") {
				windowLabel = "5h"
			}
			var sp span
			sp.l0 = sb.Len()
			if groupLabel != "" {
				sb.WriteString(groupLabel)
				sb.WriteString(" · ")
			}
			sb.WriteString(windowLabel)
			if b.Disabled {
				sb.WriteString(" · Disabled")
			}
			sp.l1 = sb.Len()

			period := antigravityPeriod(trimmedWin)
			if includeGroup && groupLabel != "" {
				sp.s0 = sb.Len()
				sb.WriteString(groupLabel)
				sb.WriteByte(' ')
				sb.WriteString(period)
				sp.s1 = sb.Len()
			} else {
				sp.s0, sp.s1 = -1, -1
			}

			m := protocol.UsageMetric{
				ID:              b.ID,
				DurationSeconds: antigravityDuration(trimmedWin),
				Summary:         !b.Disabled && b.Window == "weekly",
			}
			if sp.s0 < 0 {
				m.ShortLabel = period
			}
			if !b.Disabled {
				m.UsedPercent = (1 - b.RemainingFraction.val) * 100
				if b.ResetTime != "" {
					// agy reports the Unix epoch as the reset time of a window nobody has used yet.
					if sec, ok := parseRFC3339UTCSecond(b.ResetTime); ok {
						if sec > 0 {
							m.ResetAt = b.ResetTime
						}
					} else if t, ok := parseRFC3339Fast(b.ResetTime); ok && t.Unix() > 0 {
						m.ResetAt = b.ResetTime
					}
				}
			}
			windows = append(windows, m)
			spans = append(spans, sp)
		}
	}
	if len(windows) == 0 {
		return nil, errors.New("No usage quota reported by agy")
	}
	packed := sb.String()
	for i, sp := range spans {
		windows[i].Label = packed[sp.l0:sp.l1]
		if sp.s0 >= 0 {
			windows[i].ShortLabel = packed[sp.s0:sp.s1]
		}
	}
	return windows, nil
}

func antigravityPeriod(trimmedWindow string) string {
	switch {
	case strings.EqualFold(trimmedWindow, "weekly"):
		return "wk"
	case strings.EqualFold(trimmedWindow, "monthly"):
		return "mo"
	default:
		return trimmedWindow
	}
}

func antigravityShortLabel(includeGroup bool, group, window string) string {
	period := antigravityPeriod(strings.TrimSpace(window))
	if includeGroup && group != "" {
		return group + " " + period
	}
	return period
}

func antigravityDuration(window string) int64 {
	w := strings.TrimSpace(window)
	switch {
	case strings.EqualFold(w, "5h"):
		return 5 * 3600
	case strings.EqualFold(w, "weekly"):
		return 7 * 86400
	}
	return 0
}

// probeAntigravity runs `agy -p /usage`. Each run refreshes the quota on Google's backend, which publishes no safe polling interval, so it only runs when the user asks for a refresh; other snapshots reuse the last reading.
func (s *Service) probeAntigravity(ctx context.Context, agg localAgg, force bool) reading {
	snap := baseSnap("antigravity", "Antigravity", agg)
	if !force {
		if prev, ok := s.cachedSnapshot("antigravity"); ok {
			prev.InputTokens, prev.OutputToken, prev.CostUSD, prev.Sessions = agg.inTok, agg.outTok, agg.cost, agg.sessions
			return reading{UsageSnapshot: prev}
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
	if idx := s.findCachedIndexLocked(provider); idx >= 0 {
		return s.cached[idx], true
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
