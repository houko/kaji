//go:build !js

package server

import (
	"context"
	"encoding/json"
	"log"

	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/session/locks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (d *Daemon) newLockTable() *locks.Table {
	t := locks.New(locks.Deps{
		Load:     d.store.ListSessionLocks,
		Save:     d.store.SaveSessionLock,
		Delete:   d.store.DeleteSessionLock,
		Session:  d.sessions.Get,
		Deliver:  d.sessions.NotifyLock,
		RepoRoot: d.git.MainRepoRoot,
		Logf:     log.Printf,
	})
	d.sessions.SetLockWaits(t.Waiting)
	return t
}

// startLocks restores the saved locks and follows the sessions that hold them.
func (d *Daemon) startLocks() {
	d.sessions.Subscribe("session-locks", session.Listener{
		OnSessionUpdate: d.locks.SessionUpdated,
		OnDeleted:       d.locks.Drop,
	})
	if err := d.locks.Start(); err != nil {
		log.Printf("session locks could not recover: %v", err)
	}
}

// handleLockSessionRPC implements the session lock RPCs.
func (d *Daemon) handleLockSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	var req protocol.SessionLockRequest
	switch sm.Type {
	case protocol.MsgSessionLockListReq:
		d.sendSessionReply(client, protocol.MsgSessionLockListResp, sm.RequestID, d.locks.List(), nil)
	case protocol.MsgSessionLockAcquireReq:
		err := json.Unmarshal(sm.Data, &req)
		var res protocol.SessionLockAcquireResult
		if err == nil {
			res, err = d.locks.Acquire(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgSessionLockAcquireResp, sm.RequestID, res, err)
	case protocol.MsgSessionLockReleaseReq:
		// A request that does not parse must not pass for the user's release, which names no session.
		err := json.Unmarshal(sm.Data, &req)
		var res protocol.SessionLockReleaseResult
		if err == nil {
			res, err = d.locks.Release(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgSessionLockReleaseResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}
