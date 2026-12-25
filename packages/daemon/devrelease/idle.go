//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var ErrBusy = errors.New("busy")

func IdleSessions(sessions []protocol.SessionSnapshot) ([]string, error) {
	ids := make([]string, 0, len(sessions))
	for _, a := range sessions {
		if a.Status == protocol.SessionStatusInitializing || a.Status == protocol.SessionStatusRunning || len(a.PendingQuestions)+len(a.PendingPermissions)+len(a.QueuedMessages) > 0 {
			return nil, fmt.Errorf("%w: session %s", ErrBusy, a.ID)
		}
		ids = append(ids, a.ID)
	}
	slices.Sort(ids)
	return ids, nil
}

func Idle(ctx context.Context, cl *client.Client) ([]string, error) {
	sessions, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		return nil, err
	}
	ids, err := IdleSessions(sessions)
	if err != nil {
		return nil, err
	}
	return ids, idleProjects(ctx, cl, true)
}

// idleProjects checks that no script runs and, with terminals, that no terminal is busy.
func idleProjects(ctx context.Context, cl *client.Client, terminals bool) error {
	checkedScripts := false
	if cl.ServerInfo().Features.RunningScripts {
		running, err := cl.RunningScripts(ctx)
		if err != nil {
			return err
		}
		for _, s := range running {
			if s.Running {
				return fmt.Errorf("%w: script %s", ErrBusy, s.Name)
			}
		}
		checkedScripts = true
		if !terminals {
			return nil
		}
	}

	workspaces, err := cl.ListWorkspaces(ctx, false)
	if err != nil {
		return err
	}
	checkWorkspace := func(wctx context.Context, w protocol.Workspace) error {
		if !checkedScripts {
			scripts, _, err := cl.ListScripts(wctx, w.ID, w.Cwd)
			if err != nil {
				return err
			}
			for _, s := range scripts {
				if s.Running {
					return fmt.Errorf("%w: script %s", ErrBusy, s.Name)
				}
			}
		}
		if !terminals {
			return nil
		}
		open, err := cl.ListTerminals(wctx, w.ID)
		if err != nil {
			return err
		}
		for _, term := range open {
			if term.Busy {
				return fmt.Errorf("%w: terminal %s", ErrBusy, term.Title)
			}
		}
		return nil
	}

	if len(workspaces) <= 1 {
		for _, w := range workspaces {
			if err := checkWorkspace(ctx, w); err != nil {
				return err
			}
		}
		return nil
	}

	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	const maxConcurrency = 8
	sem := make(chan struct{}, min(maxConcurrency, len(workspaces)))
	var (
		wg       sync.WaitGroup
		firstErr error
		errOnce  sync.Once
	)
	for _, w := range workspaces {
		if wctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(w protocol.Workspace) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := checkWorkspace(wctx, w); err != nil {
				errOnce.Do(func() {
					firstErr = err
					cancel()
				})
			}
		}(w)
	}
	wg.Wait()
	return firstErr
}

func prepare(ctx context.Context, cl *client.Client) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resp, err := cl.PrepareRestart(ctx, time.Now().Add(time.Second))
	if err != nil {
		if ctx.Err() != nil {
			return errors.Join(err, ReleaseGate(cl))
		}
		return err
	}
	if !resp.Ready {
		return fmt.Errorf("%w: %v", ErrBusy, resp.Busy.Reasons)
	}
	return nil
}

// ReleaseGate must still be able to send the cancellation after the caller's context expires.
func ReleaseGate(cl *client.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := cl.CancelPrepareRestart(ctx)
	return err
}

// Settle asks the daemon to hold new work for a restart. It returns ErrBusy, with the hold released, while something runs that the restart would cut short; turns in worker processes and terminals go on and do not count.
func Settle(ctx context.Context, cl *client.Client) error {
	if err := prepare(ctx, cl); err != nil {
		return err
	}
	if err := idleProjects(ctx, cl, runtime.GOOS == "windows"); err != nil {
		return errors.Join(err, ReleaseGate(cl))
	}
	return nil
}

// Freeze is Settle for moving sessions between daemons: no session may be working at all. It returns the sessions' IDs.
func Freeze(ctx context.Context, cl *client.Client) ([]string, error) {
	if err := prepare(ctx, cl); err != nil {
		return nil, err
	}
	ids, err := Idle(ctx, cl)
	if err != nil {
		return nil, errors.Join(err, ReleaseGate(cl))
	}
	return ids, nil
}
