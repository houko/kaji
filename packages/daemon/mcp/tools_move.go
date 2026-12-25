//go:build !js

package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// request_session_move lets a session ask to continue on another host (T3 Code docs/user/remote-access.md "Continue a thread on another machine"): it only raises a confirmation card in the session's chat. The user starts the move from the card once the session is idle, or declines it; sending the session a message withdraws it.

type requestMoveInput struct {
	Host      string `json:"host" jsonschema:"Destination host: its serverId, id or name from list_hosts"`
	Mode      string `json:"mode,omitempty" jsonschema:"move (default: this session becomes read-only here and continues there) or copy (this session stays as it is)"`
	Reason    string `json:"reason,omitempty" jsonschema:"One sentence for the user on why the work should continue there"`
	SessionID string `json:"sessionId,omitempty" jsonschema:"Session to move; defaults to you"`
}

func registerMoveTools(c *catalog, s *Server) {
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "request_session_move",
		Description: "Ask the user to continue this conversation on another connected host (from list_hosts) with its uncommitted code: unpushed commits, edits and new files; ignored files such as .env stay behind. This only shows a confirmation card; nothing moves until the user confirms it, which needs you idle, so end your turn after calling it. Sending you a message withdraws the request.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in requestMoveInput) (*sdkmcp.CallToolResult, any, error) {
		sessionID := strings.TrimSpace(in.SessionID)
		if sessionID == "" {
			sessionID = c.caller
		}
		if sessionID == "" {
			return nil, nil, errCallerOnly
		}
		mode := strings.TrimSpace(in.Mode)
		if mode == "" {
			mode = protocol.SessionMoveModeMove
		}
		host, err := resolveMoveHost(s.remote.get(), in.Host)
		if err != nil {
			return nil, nil, err
		}
		snap, err := s.sessions.ProposeMove(sessionID, protocol.SessionMoveProposal{HostID: host.ID, HostName: host.Name, Mode: mode, Reason: in.Reason})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{
			"sessionId": snap.ID,
			"host":      host.Name,
			"mode":      mode,
			"guidance":  "A confirmation card is shown to the user. Nothing moves until they confirm it. End your turn now.",
		}), nil, nil
	})
}

// resolveMoveHost finds a connected host by serverId, id or (case-insensitive) name.
func resolveMoveHost(h RemoteHosts, ref string) (protocol.ConnectedHost, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.ConnectedHost{}, errors.New("host is required; call list_hosts to see the connected hosts")
	}
	if h == nil {
		return protocol.ConnectedHost{}, errors.New("no connected hosts")
	}
	if h.IsLocal(ref) {
		return protocol.ConnectedHost{}, errors.New("you already run on this host; choose another one from list_hosts")
	}
	hosts, err := h.ListHosts()
	if err != nil {
		return protocol.ConnectedHost{}, err
	}
	for _, x := range hosts {
		if x.ServerID == ref || x.ID == ref || strings.EqualFold(x.Name, ref) {
			return x, nil
		}
	}
	return protocol.ConnectedHost{}, fmt.Errorf("connected host %q not found; call list_hosts to see the connected hosts", ref)
}
