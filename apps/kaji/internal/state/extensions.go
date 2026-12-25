package state

import (
	"context"
	"encoding/base64"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// TrackWorkspaceTab ensures workspaceID appears in the open workspace tab bar.
func (s *AppState) TrackWorkspaceTab(workspaceID string) {
	if workspaceID == "" {
		return
	}
	tabs := s.OpenWorkspaceTabs.GetUntracked()
	if slices.Contains(tabs, workspaceID) {
		return
	}
	next := make([]string, len(tabs)+1)
	copy(next, tabs)
	next[len(tabs)] = workspaceID
	s.OpenWorkspaceTabs.Set(next)
}

// CloseWorkspaceTab removes a workspace from the open workspace tab bar.
func (s *AppState) CloseWorkspaceTab(workspaceID string) {
	tabs := s.OpenWorkspaceTabs.GetUntracked()
	next := make([]string, 0, len(tabs))
	for _, id := range tabs {
		if id != workspaceID {
			next = append(next, id)
		}
	}
	s.OpenWorkspaceTabs.Set(next)
	if s.SelectedWorkspaceID.GetUntracked() == workspaceID && len(next) > 0 {
		s.SelectWorkspace(next[len(next)-1])
	}
}

// SearchChats queries full-text conversation timelines across the daemon.
func (s *AppState) SearchChats(query string) {
	s.ChatSearchQuery.Set(query)
	s.ChatSearching.Set(false)
	q := strings.TrimSpace(query)
	if q == "" {
		s.ChatSearchResults.Set(nil)
		return
	}
	cl := s.Client()
	if cl == nil {
		return
	}
	s.ChatSearching.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		res, err := cl.SearchChats(ctx, protocol.SearchSessionsRequest{Query: q, Limit: 40})
		s.Scope.Post(func() {
			if s.ChatSearchQuery.GetUntracked() != query {
				return
			}
			s.ChatSearching.Set(false)
			if err == nil {
				s.ChatSearchResults.Set(res.Matches)
			}
		})
	}()
}

// queueMove moves the source to the target's slot without modifying the live snapshot.
func queueMove(sessionID string, rows []protocol.QueuedMessage, source, target string) (protocol.QueueReorderRequest, bool) {
	ids := make([]string, len(rows))
	for i, q := range rows {
		ids[i] = q.ID
	}
	from, to := slices.Index(ids, source), slices.Index(ids, target)
	if from < 0 || to < 0 || from == to {
		return protocol.QueueReorderRequest{}, false
	}
	next := slices.Delete(slices.Clone(ids), from, from+1)
	next = slices.Insert(next, to, source)
	return protocol.QueueReorderRequest{SessionID: sessionID, ExpectedIDs: ids, MessageIDs: next}, true
}

func (s *AppState) QueueMoving(sessionID string) bool {
	return s.Chat.queueMoving.Get()[s.Chat.SessionDraftKey(sessionID)]
}

func (s *AppState) MoveQueuedMessage(sessionID, source, target string) {
	cl, ag := s.Client(), s.Session(sessionID)
	if cl == nil || ag == nil || s.QueueMoving(sessionID) {
		return
	}
	if _, _, _, moved := protocol.SessionMovedTo(*ag); moved {
		return
	}
	req, ok := queueMove(sessionID, ag.QueuedMessages, source, target)
	if !ok {
		return
	}
	key := s.Chat.SessionDraftKey(sessionID)
	moving := s.Chat.queueMoving
	pending := maps.Clone(moving.GetUntracked())
	pending[key] = true
	moving.Set(pending)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := cl.ReorderQueue(ctx, req)
		s.Scope.Post(func() {
			next := maps.Clone(moving.GetUntracked())
			delete(next, key)
			moving.Set(next)
			// Session updates are broadcast before the reply. A late reply must not replace a newer turn.
			if s.Client() != cl || err == nil {
				return
			}
			if strings.Contains(err.Error(), "QUEUE_CHANGED:") {
				s.NotifyError(locales.QueueChanged(s.Scope))
				return
			}
			s.NotifyError(err.Error())
		})
	}()
}

// EditQueuedMessage puts the prompt ahead of the draft in its composer once the daemon has withdrawn it.
func (s *AppState) EditQueuedMessage(sessionID string, msg protocol.QueuedMessage) {
	s.withdrawQueuedMessage(sessionID, msg, true)
}

