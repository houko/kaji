package state

import (
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TerminalCloseRequest asks to confirm closing terminals that still run something.
type TerminalCloseRequest struct {
	// Programs are the names of what runs, each once. It is empty when the daemon only knows that something does.
	Programs []string
	close    func()
}

// beforeClose holds the panes the user closes until the daemon says that nothing runs in them, or the user agrees to end what does.
func (d *TerminalDesk) beforeClose(panes []workspace.Pane, close func()) bool {
	var ids []string
	for _, p := range panes {
		if p.SessionID != "" {
			ids = append(ids, p.SessionID)
		}
	}
	cl := d.app.clientOf(d.key.host)
	if len(ids) == 0 || cl == nil {
		return true
	}
	known := d.app.Terminals.GetUntracked()
	go func() {
		running := runningTerminals(cl, ids, known)
		d.app.Scope.Post(func() {
			if d.app.TerminalDesk.GetUntracked() != d {
				return
			}
			if len(running) == 0 {
				close()
				return
			}
			d.app.TerminalClose.Set(&TerminalCloseRequest{Programs: programNames(running), close: close})
		})
	}()
	return false
}

// runningTerminals asks the daemon which of the terminals run something, and without an answer goes by what it last said of them.
func runningTerminals(cl *client.Client, ids []string, known []protocol.TerminalInfo) []protocol.RunningTerminal {
	if cl.ServerInfo().Features.RunningTerminals {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if running, err := cl.RunningTerminals(ctx, ids); err == nil {
			return running
		}
	}
	var running []protocol.RunningTerminal
	for _, t := range known {
		if slices.Contains(ids, t.ID) && (t.CommandRunning || t.Busy) {
			running = append(running, protocol.RunningTerminal{TerminalID: t.ID})
		}
	}
	return running
}

// programNames are the names in running, each once and in order.
func programNames(running []protocol.RunningTerminal) []string {
	var names []string
	for _, r := range running {
		if r.Name != "" && !slices.Contains(names, r.Name) {
			names = append(names, r.Name)
		}
	}
	return names
}

// ConfirmTerminalClose closes the terminals of the pending request with what runs in them.
func (s *AppState) ConfirmTerminalClose() {
	req := s.TerminalClose.GetUntracked()
	s.TerminalClose.Set(nil)
	if req != nil {
		req.close()
	}
}
