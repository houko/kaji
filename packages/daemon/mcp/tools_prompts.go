//go:build !js

package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/prompts"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type listPromptsInput struct {
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"Workspace whose repository prompts to include; from a session, omission means your own workspace"`
}

type runPromptInput struct {
	Name               string            `json:"name" jsonschema:"Saved prompt name from list_prompts"`
	SessionID          string            `json:"sessionId,omitempty" jsonschema:"Session to send the prompt to; from a session, omission means yourself (queued until your current turn ends)"`
	WorkspaceID        string            `json:"workspaceId,omitempty" jsonschema:"With newSession: workspace to start the session in; from a session, omission means your own workspace"`
	NewSession         bool              `json:"newSession,omitempty" jsonschema:"Start a new session with the prompt and its provider, model and mode instead of messaging an existing one"`
	Fields             map[string]string `json:"fields,omitempty" jsonschema:"Values of the prompt's fields by name; bool fields take true or false"`
	ActiveTurnBehavior string            `json:"activeTurnBehavior,omitempty" jsonschema:"For another running session: queue (default), steer or interrupt"`
}

// promptSummary is a saved prompt as list_prompts shows it: enough to pick one and fill its fields, without the template.
type promptSummary struct {
	Name        string                 `json:"name"`
	Title       string                 `json:"title,omitempty"`
	Description string                 `json:"description,omitempty"`
	Scope       protocol.PromptScope   `json:"scope"`
	Fields      []protocol.PromptField `json:"fields,omitempty"`
}

// registerPromptTools adds list_prompts and run_prompt, which let a session or outside client send the saved prompts people pick in the composer.
func (s *Server) registerPromptTools(c *catalog) {
	lib := s.deps.Prompts
	if lib == nil {
		return
	}
	am := s.sessions
	ownWorkspace := func(id string) string {
		if id == "" && c.caller != "" {
			if snap, ok := am.Get(c.caller); ok {
				return snap.WorkspaceID
			}
		}
		return id
	}
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "list_prompts",
		Description: "List the saved prompts (named, reusable task prompts such as review or ship-branch) you can send with run_prompt: the workspace repository's, this host's and the built-in ones, with the fields each takes",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listPromptsInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := lib.Workspace(ownWorkspace(in.WorkspaceID))
		if err != nil {
			return nil, nil, err
		}
		list, repoErr, err := lib.List(ws)
		if err != nil {
			return nil, nil, err
		}
		out := map[string]any{}
		summaries := make([]promptSummary, 0, len(list))
		for _, p := range list {
			summaries = append(summaries, promptSummary{Name: p.Name, Title: p.Title, Description: p.Description, Scope: p.Scope, Fields: p.Fields})
		}
		out["prompts"] = summaries
		if repoErr != nil {
			out["repoError"] = repoErr.Error()
		}
		return jsonTextResult(out), nil, nil
	})

	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "run_prompt",
		Description: "Render a saved prompt from list_prompts with its fields and send it to a session: yourself (it waits until your current turn ends), another session, or with newSession a new session started with the prompt's settings. Returns the session and the text it got",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in runPromptInput) (*sdkmcp.CallToolResult, any, error) {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return nil, nil, errors.New("name is required")
		}
		run := protocol.PromptRunRequest{Name: name, SessionID: strings.TrimSpace(in.SessionID), WorkspaceID: ownWorkspace(in.WorkspaceID), NewSession: in.NewSession, Fields: in.Fields, ActiveTurnBehavior: in.ActiveTurnBehavior}
		if run.NewSession {
			run.SessionID = ""
		} else if run.SessionID == "" {
			if c.caller == "" {
				return nil, nil, fmt.Errorf("sessionId or newSession is required: %w", errCallerOnly)
			}
			run.SessionID = c.caller
		}
		if run.SessionID != "" {
			if err := c.checkSessionMode(am, run.SessionID); err != nil {
				return nil, nil, err
			}
		}
		res, err := lib.Run(ctx, run, prompts.RunOptions{Source: c.caller, ClampMode: c.clampMode})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"session": summarize(res.Session), "text": res.Text, "created": res.Created}), nil, nil
	})
}