// RemoveQueuedMessage offers to recover the withdrawn prompt as a draft.
func (s *AppState) RemoveQueuedMessage(sessionID string, msg protocol.QueuedMessage) {
	s.withdrawQueuedMessage(sessionID, msg, false)
}

func (s *AppState) withdrawQueuedMessage(sessionID string, msg protocol.QueuedMessage, edit bool) {
	cl := s.Client()
	if cl == nil {
		return
	}
	key := s.Chat.SessionDraftKey(sessionID)
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		if edit {
			s.Chat.editQueued(key, msg)
		} else {
			s.Chat.recoverQueued(key, msg)
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		// The session update already carries the new queue. Reapplying the reply
		// could overwrite changes that arrived while this callback was pending.
		_, err := cl.RemoveQueuedMessage(ctx, sessionID, msg.ID)
		s.Scope.Post(func() {
			if err == nil && edit {
				restore()
				return
			}
			if s.Client() != cl {
				return
			}
			if err == nil {
				preview := strings.Join(strings.Fields(msg.Text), " ")
				if preview == "" && len(msg.Attachments) > 0 {
					preview = msg.Attachments[0].Name
				}
				s.Toasts.Show(ui.ToastContent{
					ID:          "queue-removed-" + msg.ID,
					Title:       locales.QueueRemoved(s.Scope),
					Description: clipRunes(preview, 60),
					Action:      locales.QueueRestore(s.Scope),
					OnAction:    restore,
				})
				return
			}
			if strings.Contains(err.Error(), "queued message") && strings.Contains(err.Error(), "not found") {
				toast := ui.ToastContent{Title: locales.QueueLeft(s.Scope)}
				if edit {
					toast.Action, toast.OnAction = locales.QueueCopyAsNew(s.Scope), restore
				}
				s.Toasts.Show(toast)
				return
			}
			s.NotifyError(err.Error())
		})
	}()
}

// SendQueuedMessageNow aborts any active turn and immediately dispatches a queued message.
func (s *AppState) SendQueuedMessageNow(sessionID, messageID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := cl.SendQueuedMessageNow(ctx, sessionID, messageID)
		s.Scope.Post(func() {
			if s.Client() != cl {
				return
			}
			if err != nil {
				s.NotifyError(err.Error())
			}
		})
	}()
}

// ComposerProfile is the name of the profile the composer shows: the one the selected session was created from, else the one the next new session starts from; "" for none.
func (s *AppState) ComposerProfile() string {
	if ag := s.SelectedSession(); ag != nil {
		return ag.ProfileName
	}
	id := s.SelectedProfileID.Get()
	for _, p := range s.Profiles.Get() {
		if p.ID == id {
			return p.Name
		}
	}
	return ""
}

// UsesProfile reports whether p is the composer's profile (see ComposerProfile).
func (s *AppState) UsesProfile(p protocol.SessionProfile) bool {
	if ag := s.SelectedSession(); ag != nil {
		return ag.ProfileID == p.ID
	}
	return s.SelectedProfileID.Get() == p.ID
}

// ApplyProfile starts the composer's new session from a saved SessionProfile. A session that already exists only takes its provider, model, mode, thinking level and options.
func (s *AppState) ApplyProfile(p protocol.SessionProfile) {
	ag := s.SelectedSession()
	if ag == nil {
		s.SelectedProfileID.Set(p.ID)
		if p.Provider != "" && p.Provider != s.ComposerProvider.GetUntracked() {
			// The model and options chosen so far belong to the previous provider.
			s.ComposerModel.Set("")
			s.ComposerOptions.Set(nil)
		}
	}
	if p.Provider != "" {
		s.ComposerProvider.Set(p.Provider)
	}
	if p.Model != "" {
		s.ComposerModel.Set(p.Model)
	}
	if p.Mode != "" {
		s.ComposerMode.Set(p.Mode)
	}
	if p.ThinkingOption != "" {
		s.ComposerThinking.Set(p.ThinkingOption)
	}
	if p.ProviderOptions != nil {
		s.ComposerOptions.Set(p.ProviderOptions)
	}
	if ag != nil {
		s.UpdateActiveSession(protocol.UpdateSessionRequest{
			SessionID:       ag.ID,
			Provider:        p.Provider,
			Model:           p.Model,
			Mode:            p.Mode,
			ThinkingOption:  p.ThinkingOption,
			ProviderOptions: p.ProviderOptions,
		})
		if p.SystemPrompt != "" || len(p.McpServers) > 0 {
			s.NotifyInfo(locales.ProfileAppliedToSession(s.Scope, p.Name))
			return
		}
	}
	s.NotifyInfo(locales.ProfileApplied(s.Scope, p.Name))
}

