package lab

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func stoppedInventory(home string) ([]string, error) {
	mgr, err := config.Open(home)
	if err != nil {
		return nil, err
	}
	lock, err := mgr.AcquireLock()
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	sessions, err := store.ReadStoppedSessions(home)
	if err != nil {
		return nil, err
	}
	return devrelease.IdleSessions(sessions)
}

func (l *Lab) prepare(ctx context.Context, name string) error {
	return l.prepareMove(ctx, name, false)
}
func (l *Lab) prepareMove(ctx context.Context, name string, automatic bool) error {
	g := l.Groups[name]
	if g == nil || g.Session == "" {
		return errors.New("unknown or incomplete group")
	}
	if g.Move != nil || g.Owner == l.Active {
		return nil
	}
	if _, err := l.Verify(l.Active); err != nil {
		return err
	}
	_, running, err := control.Find(l.home(name))
	if err != nil {
		return err
	}
	if !running {
		ids, err := stoppedInventory(l.home(name))
		if err != nil {
			return err
		}
		if !slices.Contains(ids, g.Session) || (g.Child != nil && !g.Child.Delivered && !slices.Contains(ids, g.Child.ID)) {
			return errors.New("stopped inventory lacks a task")
		}
		if len(g.StoppedSessions) > 0 && !slices.Equal(g.StoppedSessions, ids) {
			return errors.New("group changed since stop")
		}
		g.StoppedSessions = ids
		g.Move = &Transfer{From: g.Owner, To: l.Active, Phase: "prepared", Sessions: ids, Automatic: automatic, Stopped: true}
		if err = l.save(); err != nil {
			g.Move = nil
		}
		return err
	}
	cl, err := l.route(ctx, name)
	if err != nil {
		return err
	}
	defer cl.Close()
	if automatic {
		busy, err := cl.DaemonBusy(ctx)
		if err != nil {
			return err
		}
		if busy.Busy {
			return fmt.Errorf("%w: %v", devrelease.ErrBusy, busy.Reasons)
		}
		if _, err = devrelease.Idle(ctx, cl); err != nil {
			return err
		}
	}
	ids, err := devrelease.Freeze(ctx, cl)
	if err != nil {
		return err
	}
	if !slices.Contains(ids, g.Session) {
		_, _ = cl.CancelPrepareRestart(ctx)
		return errors.New("parent session missing")
	}
	g.Move = &Transfer{From: g.Owner, To: l.Active, Phase: "prepared", Sessions: ids, Automatic: automatic}
	if err = l.save(); err != nil {
		_, _ = cl.CancelPrepareRestart(ctx)
		g.Move = nil
		return err
	}
	return nil
}

// Recover by observing the actual writer, including after an exit between shutdown, startup and saving the receipt.
func (l *Lab) moveWriter(ctx context.Context, name, target string) error {
	g := l.Groups[name]
	m := g.Move
	dest, err := l.Verify(target)
	if err != nil {
		return err
	}
	home := l.home(name)
	current, ok, err := control.Find(home)
	if err != nil {
		return err
	}
	if ok && !l.owns(current, target, dest) {
		other := m.From
		if target == m.From {
			other = m.To
		}
		prior, err := l.Verify(other)
		if err != nil {
			return err
		}
		if !l.owns(current, other, prior) || !current.Healthy {
			return errors.New("unexpected task owner")
		}
		cl, err := devrelease.Connect(ctx, current)
		if err != nil {
			return err
		}
		ids, err := devrelease.Freeze(ctx, cl)
		if err == nil && !slices.Equal(m.Sessions, ids) {
			_, _ = cl.CancelPrepareRestart(ctx)
			err = errors.New("group changed since prepare")
		}
		cl.Close()
		if err != nil {
			return err
		}
		if err = devrelease.Shutdown(home, true); err != nil {
			return err
		}
	}
	cl, err := l.start(ctx, home, target)
	if err != nil {
		return err
	}
	defer cl.Close()
	for _, id := range m.Sessions {
		a, err := cl.GetSession(ctx, id)
		if err != nil {
			return err
		}
		if id != a.ID {
			return errors.New("task group was not fully adopted")
		}
	}
	return nil
}

