//go:build !js

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/resources"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startResources creates the resource monitor and starts its pressure sampler when host pressure warnings are enabled.
func (d *Daemon) startResources() {
	d.resources = resources.New(resources.Sources{
		WorkspaceDirs:   d.resourceWorkspaceDirs,
		Owners:          d.resourceOwners,
		RunningSessions: d.runningSessionCount,
		Forget: func(o resources.Owner) {
			if o.Kind == protocol.ResourceKindSession {
				providers.ForgetHarnessProcess(o.PID)
			}
		},
	}, resources.Options{
		Interval:   d.opts.ResourceSampleInterval,
		Thresholds: d.opts.ResourceThresholds,
		OnPressure: func(ev protocol.HostPressureEvent) {
			d.broadcastSessionEvent(protocol.MsgHostPressureEvent, ev)
			d.eventHooks.hostPressure(ev.Pressure)
		},
	})
	d.resources.SetEnabled(d.cfgMgr.Config().HostPressureWarnings)
}

func (d *Daemon) resourceWorkspaceDirs() []string {
	list, err := d.store.ListWorkspaces(false)
	if err != nil {
		return nil
	}
	dirs := make([]string, 0, len(list))
	for _, w := range list {
		if w.Cwd != "" {
			dirs = append(dirs, w.Cwd)
		}
	}
	if root := d.worktreeRoot(); root != "" {
		dirs = append(dirs, root)
	}
	return dirs
}

// resourceOwners lists the process tree roots this daemon started: agent harnesses, terminal shells and running scripts.
func (d *Daemon) resourceOwners() []resources.Owner {
	var out []resources.Owner
	for _, hp := range providers.HarnessProcesses() {
		// Harness processes are tracked per process, so another daemon in the same process (tests) or a deleted session may have recorded some.
		snap, ok := d.sessions.Get(hp.SessionID)
		if !ok {
			continue
		}
		name := snap.Title
		if name == "" {
			name = snap.Provider
		}
		out = append(out, resources.Owner{Kind: protocol.ResourceKindSession, ID: snap.ID, Name: name, WorkspaceID: snap.WorkspaceID, Cwd: snap.Cwd, PID: hp.PID, StartedAt: hp.StartedAt})
	}
	for _, tp := range d.terminals.Processes() {
		name := tp.Info.Title
		if name == "" {
			name = filepath.Base(tp.Info.Shell)
		}
		out = append(out, resources.Owner{Kind: protocol.ResourceKindTerminal, ID: tp.Info.ID, Name: name, WorkspaceID: tp.Info.WorkspaceID, Cwd: tp.Info.Cwd, PID: tp.PID})
	}
	for _, st := range d.scripts.Running() {
		out = append(out, resources.Owner{Kind: protocol.ResourceKindScript, ID: st.ScriptID, Name: st.Name, WorkspaceID: st.WorkspaceID, Cwd: st.Cwd, PID: st.PID})
	}
	return out
}

// handleResourcesSessionRPC serves machine.status, resources.snapshot and resources.end.
func (d *Daemon) handleResourcesSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgMachineStatusReq:
		d.sendSessionReply(client, protocol.MsgMachineStatusResp, sm.RequestID, d.resources.MachineStatus(ctx), nil)
	case protocol.MsgResourcesSnapshotReq:
		snap, err := d.resources.Snapshot(ctx)
		d.sendSessionReply(client, protocol.MsgResourcesSnapshotResp, sm.RequestID, snap, err)
	case protocol.MsgResourcesEndReq:
		var req protocol.ResourcesEndRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgResourcesEndResp, sm.RequestID, nil, err)
			return true
		}
		err := d.endResource(ctx, req)
		d.sendSessionReply(client, protocol.MsgResourcesEndResp, sm.RequestID, map[string]bool{"ended": err == nil}, err)
	default:
		return false
	}
	return true
}

// endResource stops an owner through its own kill path after checking, on a fresh sample, that the owner still runs the process tree the client saw; a stale row never ends whatever took its place.
func (d *Daemon) endResource(ctx context.Context, req protocol.ResourcesEndRequest) error {
	usage, err := d.resources.Usage(ctx)
	if err != nil {
		return err
	}
	owned, cwd := false, ""
	for _, u := range usage {
		if u.Kind == req.Kind && u.ID == req.ID && u.WorkspaceID == req.WorkspaceID && u.PID == req.PID {
			owned, cwd = true, u.Cwd
			break
		}
	}
	if !owned {
		return fmt.Errorf("%s %q no longer runs process %d", req.Kind, req.ID, req.PID)
	}
	switch req.Kind {
	case protocol.ResourceKindSession:
		return d.sessions.StopRuntime(req.ID)
	case protocol.ResourceKindTerminal:
		return d.terminals.Kill(req.ID)
	case protocol.ResourceKindScript:
		return d.scripts.Stop(req.WorkspaceID, cwd, req.ID)
	}
	return fmt.Errorf("unknown resource kind %q", req.Kind)
}