// RefreshUsage fetches provider quota, token, and spend usage across all sources.
func (s *AppState) RefreshUsage(force bool) {
	cl := s.Client()
	if cl == nil {
		return
	}
	asked, askedAt := s.usageAsked.Add(1), s.Scope.Now()
	s.usageInFlight.Add(1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		snaps, err := cl.UsageSnapshot(ctx, force)
		s.Scope.Post(func() {
			defer s.usageInFlight.Add(-1)
			// Requests overlap (connecting, opening Usage, the Refresh button), and their answers can land out of order.
			// An answer of a host the app has left is about another computer's accounts.
			if err != nil || asked < s.usageShown || s.Client() != cl {
				return
			}
			s.usageShown, s.usageReadAt = asked, askedAt
			s.UsageSnapshots.Set(snaps)
		})
	}()
}

// UsageRefreshing reports whether a RefreshUsage request has not been answered yet.
func (s *AppState) UsageRefreshing() bool { return s.usageInFlight.Load() > 0 }

// RefreshWorkflows loads saved YAML workflows and recent execution runs.
func (s *AppState) RefreshWorkflows() {
	cl := s.Client()
	if cl == nil {
		return
	}
	s.mu.Lock()
	s.workflowsSeq++
	seq, runMark := s.workflowsSeq, s.workflowRunSeq
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		wfs, wfsErr := cl.ListWorkflows(ctx)
		runs, runsErr := cl.ListWorkflowRuns(ctx, "", 30)
		s.Scope.Post(func() {
			// An answer of a host the app has left is about another computer's workflows.
			if s.Client() != cl {
				return
			}
			s.mu.Lock()
			latest := seq == s.workflowsSeq
			newer := map[string]bool{}
			for id, at := range s.workflowRunAt {
				switch {
				case at > runMark:
					newer[id] = true
				case latest && runsErr == nil:
					// The loaded list already carries this state.
					delete(s.workflowRunAt, id)
				}
			}
			s.mu.Unlock()
			if !latest {
				return
			}
			if wfsErr == nil {
				s.Workflows.Set(wfs)
			}
			if runsErr == nil {
				s.WorkflowRuns.Set(mergeLoadedWorkflowRuns(runs, s.WorkflowRuns.GetUntracked(), newer))
			}
		})
	}()
}

// mergeLoadedWorkflowRuns is the run list loaded from the daemon with the runs in current that newer names kept as they are: a run pushed or started while the list loaded is newer than the loaded copy, or missing from it.
func mergeLoadedWorkflowRuns(loaded, current []protocol.WorkflowRun, newer map[string]bool) []protocol.WorkflowRun {
	merged := slices.Clone(loaded)
	for _, cur := range current {
		if !newer[cur.ID] {
			continue
		}
		if i := slices.IndexFunc(merged, func(r protocol.WorkflowRun) bool { return r.ID == cur.ID }); i >= 0 {
			merged[i] = cur
		} else {
			merged = append([]protocol.WorkflowRun{cur}, merged...)
		}
	}
	return merged
}

// RefreshTunnelsAndHub loads tunnel states, hub hosts, push devices, and speech status. It may be called from any goroutine (daemon events and action goroutines call it); the selected workspace is read on the graph goroutine through Scope.Post.
func (s *AppState) RefreshTunnelsAndHub() {
	s.Scope.Post(s.refreshTunnelsAndHub)
}

