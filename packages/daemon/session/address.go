//go:build !js

package session

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Group addresses an orchestrating session can send to; each resolves among the caller's own non-archived children.
const (
	AddressChildren        = "@children"
	AddressIdle            = "@idle"
	AddressWorkspacePrefix = "@workspace:"
)

// IsGroupAddress reports whether a session ID field holds a group address rather than a session ID.
func IsGroupAddress(addr string) bool {
	return strings.HasPrefix(strings.TrimSpace(addr), "@")
}

// ResolveGroupAddress expands a group address into callerID's matching children, ordered by creation: @children (all), @idle (not running a turn), @workspace:<id> (in that workspace) or @<provider> (of that provider). An address that matches nothing is an error, so a typo never silently drops a message.
func (m *Manager) ResolveGroupAddress(callerID, addr string) ([]protocol.SessionSnapshot, error) {
	addr = strings.TrimSpace(addr)
	if callerID == "" {
		return nil, errors.New("group addresses resolve among your children and need a session caller")
	}
	var match func(protocol.SessionSnapshot) bool
	switch {
	case addr == AddressChildren:
		match = func(protocol.SessionSnapshot) bool { return true }
	case addr == AddressIdle:
		match = func(a protocol.SessionSnapshot) bool {
			return a.Status != protocol.SessionStatusRunning && a.Status != protocol.SessionStatusInitializing && a.Status != protocol.SessionStatusClosed
		}
	case strings.HasPrefix(addr, AddressWorkspacePrefix) && len(addr) > len(AddressWorkspacePrefix):
		ws := strings.TrimPrefix(addr, AddressWorkspacePrefix)
		match = func(a protocol.SessionSnapshot) bool { return a.WorkspaceID == ws }
	case len(addr) > 1 && !strings.ContainsAny(addr[1:], "@: "):
		provider := addr[1:]
		match = func(a protocol.SessionSnapshot) bool { return a.Provider == provider }
	default:
		return nil, fmt.Errorf("unknown group address %q (want @children, @idle, @<provider> or @workspace:<id>)", addr)
	}
	var out []protocol.SessionSnapshot
	for _, a := range m.ListSubagents(callerID) {
		if match(a) {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s matches none of your children", addr)
	}
	slices.SortFunc(out, func(a, b protocol.SessionSnapshot) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}
