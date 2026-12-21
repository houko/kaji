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
		h.URL = strings.TrimSpace(*req.URL)
	}
	if req.RelayURL != nil {
		h.RelayURL = strings.TrimSpace(*req.RelayURL)
	}
	if req.PublicKey != nil {
		h.PublicKey = strings.TrimSpace(*req.PublicKey)
	}
	if req.AuthToken != nil {
		h.AuthToken = *req.AuthToken
	}
	if req.Disabled != nil {
		h.Disabled = *req.Disabled
	}
	if strings.TrimSpace(h.URL) == "" && strings.TrimSpace(h.RelayURL) == "" {
		return protocol.ConnectedHost{}, fmt.Errorf("host url or relayUrl is required")
	}
	if req.ReplaceIdentity {
		h.ServerID = ""
	}
	h.Error = ""
	return m.store.SaveConnectedHost(*h)
}