func (s *AppState) refreshTunnelsAndHub() {
	cl := s.Client()
	if cl == nil {
		return
	}
	skillsCwd := s.selectedWorkspaceCwdUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		tuns, tunsErr := cl.TunnelStatus(ctx)
		hosts, hostsErr := cl.ListHubHosts(ctx)
		devs, devsErr := cl.ListPushDevices(ctx)
		sp, spErr := cl.SpeechStatus(ctx)
		profs, profsErr := cl.ListProfiles(ctx)
		skills, skillsErr := cl.ListSkills(ctx, skillsCwd)
		s.Scope.Post(func() {
			// An answer of a host the app has left is about another computer.
			if s.Client() != cl {
				return
			}
			if tunsErr == nil {
				s.Tunnels.Set(tuns)
			}
			if hostsErr == nil {
				s.HubHosts.Set(hosts)
			}
			if devsErr == nil {
				s.PushDevices.Set(devs)
			}
			if spErr == nil {
				s.SpeechStatus.Set(sp)
			}
			if profsErr == nil {
				s.Profiles.Set(profs)
				if !slices.ContainsFunc(profs, func(p protocol.SessionProfile) bool { return p.ID == s.SelectedProfileID.GetUntracked() }) {
					s.SelectedProfileID.Set("")
				}
			}
			if skillsErr == nil {
				s.Skills.Set(skills)
			}
		})
	}()
}

// UpsertWorkflowRun inserts or updates a live workflow run from daemon push events.
func (s *AppState) UpsertWorkflowRun(run protocol.WorkflowRun) {
	s.mu.Lock()
	s.workflowRunSeq++
	if s.workflowRunAt == nil {
		s.workflowRunAt = map[string]uint64{}
	}
	s.workflowRunAt[run.ID] = s.workflowRunSeq
	s.mu.Unlock()
	s.WorkflowRuns.Update(func(list []protocol.WorkflowRun) []protocol.WorkflowRun {
		out := append([]protocol.WorkflowRun(nil), list...)
		for i := range out {
			if out[i].ID == run.ID {
				out[i] = run
				return out
			}
		}
		return append([]protocol.WorkflowRun{run}, out...)
	})
}

// ToggleVoiceDictation stops the current microphone owner before routing new recordings.
func (s *AppState) ToggleVoiceDictation(cx *core.Scope) {
	s.mu.Lock()
	hasMic := s.micStream != nil
	s.mu.Unlock()
	if hasMic {
		s.ToggleServerMicDictation()
		return
	}

	if s.VoiceRecording.GetUntracked() {
		if s.Speech.stopLocal != nil {
			s.Speech.stopLocal(true)
			return
		}
		s.mu.Lock()
		sess := s.speechSession
		s.speechSession = nil
		s.mu.Unlock()
		if sess != nil {
			sess.Stop()
		}
		s.VoiceRecording.Set(false)
		s.VoiceLiveTranscript.Set("")
		return
	}

	switch s.DictationEngine.GetUntracked() {
	case DictationServer:
		s.ToggleServerMicDictation()
		return
	case DictationLocal:
		if s.Speech.startLocal != nil {
			s.Speech.startLocal()
		} else {
			s.NotifyError(locales.VoiceLocalUnavailable(cx))
		}
		return
	}
	draft := s.newDictationDraft()
	sess, err := cx.StartSpeech(core.SpeechOptions{
		Interim: true,
		OnResult: func(text string, final bool) {
			if !draft.live() {
				return
			}
			s.VoiceLiveTranscript.Set(text)
			added := draft.write(text)
			if final {
				s.VoiceRecording.Set(false)
				s.VoiceLiveTranscript.Set("")
				if s.VoiceModeEnabled.GetUntracked() && added != "" {
					s.SendPrompt(s.ComposerDraft.GetUntracked())
				}
			}
		},
		OnEnd: func(text string, err error) {
			s.VoiceRecording.Set(false)
			s.VoiceLiveTranscript.Set("")
			if err != nil {
				s.NotifyError(err.Error())
			}
		},
	})
	if err != nil {
		// Fall back to microphone capture + server Whisper STT if configured.
		sp := s.SpeechStatus.GetUntracked()
		if sp.STTProvider == "openai" || sp.STTProvider == "whisper-cli" {
			s.ToggleServerMicDictation()
			return
		}
		s.VoiceRecording.Set(true)
		s.NotifyInfo(locales.VoiceDictationFallback(s.Scope))
		return
	}
	s.mu.Lock()
	s.speechSession = sess
	s.mu.Unlock()
	s.VoiceRecording.Set(true)
	s.NotifyInfo(locales.VoiceListeningToast(s.Scope))
}

