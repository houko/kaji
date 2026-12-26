//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/speech"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// voiceSessionRole is the VoiceSessionLabel value of the voice-mode orchestration session.
const voiceSessionRole = "orchestrator"

// voiceSessionSystemPrompt adapts Paseo's voice-mode instructions (voice-config.ts) to Kaji, where the client speaks the session's final reply aloud instead of exposing a speak tool.
const voiceSessionSystemPrompt = "Kaji voice mode is on. You are the Kaji voice assistant. The user talks to you through speech and hears your final reply read aloud; they cannot see tool calls. Treat user input as transcribed speech. If the intent is clear, proceed without extra confirmation. If the transcription seems incomplete, cut off, ambiguous, or may contain a non-obvious mistake or misspelling, ask a short clarifying question before acting. When the Kaji session tools are available, use them to launch, message, and inspect coding agents on the user's behalf. Reply in concise plain language suitable for speech: no markdown, code blocks, tables, or long lists."

// callCredential is the EveryAPI account that voice calls use, the one the everyapi CLI on this computer is signed in to.
func callCredential(ctx context.Context) (speech.Credential, error) {
	base, key, err := cloud.NewEveryAPI().Credential(ctx)
	if err != nil {
		return speech.Credential{}, err
	}
	if key == "" {
		return speech.Credential{}, errors.New("the everyapi CLI is not signed in; run everyapi auth login on the daemon's computer")
	}
	return speech.Credential{BaseURL: base, Key: key}, nil
}

// voiceSessionMu serializes voice session creation so concurrent ensure calls never create two sessions.
var voiceSessionMu sync.Mutex

// handleSpeechStreamRPC serves streaming dictation, local speech model management, and the voice-mode orchestration session.
func (d *Daemon) handleSpeechStreamRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgDictationStartReq:
		var req protocol.DictationStartRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDictationStartResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.speech.StartDictation(client.id, req, d.dictationEmitter(client))
		d.trackDictationOwner(client)
		d.sendSessionReply(client, protocol.MsgDictationStartResp, sm.RequestID, res, err)
		return true

	case protocol.MsgDictationChunk:
		var msg protocol.DictationChunkMessage
		if err := json.Unmarshal(sm.Data, &msg); err != nil {
			return true
		}
		if !d.speech.Dictation().Chunk(msg) {
			// Chunks keep arriving for a stream the daemon already dropped; the failure that dropped it was reported where it happened.
			d.dictationEmitter(client)(protocol.DictationStreamEvent{DictationID: msg.DictationID, Kind: protocol.DictationEventError, Error: "Dictation stream not started", Retryable: true})
		}
		return true

	case protocol.MsgDictationFinishReq:
		var req protocol.DictationFinishRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDictationFinishResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.speech.Dictation().Finish(req)
		d.sendSessionReply(client, protocol.MsgDictationFinishResp, sm.RequestID, res, err)
		return true

	case protocol.MsgDictationCancel:
		var msg protocol.DictationCancelMessage
		if err := json.Unmarshal(sm.Data, &msg); err == nil {
			d.speech.Dictation().Cancel(msg.DictationID)
		}
		return true

	case protocol.MsgSpeechLocalModelsListReq:
		list, err := d.speech.ListLocalModels()
		d.sendSessionReply(client, protocol.MsgSpeechLocalModelsListResp, sm.RequestID, list, err)
		return true

	case protocol.MsgSpeechLocalModelsDownloadReq:
		var req protocol.LocalSpeechModelRequest
		_ = json.Unmarshal(sm.Data, &req)
		err := d.speech.DownloadLocalModel(req.ModelID)
		d.sendSessionReply(client, protocol.MsgSpeechLocalModelsDownloadResp, sm.RequestID, rawJSONOKTrue, err)
		return true

	case protocol.MsgSpeechLocalModelsDeleteReq:
		var req protocol.LocalSpeechModelRequest
		_ = json.Unmarshal(sm.Data, &req)
		err := d.speech.DeleteLocalModel(req.ModelID)
		d.sendSessionReply(client, protocol.MsgSpeechLocalModelsDeleteResp, sm.RequestID, rawJSONOKTrue, err)
		return true

	case protocol.MsgVoiceSessionEnsureReq:
		var req protocol.VoiceSessionEnsureRequest
		_ = json.Unmarshal(sm.Data, &req)
		ag, err := d.ensureVoiceSession(req)
		d.sendSessionReply(client, protocol.MsgVoiceSessionEnsureResp, sm.RequestID, ag, err)
		return true
	}
	return false
}

func (d *Daemon) dictationEmitter(client *wsClient) func(protocol.DictationStreamEvent) {
	return func(ev protocol.DictationStreamEvent) {
		d.sendSessionReply(client, protocol.MsgDictationStreamEvent, "", ev, nil)
	}
}

// trackDictationOwner drops the client's dictation streams when its connection closes, or now if it closed while one was starting.
func (d *Daemon) trackDictationOwner(client *wsClient) {
	owner := client.id
	dict := d.speech.Dictation()
	client.mu.Lock()
	gone := client.closed
	if !gone {
		client.termDetach["dictation"] = func() { dict.CancelOwner(owner) }
	}
	client.mu.Unlock()
	if gone {
		dict.CancelOwner(owner)
	}
}

// ensureVoiceSession returns the workspace's voice-mode orchestration session, creating it on the configured voice LLM provider when missing.
func (d *Daemon) ensureVoiceSession(req protocol.VoiceSessionEnsureRequest) (protocol.SessionSnapshot, error) {
	cwd := strings.TrimSpace(req.Cwd)
	if req.WorkspaceID != "" {
		ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
		if err != nil {
			return protocol.SessionSnapshot{}, err
		}
		if !ok {
			return protocol.SessionSnapshot{}, errors.New("workspace not found")
		}
		cwd = ws.Cwd
	}
	if cwd == "" {
		return protocol.SessionSnapshot{}, errors.New("workspaceId or cwd is required")
	}

	voiceSessionMu.Lock()
	defer voiceSessionMu.Unlock()
	for _, a := range d.sessions.List(req.WorkspaceID, false) {
		if a.Labels[protocol.VoiceSessionLabel] == voiceSessionRole && a.Cwd == cwd {
			return a, nil
		}
	}

	cfg := d.cfgMgr.Config()
	provider, model := cfg.DefaultProvider, cfg.DefaultModel
	if vm := cfg.Speech.VoiceMode; vm != nil && vm.LLM != nil && strings.TrimSpace(vm.LLM.Provider) != "" {
		provider, model = strings.TrimSpace(vm.LLM.Provider), strings.TrimSpace(vm.LLM.Model)
	}
	mcpServers := map[string]protocol.McpServerConfig{
		"kaji": {Type: "http", URL: "http://" + loopbackAddr(d.listenAddr) + session.KajiMCPPath},
	}
	return d.sessions.Create(protocol.CreateSessionRequest{
		WorkspaceID: req.WorkspaceID,
		Cwd:         cwd,
		Config: protocol.SessionConfig{
			Provider:        provider,
			Model:           model,
			Title:           "Voice assistant",
			SystemPrompt:    voiceSessionSystemPrompt,
			McpServers:      mcpServers,
			InjectKajiTools: true,
			Labels:          map[string]string{protocol.VoiceSessionLabel: voiceSessionRole},
		},
	})
}
