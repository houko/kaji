//go:build !js

package agentcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// agentList is what `kaji ls --watch` shows, kept up to date by the daemon's pushes.
type agentList struct {
	mu         sync.Mutex
	agents     map[string]protocol.AgentSnapshot
	workspaces map[string]bool // whether each is active
	err        error           // why the connection ended
}

func (l *agentList) handlers(lost context.CancelFunc) client.EventHandlers {
	locked := func(fn func()) {
		l.mu.Lock()
		defer l.mu.Unlock()
		fn()
	}
	return client.EventHandlers{
		OnAgentUpdate:     func(a protocol.AgentSnapshot) { locked(func() { l.agents[a.ID] = a }) },
		OnAgentDeleted:    func(id string) { locked(func() { delete(l.agents, id) }) },
		OnWorkspaceUpdate: func(w protocol.Workspace) { locked(func() { l.workspaces[w.ID] = !w.Archived }) },
		OnDisconnect: func(err error) {
			if err == nil {
				err = errors.New("connection to daemon closed")
			}
			locked(func() { l.err = err })
			lost()
		},
	}
}

// load fetches the lists. A push that came in meanwhile is at least as new as what the daemon answered.
func (l *agentList) load(ctx context.Context, cl *client.Client) error {
	agents, err := cl.ListAgents(ctx, "", true)
	if err != nil {
		return err
	}
	workspaces, err := cl.ListWorkspaces(ctx, true)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, a := range agents {
		if _, pushed := l.agents[a.ID]; !pushed {
			l.agents[a.ID] = a
		}
	}
	for _, w := range workspaces {
		if _, pushed := l.workspaces[w.ID]; !pushed {
			l.workspaces[w.ID] = !w.Archived
		}
	}
	return nil
}

func (l *agentList) selected(o agentListOptions, labelFilter map[string]string) []protocol.AgentSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	all := make([]protocol.AgentSnapshot, 0, len(l.agents))
	for _, a := range l.agents {
		all = append(all, a)
	}
	return filterAgents(all, l.workspaces, o, labelFilter)
}

// watchAgents keeps the list on the terminal, in its alternate screen, until Ctrl+C.
func watchAgents(o agentListOptions, labelFilter map[string]string) error {
	if cmdutil.StructuredOutput() || cmdutil.FlagQuiet || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("--watch draws on a terminal; without one, run kaji ls again or follow an agent with kaji logs -f")
	}
	sigCtx, stop := cmdutil.SignalContext()
	defer stop()
	ctx, lost := context.WithCancel(sigCtx)
	defer lost()
	list := &agentList{agents: map[string]protocol.AgentSnapshot{}, workspaces: map[string]bool{}}
	dialCtx, cancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
	defer cancel()
	cl, err := cmdutil.DialClient(dialCtx, list.handlers(lost))
	if err != nil {
		return err
	}
	defer cl.Close()
	if err := list.load(dialCtx, cl); err != nil {
		return err
	}
	// The alternate screen without a cursor and without wrapping, so a long title takes one line.
	fmt.Print("\x1b[?1049h\x1b[?25l\x1b[?7l")
	defer fmt.Print("\x1b[?7h\x1b[?25h\x1b[?1049l")
	// What agents do is pushed once a second at most, and the times count in seconds.
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		_, height, err := term.GetSize(int(os.Stdout.Fd()))
		if err != nil {
			height = 24
		}
		drawAgents(os.Stdout, list.selected(o, labelFilter), o.all, height)
		select {
		case <-ctx.Done():
			if sigCtx.Err() != nil {
				return nil
			}
			list.mu.Lock()
			defer list.mu.Unlock()
			return list.err
		case <-tick.C:
		}
	}
}

// drawAgents draws the list over the last one, in one write so it does not flicker. Agents that do not fit on height lines are counted.
func drawAgents(w io.Writer, agents []protocol.AgentSnapshot, archived bool, height int) {
	var table bytes.Buffer
	if len(agents) == 0 {
		table.WriteString("No agents found.\n")
	} else {
		headers, rows := agentTable(agents, archived)
		cmdutil.FprintTable(&table, headers, rows)
	}
	lines := strings.Split(strings.TrimSuffix(table.String(), "\n"), "\n")
	if height > 1 && len(lines) > height {
		hidden := len(lines) - height + 1
		lines = append(lines[:height-1], fmt.Sprintf("… %d more", hidden))
	}
	_, _ = io.WriteString(w, "\x1b[H"+strings.Join(lines, "\x1b[K\r\n")+"\x1b[K\x1b[J")
}
