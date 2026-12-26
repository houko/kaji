//go:build !js

package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RewindConversation forks the Claude Code session at the first removed prompt, mirroring the Agent SDK's forkSession(upToMessageId): the transcript entries before that prompt are copied into a new session file beside the original, under a new session id. The original transcript is left untouched, so `claude --resume <old id>` still recovers it.
func (c *ClaudeProvider) RewindConversation(ctx context.Context, req RewindRequest) (*protocol.SessionPersistenceHandle, error) {
	if req.ProviderSession == nil || strings.TrimSpace(req.ProviderSession.ProviderSessionID) == "" {
		return nil, ErrRewindUnsupported
	}
	if req.DropTurns <= 0 {
		return req.ProviderSession, nil
	}
	transcript := findFileByName(filepath.Join(claudeConfigDir(req.Launch), "projects"), req.ProviderSession.ProviderSessionID+".jsonl")
	if transcript == "" {
		return nil, fmt.Errorf("claude transcript for session %s not found", req.ProviderSession.ProviderSessionID)
	}
	newID, err := forkClaudeTranscript(transcript, req.DropTurns, req.TargetText)
	if err != nil {
		return nil, err
	}
	return &protocol.SessionPersistenceHandle{Provider: "claude", ProviderSessionID: newID}, nil
}

// forkClaudeTranscript writes a copy of transcriptPath that ends right before the dropTurns-th prompt from the end, and returns the new session id.
func forkClaudeTranscript(transcriptPath string, dropTurns int, targetText string) (string, error) {
	raw, err := os.ReadFile(transcriptPath)
	if err != nil {
		return "", err
	}
	type entry struct {
		line   []byte
		parsed map[string]any
	}
	var entries []entry
	var prompts []int
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		e := entry{line: append([]byte(nil), line...)}
		// A line that is not JSON is copied as is, as Claude Code's own reader skips it.
		if decodeJSONPreservingNumbers(line, &e.parsed) == nil {
			if _, ok := claudePromptText(e.parsed); ok {
				prompts = append(prompts, len(entries))
			}
		}
		entries = append(entries, e)
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	if dropTurns > len(prompts) {
		return "", fmt.Errorf("claude session has %d prompts, cannot drop %d", len(prompts), dropTurns)
	}
	cut := prompts[len(prompts)-dropTurns]
	if text, _ := claudePromptText(entries[cut].parsed); !promptMatchesTarget(text, targetText) {
		return "", errors.New("claude transcript prompt does not match the rewind target")
	}

	kept := make(map[string]bool, cut)
	for _, e := range entries[:cut] {
		if id, _ := e.parsed["uuid"].(string); id != "" {
			kept[id] = true
		}
	}
	newID := uuid.NewString()
	var out bytes.Buffer
	for _, e := range entries[:cut] {
		if e.parsed == nil {
			out.Write(e.line)
			out.WriteByte('\n')
			continue
		}
		// A summary names the leaf it summarizes; one whose leaf was cut away would title the fork after removed turns.
		if firstString(e.parsed, "type") == "summary" {
			if leaf := firstString(e.parsed, "leafUuid"); leaf != "" && !kept[leaf] {
				continue
			}
		}
		if _, ok := e.parsed["sessionId"]; ok {
			e.parsed["sessionId"] = newID
		}
		// Encoder.Encode ends each entry with the newline JSONL needs.
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(e.parsed); err != nil {
			return "", err
		}
	}
	dst := filepath.Join(filepath.Dir(transcriptPath), newID+".jsonl")
	if err := os.WriteFile(dst, out.Bytes(), 0o600); err != nil {
		return "", err
	}
	return newID, nil
}

// claudeAside reports a transcript entry that is not part of the conversation: a note to the model, a compaction summary or what a subagent said.
func claudeAside(e map[string]any) bool {
	for _, flag := range []string{"isMeta", "isSidechain", "isCompactSummary"} {
		if v, _ := e[flag].(bool); v {
			return true
		}
	}
	return false
}

// claudePromptText returns the text of a transcript entry that is a prompt the user (or Kaji on their behalf) sent, as opposed to tool results, meta entries, compaction summaries and subagent sidechains.
func claudePromptText(e map[string]any) (string, bool) {
	if e == nil || firstString(e, "type") != "user" {
		return "", false
	}
	if claudeAside(e) {
		return "", false
	}
	msg, _ := e["message"].(map[string]any)
	if msg == nil {
		return "", false
	}
	switch content := msg["content"].(type) {
	case string:
		text := strings.TrimSpace(content)
		return text, text != ""
	case []any:
		var parts []string
		for _, rawBlock := range content {
			block, ok := rawBlock.(map[string]any)
			if !ok {
				continue
			}
			switch firstString(block, "type") {
			case "tool_result":
				return "", false
			case "text":
				if t := strings.TrimSpace(firstString(block, "text")); t != "" {
					parts = append(parts, t)
				}
			}
		}
		text := strings.Join(parts, "\n")
		return text, text != ""
	}
	return "", false
}

// decodeJSONPreservingNumbers decodes like json.Unmarshal but keeps numbers as json.Number, so re-encoding a transcript entry does not change how its numbers are written.
func decodeJSONPreservingNumbers(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}
