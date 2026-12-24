package state

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RunInTerminal opens a terminal of the selected workspace's host in its directory and runs command there.
func (s *AppState) RunInTerminal(command string) {
	cl, ws := s.Client(), s.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Rows: 24, Cols: 80})
		if err != nil {
			s.postTerminalResult(cl, info, nil, err)
			return
		}
		if s.Client() != cl {
			return
		}
		s.attachTerminal(cl, info, nil)
		// The shell reads it once it is up.
		err = cl.SendTerminalInput(ctx, info.ID, command+"\r")
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			if s.Client() == cl && s.SelectedWorkspaceID.GetUntracked() == ws.ID {
				s.OpenPane(PaneTerminal)
			}
		})
	}()
}

// LoadGitHubAccounts reads what the active host's gh can reach; done runs on the UI thread.
func (s *AppState) LoadGitHubAccounts(done func(protocol.ForgeAccounts, error)) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		accounts, err := cl.GitHubAccounts(ctx)
		s.Scope.Post(func() {
			if s.Client() == cl {
				done(accounts, err)
			}
		})
	}()
}
