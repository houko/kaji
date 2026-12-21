//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// voiceAgentRole is the VoiceAgentLabel value of the voice-mode orchestration agent.
const voiceAgentRole = "orchestrator"

// voiceAgentSystemPrompt adapts Paseo's voice-mode instructions (voice-config.ts) to Kaji, where the client speaks the agent's final reply aloud instead of exposing a speak tool.
const voiceAgentSystemPrompt = "Kaji voice mode is on. You are the Kaji voice assistant. The user talks to you through speech and hears your final reply read aloud; they cannot see tool calls. Treat user input as transcribed speech. If the intent is clear, proceed without extra confirmation. If the transcription seems incomplete, cut off, ambiguous, or may contain a non-obvious mistake or misspelling, ask a short clarifying question before acting. When the Kaji agent tools are available, use them to launch, message, and inspect coding agents on the user's behalf. Reply in concise plain language suitable for speech: no markdown, code blocks, tables, or long lists."

// voiceAgentMu serializes voice agent creation so concurrent ensure calls never create two agents.
var voiceAgentMu sync.Mutex

// handleSpeechStreamRPC serves streaming dictation, local speech model management, and the voice-mode orchestration agent.
func (d *Daemon) handleSpeechStreamRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgDictationStartReq:
		var req protocol.DictationStartRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDictationStartResp, sm.RequestID, nil, err)
			return true
		}
		d.trackDictationOwner(client)
		res, err := d.speech.StartDictation(client.id, req, d.dictationEmitter(client))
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
		d.sendSessionReply(client, protocol.MsgSpeechLocalModelsDownloadResp, sm.RequestID, map[string]bool{"ok": err == nil}, err)
		return true

	case protocol.MsgSpeechLocalModelsDeleteReq:
		var req protocol.LocalSpeechModelRequest
		_ = json.Unmarshal(sm.Data, &req)
		err := d.speech.DeleteLocalModel(req.ModelID)
		d.sendSessionReply(client, protocol.MsgSpeechLocalModelsDeleteResp, sm.RequestID, map[string]bool{"ok": err == nil}, err)
		return true

	case protocol.MsgVoiceAgentEnsureReq:
		var req protocol.VoiceAgentEnsureRequest
		_ = json.Unmarshal(sm.Data, &req)
		ag, err := d.ensureVoiceAgent(req)
		d.sendSessionReply(client, protocol.MsgVoiceAgentEnsureResp, sm.RequestID, ag, err)
		return true
	}
	return false
}

func (d *Daemon) dictationEmitter(client *wsClient) func(protocol.DictationStreamEvent) {
	return func(ev protocol.DictationStreamEvent) {
		d.sendSessionReply(client, protocol.MsgDictationStreamEvent, "", ev, nil)
	}
}

// trackDictationOwner drops the client's dictation streams when its connection closes.
func (d *Daemon) trackDictationOwner(client *wsClient) {
	owner := client.id
	dict := d.speech.Dictation()
	client.mu.Lock()
	if client.termDetach != nil {
		if _, ok := client.termDetach["dictation"]; !ok {
			client.termDetach["dictation"] = func() { dict.CancelOwner(owner) }
		}
	}
	client.mu.Unlock()
}

// ensureVoiceAgent returns the workspace's voice-mode orchestration agent, creating it on the configured voice LLM provider when missing.
func (d *Daemon) ensureVoiceAgent(req protocol.VoiceAgentEnsureRequest) (protocol.AgentSnapshot, error) {
	cwd := strings.TrimSpace(req.Cwd)
	if req.WorkspaceID != "" {
		ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
		if err != nil {
			return protocol.AgentSnapshot{}, err
		}
		if !ok {
			return protocol.AgentSnapshot{}, errors.New("workspace not found")
		}
		cwd = ws.Cwd
	}
	if cwd == "" {
		return protocol.AgentSnapshot{}, errors.New("workspaceId or cwd is required")
	}

	voiceAgentMu.Lock()
	defer voiceAgentMu.Unlock()
	for _, a := range d.agents.List(req.WorkspaceID, false) {
		if a.Labels[protocol.VoiceAgentLabel] == voiceAgentRole && a.Cwd == cwd {
			return a, nil
		}
	}

	cfg := d.cfgMgr.Config()
	provider, model := cfg.DefaultProvider, cfg.DefaultModel
	if vm := cfg.Speech.VoiceMode; vm != nil && vm.LLM != nil && strings.TrimSpace(vm.LLM.Provider) != "" {
		provider, model = strings.TrimSpace(vm.LLM.Provider), strings.TrimSpace(vm.LLM.Model)
	}
	mcpServers := map[string]protocol.McpServerConfig{
		"kaji": {Type: "http", URL: "http://" + loopbackAddr(d.listenAddr) + agent.KajiMCPPath},
	}
	return d.agents.Create(protocol.CreateAgentRequest{
		WorkspaceID: req.WorkspaceID,
		Cwd:         cwd,
		Config: protocol.AgentConfig{
			Provider:        provider,
			Model:           model,
			Title:           "Voice assistant",
			SystemPrompt:    voiceAgentSystemPrompt,
			McpServers:      mcpServers,
			InjectKajiTools: true,
			Labels:          map[string]string{protocol.VoiceAgentLabel: voiceAgentRole},
		},
	})
}
