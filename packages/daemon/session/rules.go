//go:build !js

package session

import (
	"errors"
	"fmt"
	"html"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var ruleEnd = regexp.MustCompile(`(?i)</(\s*kaji-rule)`)

// ruleBlock is a task rule as the system prompt carries it: marked with its ID and version, so rules cannot run into each other. A closing tag in the rule's own text is escaped, so it cannot end the block early.
func ruleBlock(r protocol.AppliedRule) string {
	return fmt.Sprintf("<kaji-rule id=\"%s\" version=\"%d\">\n%s\n</kaji-rule>", html.EscapeString(r.ID), r.Version, ruleEnd.ReplaceAllString(r.Body, "&lt;/$1"))
}

// Brief is what sessionID was told at its start besides the task rules its snapshot lists: the rest of its system prompt, with the workspace's secrets masked, and the names of the MCP servers its turns get.
func (m *Manager) Brief(sessionID string) (protocol.SessionBrief, error) {
	snap, ok := m.Get(sessionID)
	if !ok {
		return protocol.SessionBrief{}, errors.New("session not found")
	}
	m.orch.mu.Lock()
	text := m.orch.launch[sessionID].SystemPrompt
	m.orch.mu.Unlock()
	for _, r := range snap.Rules {
		text = strings.Replace(text, ruleBlock(r), "", 1)
	}
	return protocol.SessionBrief{
		Instructions: m.redactorFor(snap.WorkspaceID).Redact(strings.TrimSpace(text)),
		McpServers:   slices.Sorted(maps.Keys(m.turnMcpServers(snap))),
	}, nil
}
