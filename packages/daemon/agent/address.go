//go:build !js

package agent

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Group addresses an orchestrating agent can send to; each resolves among the caller's own non-archived children.
const (
	AddressChildren        = "@children"
	AddressIdle            = "@idle"
	AddressWorkspacePrefix = "@workspace:"
)

// IsGroupAddress reports whether an agent ID field holds a group address rather than an agent ID.
func IsGroupAddress(addr string) bool {
	return strings.HasPrefix(strings.TrimSpace(addr), "@")
}

// ResolveGroupAddress expands a group address into callerID's matching children, ordered by creation: @children (all), @idle (not running a turn), @workspace:<id> (in that workspace) or @<provider> (of that provider). An address that matches nothing is an error, so a typo never silently drops a message.
func (m *Manager) ResolveGroupAddress(callerID, addr string) ([]protocol.AgentSnapshot, error) {
	addr = strings.TrimSpace(addr)
	if callerID == "" {
		return nil, errors.New("group addresses resolve among your children and need an agent caller")
	}
	var match func(protocol.AgentSnapshot) bool
	switch {
	case addr == AddressChildren:
		match = func(protocol.AgentSnapshot) bool { return true }
	case addr == AddressIdle:
		match = func(a protocol.AgentSnapshot) bool {
			return a.Status != protocol.AgentStatusRunning && a.Status != protocol.AgentStatusInitializing && a.Status != protocol.AgentStatusClosed
		}
	case strings.HasPrefix(addr, AddressWorkspacePrefix) && len(addr) > len(AddressWorkspacePrefix):
		ws := strings.TrimPrefix(addr, AddressWorkspacePrefix)
		match = func(a protocol.AgentSnapshot) bool { return a.WorkspaceID == ws }
	case len(addr) > 1 && !strings.ContainsAny(addr[1:], "@: "):
		provider := addr[1:]
		match = func(a protocol.AgentSnapshot) bool { return a.Provider == provider }
	default:
		return nil, fmt.Errorf("unknown group address %q (want @children, @idle, @<provider> or @workspace:<id>)", addr)
	}
	var out []protocol.AgentSnapshot
	for _, a := range m.ListSubagents(callerID) {
		if match(a) {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s matches none of your children", addr)
	}
	slices.SortFunc(out, func(a, b protocol.AgentSnapshot) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}
