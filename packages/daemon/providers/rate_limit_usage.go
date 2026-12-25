//go:build !js

package providers

import (
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// UsageObserverSink is implemented by sinks that accept account usage a provider observed in its own stream. It is optional so existing sinks keep compiling.
type UsageObserverSink interface {
	OnUsageObserved(obs usage.Observation)
}

// observeUsage forwards obs to the sink when it accepts usage observations.
func observeUsage(sink EventSink, obs usage.Observation) {
	if len(obs.Windows) == 0 && len(obs.Balances) == 0 && obs.Plan == "" {
		return
	}
	if o, ok := sink.(UsageObserverSink); ok {
		o.OnUsageObserved(obs)
	}
}

// UsageLimitError is a turn failure the provider identified as an account usage limit (a Claude Code rate_limit error, Codex usageLimitExceeded). ResetAt is the reset time the provider reported in structured form, zero when it reported none.
type UsageLimitError struct {
	Message string
	ResetAt time.Time
}

func (e *UsageLimitError) Error() string { return e.Message }

// readClaudeRateLimitRejection reads which window a Claude Code rate_limit_event describes and whether it rejected the request, with the window's reset time. Each event describes one window, so a window stays rejected until an event for the same window reports another status.
func readClaudeRateLimitRejection(info any) (window string, resetAt time.Time, rejected, ok bool) {
	m, isMap := info.(map[string]any)
	if !isMap {
		return "", time.Time{}, false, false
	}
	status, _ := m["status"].(string)
	if status == "" {
		return "", time.Time{}, false, false
	}
	window, _ = m["rateLimitType"].(string)
	if resets, ok := finiteNumber(m["resetsAt"]); ok && resets > 0 {
		// resetsAt is epoch seconds; tolerate milliseconds.
		if resets > 1e12 {
			resets /= 1000
		}
		resetAt = time.Unix(int64(resets), 0).UTC()
	}
	return window, resetAt, status == "rejected", true
}

// claudeRateLimitWindows maps rate_limit_event window names to the ids the Claude usage probe gives the same limits.
var claudeRateLimitWindows = map[string]struct {
	id       string
	label    string
	short    string
	duration int64
}{
	"five_hour": {"five_hour", "5-hour window", "5h", 5 * 3600},
	"seven_day": {"weekly", "7-day window", "wk", 7 * 86400},
}

// readClaudeRateLimitUsage parses the rate_limit_info of a Claude Code rate_limit_event into usage windows. The event reports utilization as a 0-1 fraction and resets in epoch seconds; windows use percent and RFC 3339 like the polled usage endpoint. Model-scoped weekly limits are not in the event and keep their polled values. Ported from Paseo providers/claude/rate-limit-usage.ts.
func readClaudeRateLimitUsage(info any) []protocol.UsageMetric {
	m, ok := info.(map[string]any)
	if !ok {
		return nil
	}
	var out []protocol.UsageMetric
	seen := map[string]bool{}
	if unified, ok := m["unifiedWindows"].(map[string]any); ok {
		for name, raw := range unified {
			spec, known := claudeRateLimitWindows[name]
			w, isMap := raw.(map[string]any)
			if !known || !isMap {
				continue
			}
			util, hasUtil := finiteNumber(w["utilization"])
			if !hasUtil {
				continue
			}
			resets, _ := finiteNumber(w["resetsAt"])
			out = append(out, claudeObservedWindow(spec.id, spec.label, spec.short, spec.duration, util, resets))
			seen[spec.id] = true
		}
	}
	typ, _ := m["rateLimitType"].(string)
	if spec, known := claudeRateLimitWindows[typ]; known && !seen[spec.id] {
		if util, ok := finiteNumber(m["utilization"]); ok {
			resets, _ := finiteNumber(m["resetsAt"])
			out = append(out, claudeObservedWindow(spec.id, spec.label, spec.short, spec.duration, util, resets))
		}
	}
	return out
}

func claudeObservedWindow(id, label, short string, duration int64, utilization, resetsAt float64) protocol.UsageMetric {
	return protocol.UsageMetric{
		ID:              id,
		Label:           label,
		ShortLabel:      short,
		UsedPercent:     math.Round(utilization*10000) / 100,
		ResetAt:         epochSecondsToISO(resetsAt),
		DurationSeconds: duration,
		Summary:         true,
	}
}

// readCodexRateLimitUsage parses a Codex app-server account/rateLimits/updated snapshot into windows, balances and plan in the shape the Codex usage probe produces. Ported from Paseo providers/codex/rate-limit-usage.ts.
func readCodexRateLimitUsage(snapshot any) (usage.Observation, bool) {
	m, ok := snapshot.(map[string]any)
	if !ok {
		return usage.Observation{}, false
	}
	obs := usage.Observation{Provider: "codex"}
	limitID := strings.TrimSpace(stringField(m, "limitId"))
	limitName := strings.TrimSpace(stringField(m, "limitName"))
	defaultBucket := limitID == "" || limitID == "codex"
	scopeID, scopeLabel := "", ""
	if !defaultBucket {
		scopeID = "limit:" + url.PathEscape(limitID)
		scopeLabel = limitName
		if scopeLabel == "" {
			scopeLabel = limitID
		}
	}
	for _, slot := range []string{"primary", "secondary"} {
		w, ok := m[slot].(map[string]any)
		if !ok {
			continue
		}
		used, ok := finiteNumber(w["usedPercent"])
		if !ok {
			continue
		}
		var durationSeconds int64
		if mins, ok := finiteNumber(w["windowDurationMins"]); ok && mins > 0 {
			durationSeconds = int64(mins * 60)
		}
		unknown := usage.WindowName{ID: "unknown_secondary", Label: "Secondary limit"}
		if slot == "primary" {
			unknown = usage.WindowName{ID: "unknown_primary", Label: "Primary limit"}
		}
		name := usage.ReportedWindow(durationSeconds, unknown, scopeID, scopeLabel)
		resets, _ := finiteNumber(w["resetsAt"])
		obs.Windows = append(obs.Windows, protocol.UsageMetric{
			ID:              name.ID,
			Label:           name.Label,
			ShortLabel:      name.ShortLabel,
			UsedPercent:     used,
			ResetAt:         epochSecondsToISO(resets),
			DurationSeconds: durationSeconds,
			Summary:         defaultBucket,
		})
	}
	if il, ok := m["individualLimit"].(map[string]any); ok {
		used, hasUsed := finiteNumber(il["usedPercent"])
		if !hasUsed {
			if rem, ok := finiteNumber(il["remainingPercent"]); ok {
				used, hasUsed = math.Max(0, math.Min(100, 100-rem)), true
			}
		}
		if hasUsed {
			resets, _ := finiteNumber(il["resetsAt"])
			obs.Windows = append(obs.Windows, protocol.UsageMetric{
				ID:          "individual_limit",
				Label:       "Individual spend limit",
				UsedPercent: used,
				ResetAt:     epochSecondsToISO(resets),
				Summary:     true,
			})
		}
	}
	if credits, ok := m["credits"].(map[string]any); ok {
		if balance, ok := creditBalance(credits["balance"]); ok {
			obs.Balances = append(obs.Balances, protocol.UsageMetric{ID: "credits", Label: "Credits balance", Used: balance, Unit: "credits"})
		}
	}
	obs.Plan = strings.TrimSpace(stringField(m, "planType"))
	return obs, true
}

func creditBalance(v any) (float64, bool) {
	switch b := v.(type) {
	case float64:
		return b, !math.IsNaN(b) && !math.IsInf(b, 0)
	case string:
		t := strings.TrimSpace(b)
		if t == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(t, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

func finiteNumber(v any) (float64, bool) {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func stringField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func epochSecondsToISO(seconds float64) string {
	if seconds <= 0 {
		return ""
	}
	return time.Unix(int64(seconds), 0).UTC().Format(time.RFC3339)
}

// codexTurnError converts a Codex app-server turn error, either a message string or a TurnError object {message, codexErrorInfo}, into an error; usageLimitExceeded becomes a UsageLimitError whose reset time the session manager resolves from the account windows or the message, and contextWindowExceeded a ContextWindowExceededError the session manager compacts and retries.
func codexTurnError(v any) error {
	switch e := v.(type) {
	case string:
		if e = strings.TrimSpace(e); e != "" {
			return errors.New(e)
		}
	case map[string]any:
		msg := strings.TrimSpace(stringField(e, "message"))
		if info, _ := e["codexErrorInfo"].(string); info == "usageLimitExceeded" {
			if msg == "" {
				msg = "Codex usage limit reached"
			}
			return &UsageLimitError{Message: msg}
		}
		if info, _ := e["codexErrorInfo"].(string); info == "contextWindowExceeded" {
			if msg == "" {
				msg = "Codex ran out of room in the model's context window"
			}
			return &ContextWindowExceededError{Message: msg}
		}
		if msg != "" {
			return errors.New(msg)
		}
	}
	return nil
}
