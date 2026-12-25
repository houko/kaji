//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/term"
)

// listSettle collects the changes that arrive together into one reload of the list.
const listSettle = 200 * time.Millisecond

// watchSessionList prints the list again whenever a session or workspace changes, until ctx ends. A terminal shows it in place and counts the turns by the second; anything else gets the whole list each time a row of it changed.
func watchSessionList(ctx context.Context, load func(context.Context, *client.Client) ([]protocol.SessionSnapshot, error), print func([]protocol.SessionSnapshot)) error {
	changed, lost := make(chan struct{}, 1), make(chan error, 1)
	poke := func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{
		OnSessionUpdate:   func(protocol.SessionSnapshot) { poke() },
		OnSessionDeleted:  func(string) { poke() },
		OnWorkspaceUpdate: func(protocol.Workspace) { poke() },
		OnDisconnect: func(err error) {
			if err == nil {
				err = errors.New("connection to daemon closed")
			}
			select {
			case lost <- err:
			default:
			}
		},
	})
	if err != nil {
		return err
	}
	defer cl.Close()

	var second <-chan time.Time
	inPlace := !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet && term.IsTerminal(int(os.Stdout.Fd()))
	if inPlace {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		second = t.C
	}
	var sessions []protocol.SessionSnapshot
	shown, reload := "", true
	for first := true; ; first = false {
		if reload {
			rctx, cancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
			sessions, err = load(rctx, cl)
			cancel()
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				return err
			}
		}
		switch now := listContent(sessions); {
		case inPlace:
			fmt.Print("\x1b[H\x1b[2J")
			print(sessions)
		case first || now != shown:
			print(sessions)
			shown = now
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-lost:
			return err
		case <-second:
			reload = false
		case <-changed:
			reload = true
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(listSettle):
			}
		}
	}
}

// listContent is what the rows of the list say, without the running time.
func listContent(sessions []protocol.SessionSnapshot) string {
	var b strings.Builder
	for _, a := range sessions {
		fmt.Fprintf(&b, "%q\n", []string{a.ID, sessionState(a), string(a.Activity), a.Provider, a.Model, a.Title, waitingLabel(a.WaitingOn), failureReason(a), fmt.Sprint(a.Archived)})
	}
	return b.String()
}