// SpeakText asks the daemon TTS engine (OpenAI TTS / macOS say / espeak) to speak text aloud,
// playing returned WAV audio through NSGo's cross-platform audio.Output.
func (s *AppState) SpeakText(text string) {
	cl := s.Client()
	if cl == nil || strings.TrimSpace(text) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := cl.SpeechSynthesize(ctx, protocol.SpeechSynthesizeRequest{Text: text})
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		if res.AudioBase64 != "" {
			wavBytes, derr := base64.StdEncoding.DecodeString(res.AudioBase64)
			if derr != nil {
				s.Scope.Post(func() { s.NotifyError(locales.VoiceAudioInvalid(s.Scope, derr.Error())) })
				return
			}
			s.Scope.Post(func() {
				if perr := s.PlayWAVBytes(wavBytes); perr != nil {
					s.NotifyError(locales.VoicePlaybackFailed(s.Scope, perr.Error()))
				}
			})
		}
	}()
}

// OpenFileLink resolves a file path (optionally with :line suffix) from an assistant message and opens it in the Editor.
func (s *AppState) OpenFileLink(rawPath string) {
	ws := s.SelectedWorkspace()
	if ws == nil || strings.TrimSpace(rawPath) == "" {
		return
	}
	clean := strings.TrimSpace(rawPath)
	clean = strings.TrimPrefix(clean, "file://")
	if idx := strings.IndexByte(clean, '#'); idx >= 0 {
		clean = clean[:idx]
	}
	// Strip trailing :line or :line:col suffix
	if parts := strings.Split(clean, ":"); len(parts) >= 2 {
		if _, err := filepath.Match("[0-9]*", parts[1]); err == nil && len(parts[1]) > 0 && parts[1][0] >= '0' && parts[1][0] <= '9' {
			clean = parts[0]
		}
	}
	if filepath.IsAbs(clean) {
		if rel, err := filepath.Rel(ws.Cwd, clean); err == nil && !strings.HasPrefix(rel, "..") {
			clean = rel
		}
	}
	clean = filepath.ToSlash(strings.TrimPrefix(clean, "./"))
	s.OpenFile(clean)
}

// CreateOrUpdateLabel creates or updates a colored workspace label on the daemon.
func (s *AppState) CreateOrUpdateLabel(id, name, color string) {
	cl := s.Client()
	if cl == nil || strings.TrimSpace(name) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		lbl, err := cl.SaveLabel(ctx, protocol.WorkspaceLabel{ID: id, Name: strings.TrimSpace(name), Color: color})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertLabel(lbl)
		})
	}()
}

// ToggleWorkspaceLabel assigns or removes a label on a workspace.
func (s *AppState) ToggleWorkspaceLabel(workspaceID, labelID string, assigned bool) {
	cl := s.Client()
	if cl == nil {
		return
	}
	var current []string
	for _, w := range s.Workspaces.GetUntracked() {
		if w.ID == workspaceID {
			current = append(current, w.LabelIDs...)
			break
		}
	}
	next := make([]string, 0, len(current)+1)
	seen := false
	for _, id := range current {
		if id == labelID {
			seen = true
			if assigned {
				next = append(next, id)
			}
			continue
		}
		next = append(next, id)
	}
	if assigned && !seen {
		next = append(next, labelID)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		ws, err := cl.AssignLabels(ctx, workspaceID, next)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertWorkspace(ws)
		})
	}()
}

// DeleteLabel removes a workspace label from the daemon.
func (s *AppState) DeleteLabel(labelID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := cl.DeleteLabel(ctx, labelID); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.Labels.Update(func(list []protocol.WorkspaceLabel) []protocol.WorkspaceLabel {
				next := make([]protocol.WorkspaceLabel, 0, len(list))
				for _, l := range list {
					if l.ID != labelID {
						next = append(next, l)
					}
				}
				return next
			})
			if s.SelectedLabelID.GetUntracked() == labelID {
				s.SelectedLabelID.Set("")
			}
		})
	}()
}

