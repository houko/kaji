//go:build !js

package server

import (
	"cmp"
	"context"

	"github.com/yldm-ai/kaji/packages/daemon/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireRecaps gives sessions their recaps, written like titles on the metadata generation models with the session's own model as the last choice.
func (d *Daemon) wireRecaps() {
	d.sessions.SetRecapGenerator(func(ctx context.Context, req session.RecapRequest) (string, error) {
		var current *metadata.Candidate
		if req.Provider != "" {
			current = &metadata.Candidate{Provider: req.Provider, Model: req.Model, ThinkingOptionID: req.ThinkingOption}
		}
		return d.metadataService().GenerateSessionRecap(ctx, req.Cwd, req.History, current)
	}, cmp.Or(d.opts.RecapIdle, session.RecapIdle))
}

// writeRecaps sums up the sessions a client comes back to with heartbeat next, after its heartbeat prev.
func (d *Daemon) writeRecaps(prev, next *protocol.ClientHeartbeat) {
	ids := returnedTo(prev, next)
	if len(ids) == 0 || d.cfgMgr.Config().MetadataGeneration.SkipRecaps {
		return
	}
	for _, id := range ids {
		go d.sessions.WriteRecap(context.Background(), id)
	}
}

// returnedTo lists the sessions a client did not have before its user's eyes at its heartbeat prev and has at next: another session was opened, the app came back to the front, or the user came back to the machine. A session that stays on screen while its user reads is not among them.
func returnedTo(prev, next *protocol.ClientHeartbeat) []string {
	if !next.AppVisible {
		return nil
	}
	away := prev == nil || !prev.AppVisible || next.LastActivityAt.Sub(prev.LastActivityAt) >= session.RecapIdle
	var ids []string
	for _, id := range []string{next.FocusedSessionID, next.SplitSessionID} {
		if id != "" && (away || id != prev.FocusedSessionID && id != prev.SplitSessionID) {
			ids = append(ids, id)
		}
	}
	return ids
}
