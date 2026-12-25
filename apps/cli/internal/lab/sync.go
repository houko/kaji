package lab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
)

type groupResult struct {
	Name, Owner, State, Detail string
}
type syncResult struct {
	Active, Failed string
	Groups         []groupResult
}

func (l *Lab) latest() (string, error) {
	raw, err := os.ReadFile(filepath.Join(l.Root, "latest.json"))
	if err != nil {
		return "", err
	}
	var id string
	err = json.Unmarshal(raw, &id)
	if err == nil && id == "" {
		err = errors.New("empty release digest")
	}
	return id, err
}

// Only the opt-in follower consumes publications. Explicit activation also records the current pointer so a rollback sticks.
func (l *Lab) follow(ctx context.Context) error {
	id, err := l.latest()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if id == l.Followed || id == l.Failed {
		return nil
	}
	if err = l.trial(ctx, id, id); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		l.Failed = id
		return errors.Join(err, l.save())
	}
	return nil
}

func (l *Lab) rollback(ctx context.Context) error {
	if l.Previous == "" || l.Active == l.Previous {
		return errors.New("no previous release")
	}
	return l.activate(ctx, l.Previous)
}

// Complete only machine-managed transfers. A manually prepared group stays under its operator's control.
func (l *Lab) advance(ctx context.Context, name string) error {
	g := l.Groups[name]
	if g.Move != nil && !g.Move.Automatic {
		return errors.New("manual handoff in progress")
	}
	if g.Move != nil && g.Move.From == l.Active {
		return l.transfer(ctx, name, "abort")
	}
	if g.Move == nil && g.Owner != l.Active {
		if err := l.prepareMove(ctx, name, true); err != nil {
			return err
		}
	}
	if g.Move != nil && g.Move.Phase == "prepared" {
		if err := l.transfer(ctx, name, "adopt"); err != nil {
			return err
		}
	}
	if g.Move != nil {
		if g.Move.Phase != "adopted" {
			return errors.New("unknown handoff phase")
		}
		if err := l.transfer(ctx, name, "commit"); err != nil {
			return err
		}
	}
	if len(g.StoppedSessions) != 0 {
		return nil
	}
	if g.Child != nil && !g.Child.Delivered {
		if err := l.deliverChild(ctx, name); err != nil {
			return err
		}
	}
	if n := len(g.Rounds); n > 0 && !g.Rounds[n-1].Delivered {
		if err := l.report(ctx, name); err != nil && !g.Rounds[n-1].Delivered {
			return err
		}
	}
	return nil
}

func (l *Lab) syncGroups(ctx context.Context) ([]groupResult, error) {
	results := make([]groupResult, 0, len(l.Groups))
	var failures []error
	for _, name := range slices.Sorted(maps.Keys(l.Groups)) {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		g := l.Groups[name]
		row := groupResult{Name: name, Owner: g.Owner}
		switch {
		case g.Move != nil && !g.Move.Automatic:
			row.State = "manual"
		case g.Session == "":
			row.State = "starting"
		case l.Active == "":
			row.State = "inactive"
		default:
			err := l.advance(ctx, name)
			switch {
			case errors.Is(err, devrelease.ErrBusy):
				row.State = "busy"
				row.Detail = err.Error()
			case err != nil:
				row.State = "error"
				row.Detail = err.Error()
				failures = append(failures, fmt.Errorf("%s: %w", name, err))
			case len(g.StoppedSessions) > 0:
				row.State = "stopped"
			case g.Owner != row.Owner:
				row.State = "migrated"
			default:
				row.State = "current"
			}
			row.Owner = g.Owner
		}
		results = append(results, row)
	}
	return results, errors.Join(failures...)
}

func runPass(ctx context.Context, base, machine string, follow bool) (syncResult, error) {
	l, err := openLab(base, machine)
	if err != nil {
		return syncResult{}, err
	}
	defer l.lock.Release()
	var update error
	if follow {
		update = l.follow(ctx)
	}
	groups, err := l.syncGroups(ctx)
	return syncResult{l.Active, l.Failed, groups}, errors.Join(update, err)
}

func watch(ctx context.Context, base, machine string, follow bool, interval time.Duration, out io.Writer) error {
	if interval < time.Second {
		return errors.New("interval must be at least one second")
	}
	var previous string
	for {
		result, err := runPass(ctx, base, machine, follow)
		if ctx.Err() != nil {
			return nil
		}
		if !errors.Is(err, config.ErrDaemonRunning) {
			row := struct {
				syncResult
				Error string
			}{syncResult: result}
			if err != nil {
				row.Error = err.Error()
			}
			data, err := json.Marshal(row)
			if err != nil {
				return err
			}
			if string(data) != previous {
				if _, err = fmt.Fprintln(out, string(data)); err != nil {
					return err
				}
				previous = string(data)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// Retest is an explicit request to repeat the first verification command, never a command read from model output.
func (l *Lab) retest(ctx context.Context, name, id, change string) error {
	g := l.Groups[name]
	if g == nil || g.Session == "" || len(g.Rounds) == 0 || strings.TrimSpace(change) == "" {
		return errors.New("a failed check and change description are required")
	}
	n := len(g.Rounds)
	first, last := g.Rounds[0], g.Rounds[n-1]
	if n >= attemptLimit || last.Result != "fail" || !last.Delivered || len(first.Check) == 0 || first.Case == "" {
		return errors.New("no eligible failed check")
	}
	if last.Build == id {
		return errors.New("retest requires a different build")
	}
	if g.Move != nil && (!g.Move.Automatic || g.Move.To != id) {
		return errors.New("finish the pending handoff first")
	}
	if l.Active != id {
		if err := l.activate(ctx, id); err != nil {
			return err
		}
	}
	if err := l.advance(ctx, name); err != nil {
		return err
	}
	if g.Owner != id {
		return errors.New("requested release does not own the task")
	}
	return l.check(ctx, name, first.Case, change, first.Check)
}
