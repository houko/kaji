package state

import (
	"context"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// LoopDraft is the loop being set up in the open dialog. Typed is the command it came from, which goes back into the session's composer when the dialog is left.
type LoopDraft struct {
	SessionID, Prompt, Typed string
	Every                    time.Duration
}

// HasLoops reports whether the connected daemon runs loops (tracked).
func (s *AppState) HasLoops() bool { return s.ServerInfo.Get().Features.Loops }

// Loops are the schedules that prompt session sessionID again and again, the oldest first (tracked).
func (s *AppState) Loops(sessionID string) []protocol.Schedule {
	return protocol.SessionLoops(s.Schedules.Get(), sessionID)
}

// handleLoopCommand runs /loop on session sessionID: a prompt, with an interval before it or not, opens the dialog that asks when the loop ends, and stop (or clear, off, cancel) ends the session's loops. It reports whether it took the command: a daemon without loops leaves /loop to the agent, which may have one of its own.
func (s *AppState) handleLoopCommand(sessionID, text, args string, attachments int, restore func()) bool {
	if !s.ServerInfo.GetUntracked().Features.Loops {
		return false
	}
	switch {
	case sessionID == "":
		restore()
		s.NotifyError(locales.LoopNeedsSession(s.Scope))
		return true
	case attachments > 0:
		restore()
		s.NotifyError(locales.LoopNoAttachments(s.Scope))
		return true
	}
	switch strings.ToLower(args) {
	case "stop", "clear", "off", "cancel":
		for _, sc := range protocol.SessionLoops(s.Schedules.GetUntracked(), sessionID) {
			s.StopLoop(sc.ID)
		}
		return true
	}
	every, prompt := protocol.ParseLoop(args)
	if every == 0 {
		every = protocol.DefaultLoopEvery
	}
	s.Shell.LoopDraft.Set(LoopDraft{SessionID: sessionID, Prompt: prompt, Typed: text, Every: every})
	return true
}

// LeaveLoopDialog closes the dialog without a loop and puts the command back into the composer it was typed in.
func (s *AppState) LeaveLoopDialog() {
	d := s.Shell.LoopDraft.GetUntracked()
	if d.SessionID == "" {
		return
	}
	s.Shell.LoopDraft.Set(LoopDraft{})
	s.Chat.RestoreDraft(s.Chat.SessionDraftKey(d.SessionID), d.Typed, nil)
}

// StartLoop starts the loop of the open dialog, which closes once the host took it. done runs either way.
func (s *AppState) StartLoop(req protocol.LoopStartRequest, done func()) {
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		done()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := cl.StartLoop(ctx, req)
		s.Scope.Post(func() {
			done()
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			if s.Shell.LoopDraft.GetUntracked().SessionID == req.SessionID {
				s.Shell.LoopDraft.Set(LoopDraft{})
			}
			s.RefreshAll()
		})
	}()
}

// StopLoop ends the loop with schedule id; the run that is under way finishes.
func (s *AppState) StopLoop(id string) {
	s.scheduleCall(func(ctx context.Context, cl *client.Client) error {
		_, err := cl.StopLoop(ctx, id)
		return err
	})
}
