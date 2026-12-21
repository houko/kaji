//go:build !js

package bots

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Action states. Only the owner moves an action out of proposed.
const (
	actionProposed  = "proposed"
	actionRunning   = "running"
	actionDone      = "done"
	actionFailed    = "failed"
	actionDismissed = "dismissed"
)

// parseActions reads "ACTION: <command> -- <reason>" lines from the operations reports. The command is kept verbatim so the owner runs exactly what they read.
func parseActions(reports map[string]string, order []string) []protocol.StudioAction {
	var actions []protocol.StudioAction
	for _, department := range order {
		for _, line := range strings.Split(reports[department], "\n") {
			line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*• "))
			rest, ok := strings.CutPrefix(line, "ACTION:")
			if !ok {
				continue
			}
			command, reason, _ := strings.Cut(rest, " -- ")
			command, reason = strings.Trim(strings.TrimSpace(command), "`"), strings.TrimSpace(reason)
			if command == "" || len(command) > 1000 || strings.ContainsRune(command, 0) || slices.ContainsFunc(actions, func(a protocol.StudioAction) bool { return a.Command == command }) {
				continue
			}
			actions = append(actions, protocol.StudioAction{ID: fmt.Sprintf("a%d", len(actions)+1), Department: department, Command: command, Reason: excerptRunes(reason, 300), Status: actionProposed})
			if len(actions) == protocol.MaxStudioActions {
				return actions
			}
		}
	}
	return actions
}

// recordActions collects the proposals of the operations stage from the lead's summary and each department's task report.
func recordActions(m *protocol.StudioMission, summary string) {
	if m.Cycle == "" || m.Stage != protocol.StudioOperationsStage {
		return
	}
	reports := map[string]string{"": summary}
	for _, t := range m.Tasks {
		reports[t.Department] += "\n" + t.Report
	}
	m.Actions = parseActions(reports, append(protocol.StudioOperationsDepartments[:], ""))
}

// startStudioJob runs owner-requested work outside studioMu. The key keeps one job per target; Close cancels and waits for it. Call with studioMu held.
func (s *Service) startStudioJob(key string, limit time.Duration, job func(ctx context.Context)) error {
	if s.studioCancels[key] != nil {
		return errors.New("already running")
	}
	s.mu.Lock()
	select {
	case <-s.stopCh:
		s.mu.Unlock()
		return errors.New("studio closed")
	default:
	}
	s.studio.Add(1)
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	s.studioCancels[key] = cancel
	go func() {
		defer s.studio.Done()
		defer func() {
			cancel()
			s.studioMu.Lock()
			delete(s.studioCancels, key)
			s.studioMu.Unlock()
		}()
		job(ctx)
	}()
	return nil
}

// updateStudio applies a job's result to the latest copy of the item.
func (s *Service) updateStudio(id string, apply func(item *protocol.BotItem) bool) {
	s.studioMu.Lock()
	defer s.studioMu.Unlock()
	item, ok, err := s.deps.Store.GetBotItem(id)
	if err != nil || !ok || item.Studio == nil || !apply(&item) {
		return
	}
	_, _ = s.saveItem(item)
}