// AnswerQuestion sends a structured question or plan approval response back to a paused session; a session of another host, which Home lists beside the active host's, hears it through that host.
func (s *AppState) AnswerQuestion(req protocol.QuestionAnswerRequest) {
	if h, ok := s.remoteHostOf(req.SessionID); ok {
		s.clearQuestionDraft(req.QuestionID)
		s.routeToRemote(h, protocol.MsgSessionQuestionAnswerReq, req, func(a *protocol.SessionSnapshot) {
			a.PendingQuestions = slices.DeleteFunc(slices.Clone(a.PendingQuestions), func(q protocol.SessionQuestionRequest) bool { return q.ID == req.QuestionID })
		}, req.SessionID)
		return
	}
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.AnswerQuestion(ctx, req); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() { s.clearQuestionDraft(req.QuestionID) })
	}()
}

// RewindSessionWithMode rewinds conversation, files (via git checkpoint), or both back to toSeq.
func (s *AppState) RewindSessionWithMode(sessionID string, toSeq int64, mode string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	// Rewinding the conversation at a prompt removes that prompt; like Paseo, hand its text back to the composer so it can be edited and resent.
	restoreDraft := ""
	if target := s.RewindTargetRow.GetUntracked(); target != nil && target.Sequence == toSeq && mode != "files" && target.Item.Type == protocol.TimelineUserMessage {
		restoreDraft = strings.TrimPrefix(target.Item.Text, "[Steer] ")
	}
	go func() {
		// A native provider rewind starts the provider's own tooling and git may have many files to write, so it gets longer than a plain request.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if _, err := cl.RewindSession(ctx, protocol.RewindSessionRequest{
			SessionID:   sessionID,
			ToSequence:  toSeq,
			RewindFiles: mode == "files" || mode == "both",
			Mode:        mode,
		}); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.LoadTimeline(sessionID)
		s.Scope.Post(func() {
			if ws := s.SelectedWorkspace(); ws != nil {
				s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			}
			s.RewindTargetRow.Set(nil)
			if restoreDraft != "" && s.SelectedSessionID.GetUntracked() == sessionID && strings.TrimSpace(s.ComposerDraft.GetUntracked()) == "" {
				s.ComposerDraft.Set(restoreDraft)
			}
			s.NotifyInfo(rewindDoneMessage(s.Scope, mode))
		})
	}()
}

// rewindDoneMessage names what a rewind in mode ("conversation", "files" or "both") restored.
func rewindDoneMessage(cx *core.Scope, mode string) string {
	switch mode {
	case "conversation":
		return locales.RewindDoneConversation(cx)
	case "files":
		return locales.RewindDoneFiles(cx)
	default:
		return locales.RewindDoneBoth(cx)
	}
}

// SubagentsOf returns all child subagents spawned by parentSessionID.
func (s *AppState) SubagentsOf(parentSessionID string) []protocol.SessionSnapshot {
	if parentSessionID == "" {
		return nil
	}
	var out []protocol.SessionSnapshot
	for _, a := range s.Sessions.Get() {
		if a.ParentSessionID == parentSessionID {
			out = append(out, a)
		}
	}
	return out
}

// ConnectToHubHost switches the active live connection to a registered Hub ConnectedHost.
func (s *AppState) ConnectToHubHost(h protocol.ConnectedHost) {
	s.ConnectHost(hubHostEntry(h))
	s.NotifyInfo(locales.HostSwitched(s.Scope, h.Name))
}

// hubHostEntry is the host entry the app connects to a registered Hub ConnectedHost with: its WebSocket, ssh:// or anytls:// URL, empty when it was only saved with a relay address.
func hubHostEntry(h protocol.ConnectedHost) HostEntry {
	wsURL := strings.TrimSpace(h.URL)
	if t, err := anytls.ParseURI(wsURL); err == nil {
		return HostEntry{ID: h.ID, Name: h.Name, URL: anytls.Redact(wsURL), Token: h.AuthToken, Transport: HostTransportAnyTLS, TunnelPassword: t.Password}
	}
	if strings.HasPrefix(wsURL, "http://") {
		wsURL = "ws://" + strings.TrimPrefix(wsURL, "http://")
	} else if strings.HasPrefix(wsURL, "https://") {
		wsURL = "wss://" + strings.TrimPrefix(wsURL, "https://")
	}
	if wsURL != "" && !strings.HasPrefix(wsURL, "ssh://") && !strings.HasSuffix(wsURL, "/ws") {
		wsURL = strings.TrimRight(wsURL, "/") + "/ws"
	}
	return HostEntry{
		ID:    h.ID,
		Name:  h.Name,
		URL:   wsURL,
		Token: h.AuthToken,
	}
}
