//go:build !js

package mcp

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"slices"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// canvasDrawWait bounds one canvas_draw call, as some clients give up on a tool after a minute. The pointer goes on drawing.
const canvasDrawWait = 40 * time.Second

const painterPrompt = "You are one of several painters that paint one picture together, each on its own part. You hold a pointer on the shared canvas, and the user watches it move. Paint only with canvas_draw: several strokes per call, many calls, big shapes first and details after. Look at the canvas with canvas_look before you start and between calls, and fit your part to what the others painted. Stay in your part and on the layers you were given. Do not change files or commit. End with one sentence about what you painted."

type canvasInput struct {
	Width  int  `json:"width,omitempty" jsonschema:"Pixels, 200 to 4000; default 1280 or the canvas you have"`
	Height int  `json:"height,omitempty" jsonschema:"Pixels, 200 to 4000; default 720 or the canvas you have"`
	Clear  bool `json:"clear,omitempty" jsonschema:"Start with an empty canvas instead of going on with your picture"`
}

type canvasLookInput struct {
	X      int `json:"x,omitempty" jsonschema:"Left edge of the part to look at"`
	Y      int `json:"y,omitempty" jsonschema:"Top edge of the part to look at"`
	Width  int `json:"width,omitempty" jsonschema:"Omit it for the whole picture"`
	Height int `json:"height,omitempty" jsonschema:"Omit it for the whole picture"`
}

type canvasDrawInput struct {
	Strokes []protocol.CanvasStroke `json:"strokes" jsonschema:"1 to 128 strokes, drawn one after another"`
}

// openCanvas gives the caller a canvas and this session the tool to look at it.
func (s *Server) openCanvas(c *catalog, in *canvasInput) error {
	if s.deps.Canvases == nil {
		return errors.New("this daemon has no canvas")
	}
	if err := s.deps.Canvases.Open(c.caller, in.Width, in.Height, in.Clear); err != nil {
		return err
	}
	if _, err := s.sessions.Update(protocol.UpdateSessionRequest{SessionID: c.caller, Labels: map[string]string{protocol.LabelCanvas: c.caller}}); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.names, "canvas_look") {
		s.registerCanvasLook(c, c.caller)
	}
	return nil
}

func (s *Server) registerCanvasTools(c *catalog) {
	snap, ok := s.callerSnapshot(c)
	lead := snap.Labels[protocol.LabelCanvas]
	if !ok || s.deps.Canvases == nil || lead == "" {
		return
	}
	s.registerCanvasLook(c, lead)
	if lead == c.caller {
		return
	}
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "canvas_draw",
		Description: "Move your pointer over the shared canvas and draw strokes. It returns when they are drawn. Everyone sees them appear.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in canvasDrawInput) (*sdkmcp.CallToolResult, any, error) {
		w, err := s.deps.Canvases.Painter(lead, c.caller, snap.Title)
		if err != nil {
			return nil, nil, err
		}
		// A call that outlives its painter's turn may have put a new pointer there after the old one left.
		defer func() {
			if snap, ok := s.sessions.Get(c.caller); !ok || !protocol.SessionWorking(snap) {
				s.deps.Canvases.Leave(lead, c.caller)
			}
		}()
		late := time.NewTimer(canvasDrawWait)
		defer late.Stop()
		select {
		case <-w.Pending():
		case <-late.C:
			return nil, nil, errors.New("your pointer still draws the strokes of an earlier call; these were not added. Call again")
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
		done, err := w.Queue(in.Strokes...)
		if err != nil {
			return nil, nil, err
		}
		select {
		case <-done:
			return jsonTextResult(map[string]any{"drawn": len(in.Strokes)}), nil, nil
		case <-late.C:
			return jsonTextResult(map[string]any{"drawing": len(in.Strokes), "note": "Your pointer is still drawing; your next strokes follow after these."}), nil, nil
		case <-ctx.Done():
			w.Stop() // the painter was stopped
			return nil, nil, ctx.Err()
		}
	})
}

func (s *Server) registerCanvasLook(c *catalog, lead string) {
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "canvas_look",
		Description: "See the shared canvas as it is now, whole or a part of it, and who paints where.",
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in canvasLookInput) (*sdkmcp.CallToolResult, any, error) {
		b, err := s.deps.Canvases.Get(lead)
		if err != nil {
			return nil, nil, err
		}
		img := b.Image()
		part := img.Bounds()
		if in.Width > 0 && in.Height > 0 {
			if part = image.Rect(in.X, in.Y, in.X+in.Width, in.Y+in.Height).Intersect(part); part.Empty() {
				return nil, nil, errors.New("that part is outside of the canvas")
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img.SubImage(part)); err != nil {
			return nil, nil, err
		}
		type painter struct {
			Name string  `json:"name"`
			X    float64 `json:"x"`
			Y    float64 `json:"y"`
		}
		all := b.Whole()
		painters := []painter{}
		for _, cur := range all.Cursors {
			painters = append(painters, painter{all.Workers[int(cur[0])].Name, cur[1], cur[2]})
		}
		res := jsonTextResult(map[string]any{"width": all.Width, "height": all.Height, "shown": map[string]int{"x": part.Min.X, "y": part.Min.Y, "width": part.Dx(), "height": part.Dy()}, "strokes": len(all.Lines), "pointers": painters})
		res.Content = append(res.Content, &sdkmcp.ImageContent{Data: buf.Bytes(), MIMEType: "image/png"})
		return res, nil, nil
	})
}

// followPointer makes the pointer of a swarm worker follow its task. A worker of this daemon gets its pointer from the state of its session, so here it only leaves; one on another host has no session here, and its task is all that tells.
func (s *Server) followPointer(childID string) {
	if s.deps.Canvases == nil {
		return
	}
	if snap, ok := s.sessions.Get(childID); ok {
		if lead := snap.Labels[protocol.LabelCanvas]; lead != "" && !protocol.SessionWorking(snap) {
			s.deps.Canvases.Leave(lead, childID)
		}
		return
	}
	// Held from the look at the task to the change of the pointer, so that the last one to look sees the last state.
	s.pointerMu.Lock()
	defer s.pointerMu.Unlock()
	for _, w := range s.sessions.SwarmWorkers() {
		if w.ChildSessionID == childID && w.Remote != nil {
			// Without a pointer the work goes on all the same.
			_, _ = s.deps.Canvases.Painter(w.CallerSessionID, childID, w.Remote.Title)
			return
		}
	}
	s.deps.Canvases.Drop(childID)
}
