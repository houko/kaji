//go:build !js

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Compact summarizes the agent's OpenCode session through the server's POST /session/{id}/summarize with the session's provider and model, which OpenCode answers once the compaction is done. It needs the HTTP server, so a launch forced onto the one-shot CLI cannot compact natively.
func (o *OpenCodeProvider) Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error) {
	if req.Resume == nil || req.Resume.SessionID == "" {
		return TurnResult{}, errors.New("this agent has no OpenCode session to compact yet")
	}
	if openCodeForcedCLI() || usesPluginLaunch(req.TurnRequest) {
		return TurnResult{}, ErrCompactionUnsupported
	}
	if o.isV2(ctx, req.Launch) {
		// OpenCode 2 compacts through its /compact command and answers the prompt once the summary is stored.
		turn := req.TurnRequest
		turn.Launch = openCodeACPLaunch(turn.Launch)
		turn.Prompt = compactCommand(req.Instructions)
		turn.SystemPrompt = ""
		return o.acp.RunTurn(ctx, turn, sink)
	}
	baseURL, release, err := o.ensureServer(ctx, req.Launch)
	if err != nil {
		return TurnResult{}, err
	}
	defer release()
	sessionID := req.Resume.SessionID
	result := TurnResult{Persistence: &protocol.AgentPersistenceHandle{Provider: "opencode", SessionID: sessionID}}
	providerID, modelID, ok := opencodeModelRef(req.Model)
	if !ok {
		if providerID, modelID, err = o.sessionModel(ctx, baseURL, sessionID, req.Cwd); err != nil {
			return result, err
		}
	}
	body, _ := json.Marshal(map[string]string{"providerID": providerID, "modelID": modelID})
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, opencodeSessionURL(baseURL, sessionID, "/summarize", req.Cwd), bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	// Summarizing runs a model call, which outlasts the shared client's timeout; ctx bounds it instead.
	resp, err := (&http.Client{}).Do(httpReq)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return result, fmt.Errorf("opencode summarize HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return result, nil
}

// opencodeModelRef splits an OpenCode "provider/model" id.
func opencodeModelRef(model string) (string, string, bool) {
	parts := strings.SplitN(model, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// sessionModel finds the provider and model of the session's latest assistant message (GET /session/{id}/message), for an agent on OpenCode's default model.
func (o *OpenCodeProvider) sessionModel(ctx context.Context, baseURL, sessionID, cwd string) (string, string, error) {
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, opencodeSessionURL(baseURL, sessionID, "/message", cwd), nil)
	resp, err := o.httpCli.Do(httpReq)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("opencode session messages HTTP %d", resp.StatusCode)
	}
	var messages []struct {
		Info struct {
			Role       string `json:"role"`
			ProviderID string `json:"providerID"`
			ModelID    string `json:"modelID"`
		} `json:"info"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&messages); err != nil {
		return "", "", fmt.Errorf("opencode session messages: %w", err)
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if info := messages[i].Info; info.Role == "assistant" && info.ProviderID != "" && info.ModelID != "" {
			return info.ProviderID, info.ModelID, nil
		}
	}
	return "", "", errors.New("the OpenCode session has no reply yet to compact")
}

// opencodeSessionURL is the server URL of a session route, scoped to the agent's directory.
func opencodeSessionURL(baseURL, sessionID, route, cwd string) string {
	u := baseURL + "/session/" + url.PathEscape(sessionID) + route
	if cwd != "" {
		u += "?directory=" + url.QueryEscape(cwd)
	}
	return u
}