// controlAction runs or dismisses a proposed external action. Running uses the project checkout, its environment and the assignment's check timeout. The caller holds studioMu.
func (s *Service) controlAction(item protocol.BotItem, action, id string) (protocol.BotItem, error) {
	var empty protocol.BotItem
	m := item.Studio
	i := slices.IndexFunc(m.Actions, func(a protocol.StudioAction) bool { return a.ID == id })
	if i < 0 {
		return empty, errors.New("action not found")
	}
	if item.Status == protocol.BotItemInProgress || m.Phase != "review" {
		return empty, errors.New("wait for the stage to settle")
	}
	key := "action/" + item.ID + "/" + id
	a := &m.Actions[i]
	// A running action without a live job was interrupted by a restart.
	idle := a.Status != actionRunning || s.studioCancels[key] == nil
	if action == "dismiss-action" {
		if !idle || a.Status == actionDone {
			return empty, errors.New("this action can no longer be dismissed")
		}
		a.Status = actionDismissed
		return s.saveItem(item)
	}
	if !idle || a.Status == actionDone || a.Status == actionDismissed {
		return empty, errors.New("this action can no longer run")
	}
	ws, found, err := s.deps.Store.GetWorkspace(item.WorkspaceID)
	if err != nil {
		return empty, err
	}
	if !found || ws.Archived || ws.ProjectID != m.ProjectID {
		return empty, errors.New("project unavailable")
	}
	now := time.Now().UTC()
	a.Status, a.ExitCode, a.Output, a.At = actionRunning, nil, "", &now
	saved, err := s.saveItem(item)
	if err != nil {
		return empty, err
	}
	command := a.Command
	err = s.startStudioJob(key, m.CheckLimit(), func(ctx context.Context) {
		out, code, err := s.runInWorkspace(ctx, ws, command)
		status := actionDone
		switch {
		case ctx.Err() != nil:
			status, out = actionFailed, strings.TrimSpace(out+"\nTimed out or stopped.")
		case err != nil:
			status = actionFailed
		}
		s.updateStudio(item.ID, func(cur *protocol.BotItem) bool {
			j := slices.IndexFunc(cur.Studio.Actions, func(a protocol.StudioAction) bool { return a.ID == id })
			if j < 0 || cur.Studio.Actions[j].Status != actionRunning {
				return false
			}
			done := time.Now().UTC()
			cur.Studio.Actions[j].Status, cur.Studio.Actions[j].ExitCode, cur.Studio.Actions[j].Output, cur.Studio.Actions[j].At = status, code, clipOutput(out), &done
			return true
		})
	})
	if err != nil {
		a.Status = actionFailed
		a.Output = err.Error()
		_, _ = s.saveItem(saved)
		return empty, err
	}
	return saved, nil
}

// openChangeRequest pushes the handoff branch and opens a draft change request on the project's forge. This is the only Studio step that leaves the machine, and only the owner starts it. The caller holds studioMu.
func (s *Service) openChangeRequest(item protocol.BotItem) (protocol.BotItem, error) {
	var empty protocol.BotItem
	h := item.Studio.Handoff
	if h == nil {
		return empty, errors.New("hand off the result first")
	}
	if h.ChangeRequest != "" {
		return item, nil
	}
	if s.deps.OpenChangeRequest == nil {
		return empty, errors.New("change requests are unavailable")
	}
	key := "pr/" + item.ID
	if s.studioCancels[key] != nil {
		return item, nil
	}
	ws, found, err := s.deps.Store.GetWorkspace(h.WorkspaceID)
	if err != nil {
		return empty, err
	}
	if !found || ws.Archived || ws.Branch != h.Branch {
		return empty, errors.New("the handoff checkout changed")
	}
	title, body, _ := strings.Cut(handoffMessage(item), "\n\n")
	h.ChangeRequestStatus, h.ChangeRequestError = "opening", ""
	saved, err := s.saveItem(item)
	if err != nil {
		return empty, err
	}
	err = s.startStudioJob(key, 2*time.Minute, func(ctx context.Context) {
		url, err := s.deps.OpenChangeRequest(ctx, ws.Cwd, title, body)
		s.updateStudio(item.ID, func(cur *protocol.BotItem) bool {
			h := cur.Studio.Handoff
			if h == nil || h.ChangeRequest != "" {
				return false
			}
			if err != nil {
				h.ChangeRequestStatus, h.ChangeRequestError = "failed", excerptRunes(err.Error(), 500)
			} else {
				h.ChangeRequest, h.ChangeRequestStatus = url, ""
			}
			return true
		})
	})
	if err != nil {
		return empty, err
	}
	return saved, nil
}
