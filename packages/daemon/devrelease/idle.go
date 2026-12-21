//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var ErrBusy = errors.New("busy")

func IdleAgents(agents []protocol.AgentSnapshot) ([]string, error) {
	var ids []string
	for _, a := range agents {
		if a.Status == protocol.AgentStatusInitializing || a.Status == protocol.AgentStatusRunning || len(a.PendingQuestions)+len(a.PendingPermissions)+len(a.QueuedMessages) > 0 {
			return nil, fmt.Errorf("%w: agent %s", ErrBusy, a.ID)
		}
		ids = append(ids, a.ID)
	}
	slices.Sort(ids)
	return ids, nil
}

func Idle(ctx context.Context, cl *client.Client) ([]string, error) {
	agents, err := cl.ListAgents(ctx, "", true)
	if err != nil {
		return nil, err
	}
	ids, err := IdleAgents(agents)
	if err != nil {
		return nil, err
	}
	workspaces, err := cl.ListWorkspaces(ctx, false)
	if err != nil {
		return nil, err
	}
	for _, w := range workspaces {
		scripts, err := cl.ListScripts(ctx, w.ID, w.Cwd)
		if err != nil {
			return nil, err
		}
		for _, s := range scripts {
			if s.Running {
				return nil, fmt.Errorf("%w: script %s", ErrBusy, s.Name)
			}
		}
		terminals, err := cl.ListTerminals(ctx, w.ID)
		if err != nil {
			return nil, err
		}
		for _, term := range terminals {
			if term.Busy {
				return nil, fmt.Errorf("%w: terminal %s", ErrBusy, term.Title)
			}
		}
	}
	return ids, nil
}

// ReleaseGate must still be able to send the cancellation after the caller's context expires.
func ReleaseGate(cl *client.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := cl.CancelPrepareRestart(ctx)
	return err
}

func Freeze(ctx context.Context, cl *client.Client) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resp, err := cl.PrepareRestart(ctx, time.Now().Add(time.Second))
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.Join(err, ReleaseGate(cl))
		}
		return nil, err
	}
	if !resp.Ready {
		return nil, fmt.Errorf("%w: %v", ErrBusy, resp.Busy.Reasons)
	}
	ids, err := Idle(ctx, cl)
	if err != nil {
		return nil, errors.Join(err, ReleaseGate(cl))
	}
	return ids, nil
}
