//go:build !js

package providers

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
)

// SessionLostError is a turn that did nothing because the agent no longer has the conversation it was asked to resume: its files were cleaned up, deleted or left on another machine. The caller starts a new conversation from Kaji's own history.
type SessionLostError struct {
	Message string
}

func (e *SessionLostError) Error() string { return e.Message }

// claudeSessionMissing is what Claude Code says about a --resume id it has no transcript for.
const claudeSessionMissing = "No conversation found with session ID"

// claudeLostSession turns the error result of a refused --resume into the turn's error. Claude Code reports it as a finished query without a reply, so the turn would otherwise look finished.
func claudeLostSession(ev map[string]any) error {
	if isErr, _ := ev["is_error"].(bool); !isErr {
		return nil
	}
	list, _ := ev["errors"].([]any)
	for _, e := range list {
		if msg, _ := e.(string); strings.HasPrefix(msg, claudeSessionMissing) {
			return &SessionLostError{Message: msg}
		}
	}
	return nil
}

// codexLostThread reports that thread/resume failed because Codex has no rollout file for the thread, or never could have one for that id.
func codexLostThread(err error) bool {
	var rpcErr *codexRPCError
	if !errors.As(err, &rpcErr) || rpcErr.method != "thread/resume" {
		return false
	}
	return strings.Contains(rpcErr.message, "no rollout found") || strings.Contains(rpcErr.message, "invalid session id")
}

// piSessionMissing is what Pi and OMP say about a --session they cannot find.
const piSessionMissing = "No session found matching"

// piLostSession reports a session file that is gone, since Pi starts an empty session at such a path without a word. A custom launch command may run Pi where this host cannot see its files.
func piLostSession(req TurnRequest) error {
	path := req.Resume.ProviderSessionID
	if !filepath.IsAbs(path) || len(req.Launch.Command) > 0 {
		return nil
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return &SessionLostError{Message: "The session file " + path + " no longer exists."}
}

const (
	rpcMethodNotFound = -32601
	acpAuthRequired   = -32000
)

func matchesACPLoginText(s string) bool {
	for i := 0; i < len(s); i++ {
		switch errLower(s[i]) {
		case 'a':
			if hasFoldPrefixAt(s, i, "auth") || hasFoldPrefixAt(s, i, "api key") {
				return true
			}
		case 'l':
			if hasFoldPrefixAt(s, i, "log") {
				j := i + 3
				if j < len(s) && s[j] == ' ' {
					j++
				}
				if hasFoldPrefixAt(s, j, "in") {
					return true
				}
			}
		case 's':
			if hasFoldPrefixAt(s, i, "sign") {
				j := i + 4
				if j < len(s) && s[j] == ' ' {
					j++
				}
				if hasFoldPrefixAt(s, j, "in") {
					return true
				}
			}
		case 'c':
			if hasFoldPrefixAt(s, i, "credential") {
				return true
			}
		}
	}
	return false
}

// acpCanReload reports whether the agent said in its initialize answer that it can reopen a session.
func acpCanReload(initResult json.RawMessage) bool {
	var init struct {
		AgentCapabilities struct {
			LoadSession bool `json:"loadSession"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initResult, &init)
	return init.AgentCapabilities.LoadSession || len(acpResumeMethods(initResult)) > 1
}

func acpUnknownMethod(err error) bool {
	var rpcErr *stdiorpc.Error
	return errors.As(err, &rpcErr) && rpcErr.Code == rpcMethodNotFound
}

// acpLostSession reports that an agent that can reopen sessions answered that it cannot reopen this one. Every agent words that differently (Gemini CLI says only "Internal error"), so any answer counts except a missing login and a failure that passes, which say nothing about the session.
func acpLostSession(err error) bool {
	var rpcErr *stdiorpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code == acpAuthRequired {
		return false
	}
	return !matchesACPLoginText(rpcErr.Message) && !IsPassingError(rpcErr.Error())
}
