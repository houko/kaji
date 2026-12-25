//go:build !js

package mcp

import (
	"context"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type readSessionInput struct {
	SessionID string `json:"sessionId" jsonschema:"The session to read: its ID, or serverId/sessionId for a session on a connected host (the session_id of a session_reference)"`
	Question  string `json:"question" jsonschema:"What you need to know from that conversation, as a self-contained question"`
	MaxChars  int    `json:"maxChars,omitempty" jsonschema:"How much of the conversation the reader may look at per round, in characters (default 60000)"`
}

// registerSessionReadTools adds read_session, which answers a question from another session's conversation through a one-shot model run (see session.Manager.ReadSession).
func (s *Server) registerSessionReadTools(c *catalog) {
	am := s.sessions
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "read_session",
		Description: "Answer a question from another session's conversation, archived, very long or on a connected host, without paging through it: a reader model searches the conversation for the question, answers with cited timeline sequences (citations, with excerpts) and lists findings a later message revised, reverted or contradicted (superseded). Use it for sessions the user referenced; use get_session_activity for raw entries.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in readSessionInput) (*sdkmcp.CallToolResult, any, error) {
		readReq := protocol.SessionReadRequest{SessionID: in.SessionID, Question: in.Question, MaxChars: in.MaxChars}
		if snap, ok := am.Get(c.caller); ok && c.caller != "" {
			readReq.Provider, readReq.Model = snap.Provider, snap.Model
		}
		res, err := am.ReadSession(ctx, readReq, c.principal == nil)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
}
