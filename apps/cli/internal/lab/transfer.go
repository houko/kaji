package lab

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/config"
	"github.com/yldm/kaji/packages/daemon/control"
	"github.com/yldm/kaji/packages/daemon/store"
	"github.com/yldm/kaji/packages/protocol"
)

var errBusy = errors.New("busy")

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
	agents, err := store.ReadStoppedAgents(home)
	if err != nil {
		return nil, err
	}
	return idleAgents(agents)
}

func idleAgents(agents []protocol.AgentSnapshot) ([]string, error) {
	var ids []string
	for _, a := range agents {
		if a.Status == protocol.AgentStatusInitializing || a.Status == protocol.AgentStatusRunning || len(a.PendingQuestions)+len(a.PendingPermissions)+len(a.QueuedMessages) > 0 {
			return nil, fmt.Errorf("%w: agent %s", errBusy, a.ID)
		}
		ids = append(ids, a.ID)
	}
	slices.Sort(ids)
	return ids, nil
}

func idle(ctx context.Context, cl *client.Client) ([]string, error) {
	agents, err := cl.ListAgents(ctx, "", true)
	if err != nil {
		return nil, err
	}
	ids, err := idleAgents(agents)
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
				return nil, fmt.Errorf("%w: script %s", errBusy, s.Name)
			}
		}
		terminals, err := cl.ListTerminals(ctx, w.ID)
		if err != nil {
			return nil, err
		}
		for _, term := range terminals {
			if term.Busy {
				return nil, fmt.Errorf("%w: terminal %s", errBusy, term.Title)
			}
		}
	}
	return ids, nil
}

func freeze(ctx context.Context, cl *client.Client) ([]string, error) {
	resp, err := cl.PrepareRestart(ctx, time.Now().Add(time.Second))
	if err != nil {
		return nil, err
	}
	if !resp.Ready {
		return nil, fmt.Errorf("%w: %v", errBusy, resp.Busy.Reasons)
	}
	ids, err := idle(ctx, cl)
	if err != nil {
		_, cancelErr := cl.CancelPrepareRestart(ctx)
		return nil, errors.Join(err, cancelErr)
	}
	return ids, nil
}

// A group owns one daemon home. Its instance lock fences the previous writer, so an adoption never copies a live database.
func (l *Lab) prepare(ctx context.Context, name string) error {
	return l.prepareMove(ctx, name, false)
}
func (l *Lab) prepareMove(ctx context.Context, name string, automatic bool) error {
	g := l.Groups[name]
	if g == nil || g.Agent == "" {
		return errors.New("unknown or incomplete group")
	}
	if g.Move != nil || g.Owner == l.Active {
		return nil
	}
	if _, err := l.verify(l.Active); err != nil {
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
		if !slices.Contains(ids, g.Agent) || (g.Child != nil && !g.Child.Delivered && !slices.Contains(ids, g.Child.ID)) {
			return errors.New("stopped inventory lacks a task")
		}
		if len(g.StoppedAgents) > 0 && !slices.Equal(g.StoppedAgents, ids) {
			return errors.New("group changed since stop")
		}
		g.StoppedAgents = ids
		g.Move = &Transfer{From: g.Owner, To: l.Active, Phase: "prepared", Agents: ids, Automatic: automatic, Stopped: true}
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
			return fmt.Errorf("%w: %v", errBusy, busy.Reasons)
		}
		if _, err = idle(ctx, cl); err != nil {
			return err
		}
	}
	ids, err := freeze(ctx, cl)
	if err != nil {
		return err
	}
	if !slices.Contains(ids, g.Agent) {
		_, _ = cl.CancelPrepareRestart(ctx)
		return errors.New("parent agent missing")
	}
	g.Move = &Transfer{From: g.Owner, To: l.Active, Phase: "prepared", Agents: ids, Automatic: automatic}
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
	dest, err := l.verify(target)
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
		prior, err := l.verify(other)
		if err != nil {
			return err
		}
		if !l.owns(current, other, prior) || !current.Healthy {
			return errors.New("unexpected task owner")
		}
		cl, err := connect(ctx, current)
		if err != nil {
			return err
		}
		ids, err := freeze(ctx, cl)
		if err == nil && !slices.Equal(m.Agents, ids) {
			_, _ = cl.CancelPrepareRestart(ctx)
			err = errors.New("group changed since prepare")
		}
		cl.Close()
		if err != nil {
			return err
		}
		if err = shutdown(home, true); err != nil {
			return err
		}
	}
	cl, err := l.start(ctx, home, target)
	if err != nil {
		return err
	}
	defer cl.Close()
	for _, id := range m.Agents {
		a, err := cl.GetAgent(ctx, id)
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
				if len(g.StoppedAgents) > 0 {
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
		if step == "adopt" && !errors.Is(err, errBusy) {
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
		_, err = freeze(ctx, cl)
		if err == nil {
			err = shutdown(l.home(name), true)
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
	if prompt == "" || provider == "" || g.Agent == "" {
		return errors.New("missing child request")
	}
	parent, err := cl.GetAgent(ctx, g.Agent)
	if err != nil {
		return err
	}
	key := hash([]byte(g.Agent + "\x00" + provider + "\x00" + prompt))
	if g.Child != nil {
		if key == g.Child.Key {
			return nil
		}
		if !g.Child.Delivered {
			return errors.New("a child result is still outstanding")
		}
	}
	a, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: parent.WorkspaceID, Cwd: g.Cwd, Prompt: prompt, Config: protocol.AgentConfig{Provider: provider, ParentAgentID: g.Agent}, IdempotencyKey: "child-" + key})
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
		a, err := cl.GetAgent(ctx, c.ID)
		if err != nil {
			return err
		}
		if a.Status != protocol.AgentStatusIdle && a.Status != protocol.AgentStatusError {
			return fmt.Errorf("%w: child still running", errBusy)
		}
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{AgentID: c.ID, Limit: 100, Direction: protocol.TimelineDirectionTail})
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
	_, err = cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: g.Agent, SourceAgentID: c.ID, ClientMessageID: "result-" + c.Key, Text: c.Result})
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
	m, err := l.verify(g.Owner)
	if err != nil {
		return err
	}
	if !l.owns(inst, g.Owner, m) {
		return errors.New("wrong daemon version")
	}
	cl, err := connect(ctx, inst)
	if err != nil {
		return err
	}
	defer cl.Close()
	ids, err := freeze(ctx, cl)
	if err != nil {
		return err
	}
	if err = shutdown(l.home(name), true); err != nil {
		return err
	}
	g.StoppedAgents = ids
	return l.save()
}
