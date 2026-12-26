//go:build !js

package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/rolloutlog"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// rolloutLogPoll is how often the log of `kaji rollout` is looked at, which is one stat.
	rolloutLogPoll = 2 * time.Second
	// rolloutNews is how old an event may be for a reader that has read none before.
	rolloutNews = time.Hour
)

// followRolloutLog publishes what `kaji rollout` and the updater of this computer record, until ctx ends. How far it got is on disk, because a rollout replaces the daemon in the middle of its events.
func (h *eventHooks) followRolloutLog(ctx context.Context) {
	home := h.d.cfgMgr.HomeDir()
	sent := filepath.Join(home, "rollout-log-sent.json")
	last := time.Now().Add(-rolloutNews)
	if data, err := os.ReadFile(sent); err == nil {
		_ = json.Unmarshal(data, &last)
	}
	var seen os.FileInfo
	t := time.NewTicker(rolloutLogPoll)
	defer t.Stop()
	for {
		if info, err := os.Stat(rolloutlog.Path(home)); err == nil && (seen == nil || !os.SameFile(seen, info) || !info.ModTime().Equal(seen.ModTime())) {
			seen = info
			before := last
			for _, ev := range h.d.rolloutEvents() {
				if ev.Time.After(last) {
					last = ev.Time
					h.publish(ev)
				}
			}
			if last.After(before) {
				if err := devrelease.WriteJSON(sent, last); err != nil {
					h.d.logger().Warn("remember the reported rollout events", "error", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// rolloutEvents are the recorded rollout events of this computer, the oldest first.
func (d *Daemon) rolloutEvents() []protocol.HookEvent {
	events, err := rolloutlog.Read(d.cfgMgr.HomeDir())
	if err != nil {
		d.logger().Warn("read the rollout events", "error", err)
	}
	out := events[:0]
	for _, ev := range events {
		if ev.Rollout == nil {
			continue
		}
		if ev.Type == protocol.HookRolloutHostFailed && ev.Rollout.Host != nil && ev.Rollout.Host.ServerID == "" {
			// The updater reports on its own daemon.
			ev.Rollout.Host.ServerID = d.cfgMgr.ServerID()
		}
		out = append(out, ev)
	}
	return out
}
