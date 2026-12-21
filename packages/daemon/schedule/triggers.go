//go:build !js

package schedule

import (
	"errors"
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxWebhookEventFilters bounds a webhook trigger's event filters.
const maxWebhookEventFilters = 20

// normalizeTriggers validates a schedule's webhook and PR triggers and puts them in canonical form; EndpointID and Dispatched are left for the runner to fill.
func normalizeTriggers(sc *protocol.Schedule) error {
	if w := sc.Webhook; w != nil {
		w.Preset = strings.ToLower(strings.TrimSpace(w.Preset))
		if w.Preset == "" {
			w.Preset = protocol.WebhookPresetGitHub
		}
		if !protocol.ValidWebhookPreset(w.Preset) {
			return fmt.Errorf("unknown webhook preset %q (expected %s)", w.Preset, strings.Join(protocol.WebhookPresets, ", "))
		}
		if w.MaxRuns < 0 || w.MaxRuns > protocol.WebhookMaxRunsLimit {
			return fmt.Errorf("webhook maxRuns must be between 0 (no limit) and %d", protocol.WebhookMaxRunsLimit)
		}
		seen := map[string]bool{}
		var events []string
		for _, e := range w.Events {
			e = strings.TrimSpace(e)
			if e == "" || seen[e] {
				continue
			}
			if len(e) > 100 || strings.ContainsAny(e, " \t\r\n") {
				return fmt.Errorf("invalid webhook event filter %q", e)
			}
			seen[e] = true
			events = append(events, e)
		}
		if len(events) > maxWebhookEventFilters {
			return fmt.Errorf("a webhook trigger takes at most %d event filters", maxWebhookEventFilters)
		}
		w.Events = events
	}
	if t := sc.PRTrigger; t != nil {
		if strings.TrimSpace(t.URL) == "" {
			sc.PRTrigger = nil
			return nil
		}
		ref, ok := protocol.ParseChangeRequestURL(t.URL)
		if !ok {
			return errors.New("the PR trigger needs a pull request or merge request URL")
		}
		t.URL = ref.URL
		t.Change = strings.ToLower(strings.TrimSpace(t.Change))
		if t.Change == "" {
			t.Change = protocol.PRChangeAny
		}
		valid := false
		for _, c := range protocol.PRChanges {
			valid = valid || c == t.Change
		}
		if !valid {
			return fmt.Errorf("invalid PR trigger change %q (expected %s)", t.Change, strings.Join(protocol.PRChanges, ", "))
		}
	}
	return nil
}

// SetPRTriggers wires the change request watcher that fires PR triggers and arms the triggers of every active schedule.
func (r *Runner) SetPRTriggers(t PRTriggers) {
	list, err := r.store.ListSchedules()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prTriggers = t
	if err != nil {
		return
	}
	for _, sc := range list {
		if sc.PRTrigger != nil && !sc.Paused && !sc.Completed {
			t.Set(sc.ID, sc.PRTrigger.URL, sc.PRTrigger.Change)
		}
	}
}
