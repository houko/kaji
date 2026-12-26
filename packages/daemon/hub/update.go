//go:build !js

package hub

import (
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// UpdateHost changes a saved host. Connection changes keep the pinned serverId; ReplaceIdentity clears it so the next link pins whatever the destination reports.
func (m *Manager) UpdateHost(req protocol.UpdateConnectedHostRequest) (protocol.ConnectedHost, error) {
	hosts, err := m.store.ListConnectedHosts()
	if err != nil {
		return protocol.ConnectedHost{}, err
	}
	var h *protocol.ConnectedHost
	for i := range hosts {
		if hosts[i].ID == req.ID {
			h = &hosts[i]
			break
		}
	}
	if h == nil {
		return protocol.ConnectedHost{}, fmt.Errorf("connected host %q not found", req.ID)
	}
	if req.Name != nil {
		if name := strings.TrimSpace(*req.Name); name != "" {
			h.Name = name
		}
	}
	if req.URL != nil {
		if h.URL, err = hostURL(*req.URL); err != nil {
			return protocol.ConnectedHost{}, err
		}
		h.FromFleet = false
	}
	if req.AuthToken != nil {
		h.AuthToken = *req.AuthToken
	}
	if req.Disabled != nil {
		h.Disabled = *req.Disabled
	}
	if req.ReplaceIdentity {
		// The daemon with the old identity is gone, so the other daemons should not keep it either.
		if h.ServerID != "" && !ownedByOneDaemon(*h) {
			if err := m.store.LeaveFleet(h.ServerID); err != nil {
				return protocol.ConnectedHost{}, err
			}
		}
		h.ServerID = ""
	}
	h.Error = ""
	return m.store.SaveConnectedHost(*h)
}
