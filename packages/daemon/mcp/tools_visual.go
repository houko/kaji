//go:build !js

package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type renderVisualInput struct {
	Title  string `json:"title" jsonschema:"Short title shown above the visual"`
	HTML   string `json:"html" jsonschema:"Self-contained HTML document. Inline CSS and scripts; scripts may load from https://cdn.jsdelivr.net or https://unpkg.com; the page cannot make network requests. <img> paths to files in your workspace are inlined"`
	Height int    `json:"height,omitempty" jsonschema:"Card height in points, 120 to 640 (default 320)"`
}

type renderVisualResult struct {
	VisualID string `json:"visualId"`
	Path     string `json:"path"`
	Bytes    int    `json:"bytes"`
	Images   int    `json:"images,omitempty"`
}

// registerVisualTools adds render_visual, which publishes a session-authored HTML visual into the calling session's chat.
func (s *Server) registerVisualTools(c *catalog) {
	if c.caller == "" {
		return
	}
	addTool(c, protocol.KajiToolGroupVisuals, &sdkmcp.Tool{
		Name:        "render_visual",
		Description: "Show a self-contained HTML visual (chart, table, diagram, comparison, mockup) in your chat above your reply. It renders sandboxed and should style itself with the CSS variables --kaji-bg, --kaji-surface, --kaji-text, --kaji-muted, --kaji-accent and --kaji-border, or [data-theme=dark] selectors, to follow the user's theme",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in renderVisualInput) (*sdkmcp.CallToolResult, any, error) {
		snap, ok := s.callerSnapshot(c)
		if !ok {
			return nil, nil, errors.New("render_visual is only available to Kaji sessions")
		}
		title := strings.TrimSpace(in.Title)
		if title == "" {
			return nil, nil, errors.New("title is required")
		}
		ws, err := s.workspaceOrCaller(c, "")
		if err != nil {
			return nil, nil, err
		}
		page, err := buildVisualPage(in.HTML, ws.Cwd, snap.Cwd)
		if err != nil {
			return nil, nil, err
		}
		id := uuid.NewString()
		if err := writeVisualPage(ws.Cwd, id, page.HTML); err != nil {
			return nil, nil, err
		}
		if _, err := s.sessions.AppendVisualTimeline(snap.ID, id, title, in.Height); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(renderVisualResult{VisualID: id, Path: protocol.VisualPath(id), Bytes: len(page.HTML), Images: page.Images}), nil, nil
	})
}

// writeVisualPage stores a visual's page in the workspace's visuals directory, which ignores itself in git so visuals never show up as changes.
func writeVisualPage(root, id string, page []byte) error {
	dir := filepath.Join(root, filepath.FromSlash(protocol.VisualsDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ignore := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(ignore, []byte("*\n"), 0o644); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, id+".html"), page, 0o644)
}
