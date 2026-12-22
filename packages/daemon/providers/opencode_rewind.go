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

// RewindConversation reverts an OpenCode session at the first removed prompt with POST /session/:id/revert, as Paseo's providers/opencode/rewind.ts does. OpenCode's revert always restores the files that turn changed as well, so it only applies to rewinds of both conversation and files; a conversation-only rewind reports ErrRewindUnsupported. The session keeps its id: OpenCode drops the reverted messages for good at the next prompt.
func (o *OpenCodeProvider) RewindConversation(ctx context.Context, req RewindRequest) (*protocol.AgentPersistenceHandle, error) {
	if req.Mode != "both" || req.Session == nil || strings.TrimSpace(req.Session.SessionID) == "" {
		return nil, ErrRewindUnsupported
	}
	if req.DropTurns <= 0 {
		return req.Session, nil
	}
	if o.isV2(ctx, req.Launch) {
		return nil, ErrRewindUnsupported
	}
	baseURL, release, err := o.ensureServer(ctx, req.Launch)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := revertOpenCodeSession(ctx, o.httpCli, baseURL, req.Session.SessionID, req.Cwd, req.DropTurns, req.TargetText); err != nil {
		return nil, err
	}
	return req.Session, nil
}

type openCodeSessionMessage struct {
	Info struct {
		ID   string `json:"id"`
		Role string `json:"role"`
	} `json:"info"`
	Parts []struct {
		Type      string `json:"type"`
		Text      string `json:"text"`
		Synthetic bool   `json:"synthetic"`
	} `json:"parts"`
}

func revertOpenCodeSession(ctx context.Context, hc *http.Client, baseURL, sessionID, cwd string, dropTurns int, targetText string) error {
	dirQuery := ""
	if cwd != "" {
		dirQuery = "?directory=" + url.QueryEscape(cwd)
	}
	sessionURL := baseURL + "/session/" + url.PathEscape(sessionID)

	listReq, err := http.NewRequestWithContext(ctx, http.MethodGet, sessionURL+"/message"+dirQuery, nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(listReq)
	if err != nil {
		return err
	}
	var messages []openCodeSessionMessage
	decodeErr := json.NewDecoder(resp.Body).Decode(&messages)
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("opencode list messages HTTP %d", resp.StatusCode)
	}
	if decodeErr != nil {
		return fmt.Errorf("opencode list messages: %w", decodeErr)
	}

	var users []openCodeSessionMessage
	for _, m := range messages {
		if m.Info.Role == "user" {
			users = append(users, m)
		}
	}
	if dropTurns > len(users) {
		return fmt.Errorf("opencode session has %d prompts, cannot drop %d", len(users), dropTurns)
	}
	target := users[len(users)-dropTurns]
	var text []string
	for _, p := range target.Parts {
		if p.Type == "text" && !p.Synthetic {
			text = append(text, p.Text)
		}
	}
	if !promptMatchesTarget(strings.Join(text, "\n"), targetText) {
		return errors.New("opencode session prompt does not match the rewind target")
	}

	body, _ := json.Marshal(map[string]any{"messageID": target.Info.ID})
	revertReq, err := http.NewRequestWithContext(ctx, http.MethodPost, sessionURL+"/revert"+dirQuery, bytes.NewReader(body))
	if err != nil {
		return err
	}
	revertReq.Header.Set("Content-Type", "application/json")
	resp, err = hc.Do(revertReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("opencode revert HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}
