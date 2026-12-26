//go:build !js

package mcp

import (
	"context"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ComputerTools is the daemon's remote desktop service as the computer_* tools use it: a session looks at this computer's screen and drives its pointer and keyboard.
type ComputerTools interface {
	Displays(a remotedesktop.Controller) ([]protocol.RemoteDisplay, error)
	Screenshot(a remotedesktop.Controller, displayID int) (remotedesktop.SessionShot, error)
	Input(a remotedesktop.Controller, displayID int, in protocol.RemoteDesktopInput) error
}

const computerXYHint = "x and y are pixels of the latest computer_screenshot of the same display, from its top left corner."

type computerDisplaysInput struct{}

type computerScreenshotInput struct {
	DisplayID int `json:"displayId,omitempty" jsonschema:"Display ID from computer_displays; the primary display when omitted"`
}

type computerPointInput struct {
	DisplayID int     `json:"displayId,omitempty" jsonschema:"Display ID from computer_displays; the primary display when omitted"`
	X         float64 `json:"x" jsonschema:"Pixels from the left of the latest computer_screenshot"`
	Y         float64 `json:"y" jsonschema:"Pixels from the top of the latest computer_screenshot"`
}

type computerClickInput struct {
	DisplayID int     `json:"displayId,omitempty" jsonschema:"Display ID from computer_displays; the primary display when omitted"`
	X         float64 `json:"x" jsonschema:"Pixels from the left of the latest computer_screenshot"`
	Y         float64 `json:"y" jsonschema:"Pixels from the top of the latest computer_screenshot"`
	Button    string  `json:"button,omitempty" jsonschema:"left (default), right or middle"`
	Clicks    int     `json:"clicks,omitempty" jsonschema:"2 for a double click, 3 for a triple click; 1 when omitted"`
}

type computerDragInput struct {
	DisplayID int     `json:"displayId,omitempty" jsonschema:"Display ID from computer_displays; the primary display when omitted"`
	FromX     float64 `json:"fromX" jsonschema:"Where the drag starts, pixels from the left of the latest computer_screenshot"`
	FromY     float64 `json:"fromY" jsonschema:"Where the drag starts, pixels from the top"`
	ToX       float64 `json:"toX" jsonschema:"Where the drag ends, pixels from the left"`
	ToY       float64 `json:"toY" jsonschema:"Where the drag ends, pixels from the top"`
}

type computerScrollInput struct {
	DisplayID int     `json:"displayId,omitempty" jsonschema:"Display ID from computer_displays; the primary display when omitted"`
	X         float64 `json:"x" jsonschema:"Pixels from the left of the latest computer_screenshot, over what to scroll"`
	Y         float64 `json:"y" jsonschema:"Pixels from the top of the latest computer_screenshot"`
	DX        int     `json:"dx,omitempty" jsonschema:"Wheel lines to the right (negative scrolls left)"`
	DY        int     `json:"dy,omitempty" jsonschema:"Wheel lines down (negative scrolls up)"`
}

type computerTypeInput struct {
	DisplayID int    `json:"displayId,omitempty" jsonschema:"Display ID from computer_displays, to type on a device; this computer when omitted"`
	Text      string `json:"text" jsonschema:"Text to type into whatever has the keyboard focus"`
}

type computerKeyInput struct {
	DisplayID int      `json:"displayId,omitempty" jsonschema:"Display ID from computer_displays, to press it on a device; this computer when omitted"`
	Key       string   `json:"key" jsonschema:"enter, escape, tab, backspace, delete, space, up, down, left, right, home, end, pageup, pagedown, or a single character such as c"`
	Modifiers []string `json:"modifiers,omitempty" jsonschema:"Keys held while it is pressed: cmd, ctrl, alt, shift"`
}

// registerComputerTools adds the computer_* tools. They work only while the host's user has turned on computer use; every call counts the session as controlling the computer, which the host shows and can end.
func (s *Server) registerComputerTools(c *catalog) {
	ct := s.deps.Computer
	group := protocol.KajiToolGroupComputer
	sessionOf := func(req *sdkmcp.CallToolRequest) (remotedesktop.Controller, error) {
		id, err := callerSessionID(c.caller, req, "")
		if err != nil || id == "" {
			return remotedesktop.Controller{}, fmt.Errorf("the computer tools are for Kaji sessions")
		}
		name, owner := s.computerSessionName(id)
		return remotedesktop.Controller{ID: id, Name: name, Owner: owner}, nil
	}
	fail := func(err error) (*sdkmcp.CallToolResult, any, error) {
		return &sdkmcp.CallToolResult{IsError: true, Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: err.Error()}}}, nil, nil
	}
	ok := func(text string) (*sdkmcp.CallToolResult, any, error) {
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: text}}}, nil, nil
	}
	input := func(req *sdkmcp.CallToolRequest, displayID int, done string, ins ...protocol.RemoteDesktopInput) (*sdkmcp.CallToolResult, any, error) {
		if ct == nil {
			return fail(remotedesktop.ErrSessionsDisabled)
		}
		a, err := sessionOf(req)
		if err != nil {
			return fail(err)
		}
		for _, in := range ins {
			if err := ct.Input(a, displayID, in); err != nil {
				return fail(err)
			}
		}
		return ok(done + " Take a computer_screenshot to see the result.")
	}

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_displays",
		Description: "List this computer's displays: ID, size, position and which is primary, and the Android phones, tablets and emulators attached to it and the iOS simulators that run on it, each as a display of its own. The other computer_* tools take a displayId; the primary display is used when it is omitted.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, _ computerDisplaysInput) (*sdkmcp.CallToolResult, any, error) {
		if ct == nil {
			return fail(remotedesktop.ErrSessionsDisabled)
		}
		a, err := sessionOf(req)
		if err != nil {
			return fail(err)
		}
		ds, err := ct.Displays(a)
		if err != nil {
			return fail(err)
		}
		var b strings.Builder
		for _, d := range ds {
			if d.IsDevice() {
				fmt.Fprintf(&b, "display %d: %s, %dx%d pixels, a device attached to this computer. A right click holds the finger down, escape goes back and home opens the home screen.\n", d.ID, d.Name, d.Width, d.Height)
				continue
			}
			fmt.Fprintf(&b, "display %d: %dx%d points at (%d, %d)", d.ID, d.Width, d.Height, d.X, d.Y)
			if d.Primary {
				b.WriteString(", primary")
			}
			b.WriteString("\n")
		}
		res, _, _ := ok(strings.TrimSpace(b.String()))
		res.StructuredContent = map[string]any{"displays": ds}
		return res, nil, nil
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_screenshot",
		Description: "Take a screenshot of this computer's screen (the user's real desktop, all apps) as a JPEG whose longer side is at most 1280 pixels. Coordinates for computer_click, computer_move, computer_drag and computer_scroll are pixels of this picture. Take a new one after acting to see what changed.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerScreenshotInput) (*sdkmcp.CallToolResult, any, error) {
		if ct == nil {
			return fail(remotedesktop.ErrSessionsDisabled)
		}
		a, err := sessionOf(req)
		if err != nil {
			return fail(err)
		}
		shot, err := ct.Screenshot(a, in.DisplayID)
		if err != nil {
			return fail(err)
		}
		text := fmt.Sprintf("Screenshot of display %d, %dx%d pixels. %s", shot.Display.ID, shot.Width, shot.Height, computerXYHint)
		if shot.CursorX >= 0 {
			text += fmt.Sprintf(" The pointer is at (%d, %d).", shot.CursorX, shot.CursorY)
		}
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{
				&sdkmcp.TextContent{Text: text},
				&sdkmcp.ImageContent{Data: shot.JPEG, MIMEType: "image/jpeg"},
			},
			StructuredContent: map[string]any{"width": shot.Width, "height": shot.Height, "display": shot.Display},
		}, nil, nil
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_click",
		Description: "Click at a point of this computer's screen. " + computerXYHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerClickInput) (*sdkmcp.CallToolResult, any, error) {
		return input(req, in.DisplayID, fmt.Sprintf("Clicked at (%g, %g).", in.X, in.Y),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: in.X, Y: in.Y, Button: in.Button, Clicks: max(in.Clicks, 1)})
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_move",
		Description: "Move the pointer to a point of this computer's screen without clicking, for hover menus and tooltips. " + computerXYHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerPointInput) (*sdkmcp.CallToolResult, any, error) {
		return input(req, in.DisplayID, fmt.Sprintf("Moved the pointer to (%g, %g).", in.X, in.Y),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputMove, X: in.X, Y: in.Y})
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_drag",
		Description: "Press the left button at one point of this computer's screen, move to another and release it, to drag a window, a file or a selection. Coordinates are pixels of the latest computer_screenshot of the same display.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerDragInput) (*sdkmcp.CallToolResult, any, error) {
		return input(req, in.DisplayID, fmt.Sprintf("Dragged from (%g, %g) to (%g, %g).", in.FromX, in.FromY, in.ToX, in.ToY),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputDown, X: in.FromX, Y: in.FromY, Button: protocol.RemoteButtonLeft},
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputMove, X: in.ToX, Y: in.ToY},
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputUp, X: in.ToX, Y: in.ToY, Button: protocol.RemoteButtonLeft})
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_scroll",
		Description: "Scroll by wheel lines over a point of this computer's screen. " + computerXYHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerScrollInput) (*sdkmcp.CallToolResult, any, error) {
		return input(req, in.DisplayID, fmt.Sprintf("Scrolled %d, %d lines at (%g, %g).", in.DX, in.DY, in.X, in.Y),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputScroll, X: in.X, Y: in.Y, DX: in.DX, DY: in.DY})
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_type",
		Description: "Type text on this computer into whatever has the keyboard focus; click the field first.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerTypeInput) (*sdkmcp.CallToolResult, any, error) {
		return input(req, in.DisplayID, fmt.Sprintf("Typed %d characters.", len([]rune(in.Text))),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: in.Text})
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_key",
		Description: "Press a key on this computer, with modifiers held for shortcuts such as cmd+c.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerKeyInput) (*sdkmcp.CallToolResult, any, error) {
		label := strings.Join(append(append([]string{}, in.Modifiers...), in.Key), "+")
		return input(req, in.DisplayID, "Pressed "+label+".",
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: in.Key, Modifiers: in.Modifiers})
	})
}

// computerSessionName is how the host's notice names a session operating the computer, its bot's name else its title, and who Disconnect stops: the bot, across all its sessions, for a bot's session.
func (s *Server) computerSessionName(sessionID string) (name, owner string) {
	if s.sessions == nil {
		return "", ""
	}
	ag, ok := s.sessions.Get(sessionID)
	if !ok {
		return "", ""
	}
	if bid := ag.Labels["kaji.bot_id"]; bid != "" {
		owner = "bot:" + bid
		if s.deps.Bots != nil {
			if b, err := s.deps.Bots.GetBot(bid); err == nil && b.Name != "" {
				return b.Name, owner
			}
		}
	}
	return ag.Title, owner
}
