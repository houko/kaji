//go:build !js

package mcp

import (
	"context"
	"errors"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Lead-session tools (Cindy packages/orca-workflow/src/orca-bridge-mcp.ts, Orca src/cli/orchestration/messages/question-handler.ts): an orchestrating session fixes what it already queued for a child instead of sending corrections, and a child asks its parent a question and is woken by the reply instead of polling.

type queueInput struct {
	SessionID string `json:"sessionId" jsonschema:"Session whose queue to read"`
}

type queuedMessageInput struct {
	SessionID string `json:"sessionId" jsonschema:"Session that holds the queued message"`
	MessageID string `json:"messageId" jsonschema:"Queued message ID from list_session_queue or a send receipt (queuedMessageId)"`
}

type updateQueuedInput struct {
	SessionID string `json:"sessionId" jsonschema:"Session that holds the queued message"`
	MessageID string `json:"messageId" jsonschema:"Queued message ID"`
	Text      string `json:"text" jsonschema:"Complete replacement text (not appended)"`
}

type moveQueuedInput struct {
	SessionID string `json:"sessionId" jsonschema:"Session that holds the queued message"`
	MessageID string `json:"messageId" jsonschema:"Queued message ID"`
	Position  int    `json:"position" jsonschema:"New zero-based position; 0 runs next"`
}

type mergeQueuedInput struct {
	SessionID  string   `json:"sessionId" jsonschema:"Session that holds the queued messages"`
	MessageIDs []string `json:"messageIds" jsonschema:"At least two adjacent queued message IDs, listed in queue order"`
}

type askParentInput struct {
	Question string `json:"question" jsonschema:"Self-contained question for the session that created you"`
}

type gatherInput struct {
	SessionIDs []string `json:"sessionIds" jsonschema:"IDs of at least two sessions whose results you need together"`
}

type replyInput struct {
	QuestionID string `json:"questionId" jsonschema:"questionId from the session-question message"`
	Answer     string `json:"answer" jsonschema:"Your answer; the asking session resumes with it"`
}

// queueResult reports the caller's view of the queue after an edit, or a QUEUE_CHANGED error that carries the current queue.
func queueResult(snap protocol.SessionSnapshot, caller string, err error) (*sdkmcp.CallToolResult, any, error) {
	var changed *session.QueueChangedError
	if errors.As(err, &changed) {
		res := jsonTextResult(map[string]any{"error": "QUEUE_CHANGED", "message": changed.Reason, "queue": changed.Queue})
		res.IsError = true
		return res, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return jsonTextResult(session.ViewQueue(snap, caller)), nil, nil
}

func (s *Server) registerLeadTools(c *catalog) {
	const g = protocol.KajiToolGroupOrchestration
	am := s.sessions

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_session_queue",
		Description: "List the messages waiting in a session's queue with their IDs and positions (0 runs next). The session's parent sees every message; other sessions see the ones they sent.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in queueInput) (*sdkmcp.CallToolResult, any, error) {
		view, err := am.QueueFor(in.SessionID, c.caller)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(view), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "update_queued_message",
		Description: "Replace the text of a message still waiting in a session's queue; it keeps its position. Use this to correct an order instead of sending 'ignore my previous message'. Fails with QUEUE_CHANGED and the current queue when the message already ran.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in updateQueuedInput) (*sdkmcp.CallToolResult, any, error) {
		snap, err := am.UpdateQueuedMessage(in.SessionID, c.caller, in.MessageID, in.Text)
		return queueResult(snap, c.caller, err)
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "remove_queued_message",
		Description: "Withdraw a message still waiting in a session's queue. Fails with QUEUE_CHANGED and the current queue when the message already ran.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in queuedMessageInput) (*sdkmcp.CallToolResult, any, error) {
		snap, err := am.WithdrawQueuedMessage(in.SessionID, c.caller, in.MessageID)
		return queueResult(snap, c.caller, err)
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "move_queued_message",
		Description: "Move a waiting message to another position in a session's queue (0 runs next). Fails with QUEUE_CHANGED and the current queue when the message already ran.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in moveQueuedInput) (*sdkmcp.CallToolResult, any, error) {
		snap, err := am.MoveQueuedMessage(in.SessionID, c.caller, in.MessageID, in.Position)
		return queueResult(snap, c.caller, err)
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "merge_queued_messages",
		Description: "Join adjacent waiting messages into the earliest one so the session reads one order. The earliest keeps its ID and position and the queue is never reordered. Lists that are not adjacent and in queue order change nothing and fail with QUEUE_CHANGED and the current queue.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in mergeQueuedInput) (*sdkmcp.CallToolResult, any, error) {
		snap, err := am.MergeQueuedMessages(in.SessionID, c.caller, in.MessageIDs)
		return queueResult(snap, c.caller, err)
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "send_queued_now",
		Description: "Run a waiting message at once: a running turn is interrupted and the message starts the next one. Fails with QUEUE_CHANGED and the current queue when the message already ran.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in queuedMessageInput) (*sdkmcp.CallToolResult, any, error) {
		snap, err := am.SendQueuedNow(in.SessionID, c.caller, in.MessageID)
		return queueResult(snap, c.caller, err)
	})

	if c.caller != "" {
		addTool(c, g, &sdkmcp.Tool{
			Name:        "gather_sessions",
			Description: "Get one message when all of these sessions are done, instead of one each. Call it after you started sessions whose results you need together, then end your turn; the message holds every session's last response. You still hear at once when one of them errors or needs permission. A session that is already idle counts as done.",
		}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in gatherInput) (*sdkmcp.CallToolResult, any, error) {
			waiting, err := am.GatherFinish(c.caller, in.SessionIDs)
			if err != nil {
				return nil, nil, err
			}
			return jsonTextResult(map[string]any{
				"waitingFor": waiting,
				"guidance":   "End your turn now; one message arrives when all of them are done. Do not poll.",
			}), nil, nil
		})
		if self, ok := am.Get(c.caller); ok && self.ParentSessionID != "" {
			addTool(c, g, &sdkmcp.Tool{
				Name:        "ask_parent",
				Description: "Ask the session that created you a question you cannot settle yourself, then end your turn. Do not poll or wait: its answer arrives as your next message.",
			}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in askParentInput) (*sdkmcp.CallToolResult, any, error) {
				q, err := am.AskParent(c.caller, in.Question)
				if err != nil {
					return nil, nil, err
				}
				return jsonTextResult(map[string]any{
					"questionId": q.ID,
					"deadline":   q.Deadline,
					"guidance":   "Your question was delivered. End your turn now; the answer arrives as your next message.",
				}), nil, nil
			})
		}
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "reply",
		Description: "Answer a question a child session asked you with ask_parent. The child resumes with your answer, and you get a message when it finishes that work.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in replyInput) (*sdkmcp.CallToolResult, any, error) {
		snap, err := am.Reply(c.caller, in.QuestionID, in.Answer)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"answered": in.QuestionID, "session": summarize(snap)}), nil, nil
	})
}