func (l *Lab) transfer(ctx context.Context, name, step string) error {
	g := l.Groups[name]
	if g == nil {
		return errors.New("unknown group")
	}
	if step == "prepare" {
		return l.prepare(ctx, name)
	}
	if step != "adopt" && step != "commit" && step != "abort" {
		return errors.New("expected prepare, adopt, commit or abort")
	}
	if g.Move == nil {
		if n := len(g.History); n > 0 {
			last := g.History[n-1]
			if step == "abort" && last.Phase == "aborted" || step != "abort" && last.Phase == "committed" && last.To == g.Owner {
				if len(g.StoppedSessions) > 0 {
					return nil
				}
				return l.deliverChild(ctx, name)
			}
		}
		return errors.New("prepare the group first")
	}
	m := g.Move
	if step == "commit" && m.Phase != "adopted" {
		return errors.New("adopt the group first")
	}
	dest := m.To
	if step == "abort" {
		dest = m.From
	}
	if err := l.moveWriter(ctx, name, dest); err != nil {
		if step == "adopt" && !errors.Is(err, devrelease.ErrBusy) {
			if undo := l.transfer(ctx, name, "abort"); undo != nil {
				return errors.Join(err, undo)
			}
		}
		return err
	}
	if step == "adopt" {
		m.Phase = "adopted"
		return l.save()
	}
	cl, err := l.start(ctx, l.home(name), dest)
	if err != nil {
		return err
	}
	if m.Stopped {
		_, err = devrelease.Freeze(ctx, cl)
		if err == nil {
			err = devrelease.Shutdown(l.home(name), true)
		}
	} else {
		_, err = cl.CancelPrepareRestart(ctx)
	}
	cl.Close()
	if err != nil {
		return err
	}
	m.Phase = "committed"
	if step == "abort" {
		m.Phase = "aborted"
	}
	g.Owner = dest
	g.History = append(g.History, *m)
	g.Move = nil
	if err = l.save(); err != nil {
		return err
	}
	if m.Stopped {
		return nil
	}
	return l.deliverChild(ctx, name)
}

type Child struct {
	ID, Key, Result string
	Delivered       bool
}

func (l *Lab) child(ctx context.Context, name, provider, prompt string) error {
	cl, err := l.route(ctx, name)
	if err != nil {
		return err
	}
	defer cl.Close()
	g := l.Groups[name]
	if prompt == "" || provider == "" || g.Session == "" {
		return errors.New("missing child request")
	}
	parent, err := cl.GetSession(ctx, g.Session)
	if err != nil {
		return err
	}
	key := devrelease.Hash([]byte(g.Session + "\x00" + provider + "\x00" + prompt))
	if g.Child != nil {
		if key == g.Child.Key {
			return nil
		}
		if !g.Child.Delivered {
			return errors.New("a child result is still outstanding")
		}
	}
	a, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: parent.WorkspaceID, Cwd: g.Cwd, Prompt: prompt, Config: protocol.SessionConfig{Provider: provider, ParentSessionID: g.Session}, IdempotencyKey: "child-" + key})
	if err != nil {
		return err
	}
	g.Child = &Child{ID: a.ID, Key: key}
	return l.save()
}

// The same receipt ID is used after a lost acknowledgement, even if delivery crosses a version boundary.
func (l *Lab) deliverChild(ctx context.Context, name string) error {
	g := l.Groups[name]
	if g == nil {
		return errors.New("unknown group")
	}
	c := g.Child
	if c == nil || c.Delivered {
		return nil
	}
	cl, err := l.route(ctx, name)
	if err != nil {
		return err
	}
	defer cl.Close()
	if c.Result == "" {
		a, err := cl.GetSession(ctx, c.ID)
		if err != nil {
			return err
		}
		if a.Status != protocol.SessionStatusIdle && a.Status != protocol.SessionStatusError {
			return fmt.Errorf("%w: child still running", devrelease.ErrBusy)
		}
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: c.ID, Limit: 100, Direction: protocol.TimelineDirectionTail})
		if err != nil {
			return err
		}
		for _, r := range page.Rows {
			if r.Item.Type == protocol.TimelineAssistantMessage {
				c.Result = r.Item.Text
			}
		}
		if a.LastError != "" {
			c.Result = a.LastError
		}
		if c.Result == "" {
			return errors.New("child has no result yet")
		}
		if err = l.save(); err != nil {
			return err
		}
	}
	_, err = cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: g.Session, SourceSessionID: c.ID, ClientMessageID: "result-" + c.Key, Text: c.Result})
	if err != nil {
		return err
	}
	c.Delivered = true
	return l.save()
}

func (l *Lab) stop(ctx context.Context, name string) error {
	g := l.Groups[name]
	if g == nil || g.Move != nil {
		return errors.New("expected a committed group")
	}
	inst, ok, err := control.Find(l.home(name))
	if err != nil || !ok {
		return err
	}
	m, err := l.Verify(g.Owner)
	if err != nil {
		return err
	}
	if !l.owns(inst, g.Owner, m) {
		return errors.New("wrong daemon version")
	}
	cl, err := devrelease.Connect(ctx, inst)
	if err != nil {
		return err
	}
	defer cl.Close()
	ids, err := devrelease.Freeze(ctx, cl)
	if err != nil {
		return err
	}
	if err = devrelease.Shutdown(l.home(name), true); err != nil {
		return err
	}
	g.StoppedSessions = ids
	return l.save()
}
