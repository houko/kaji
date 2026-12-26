//go:build !js

package mcp

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ComputerTools is the daemon's remote desktop service as the computer_* tools use it: a session looks at this computer's screen and drives its pointer and keyboard.
type ComputerTools interface {
	Displays(a remotedesktop.Controller) ([]protocol.RemoteDisplay, error)
	Screenshot(a remotedesktop.Controller, displayID int) (remotedesktop.SessionShot, error)
	Input(a remotedesktop.Controller, displayID int, in protocol.RemoteDesktopInput) error
	// CanReadControls reports whether this computer has the tools below.
	CanReadControls() bool
	Controls(a remotedesktop.Controller, app, search string, menus bool) (remotedesktop.ControlList, error)
	ControlDo(a remotedesktop.Controller, number int, action string) error
	ControlText(a remotedesktop.Controller, number int, text string) error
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
	const screenshotFollowup = " Take a computer_screenshot to see the result."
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
		return ok(done)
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
		b.Grow(len(ds) * 96)
		var numBuf [24]byte
		writeInt := func(v int) {
			b.Write(strconv.AppendInt(numBuf[:0], int64(v), 10))
		}
		for i, d := range ds {
			if i > 0 {
				b.WriteByte('\n')
			}
			if d.IsDevice() {
				b.WriteString("display ")
				writeInt(d.ID)
				b.WriteString(": ")
				b.WriteString(d.Name)
				b.WriteString(", ")
				writeInt(d.Width)
				b.WriteByte('x')
				writeInt(d.Height)
				b.WriteString(" pixels, a device attached to this computer. A right click holds the finger down, escape goes back and home opens the home screen.")
				continue
			}
			b.WriteString("display ")
			writeInt(d.ID)
			b.WriteString(": ")
			writeInt(d.Width)
			b.WriteByte('x')
			writeInt(d.Height)
			b.WriteString(" points at (")
			writeInt(d.X)
			b.WriteString(", ")
			writeInt(d.Y)
			b.WriteByte(')')
			if d.Primary {
				b.WriteString(", primary")
			}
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
		var buf [224]byte
		p := append(buf[:0], "Screenshot of display "...)
		p = strconv.AppendInt(p, int64(shot.Display.ID), 10)
		p = append(p, ", "...)
		p = strconv.AppendInt(p, int64(shot.Width), 10)
		p = append(p, 'x')
		p = strconv.AppendInt(p, int64(shot.Height), 10)
		p = append(p, " pixels. "...)
		p = append(p, computerXYHint...)
		if shot.CursorX >= 0 {
			p = append(p, " The pointer is at ("...)
			p = strconv.AppendInt(p, int64(shot.CursorX), 10)
			p = append(p, ", "...)
			p = strconv.AppendInt(p, int64(shot.CursorY), 10)
			p = append(p, ")."...)
		}
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{
				&sdkmcp.TextContent{Text: string(p)},
				&sdkmcp.ImageContent{Data: shot.JPEG, MIMEType: "image/jpeg"},
			},
			StructuredContent: map[string]any{"width": shot.Width, "height": shot.Height, "display": shot.Display},
		}, nil, nil
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_click",
		Description: "Click at a point of this computer's screen. " + computerXYHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerClickInput) (*sdkmcp.CallToolResult, any, error) {
		var buf [128]byte
		p := append(buf[:0], "Clicked at ("...)
		p = strconv.AppendFloat(p, in.X, 'g', -1, 64)
		p = append(p, ", "...)
		p = strconv.AppendFloat(p, in.Y, 'g', -1, 64)
		p = append(p, ")."...)
		p = append(p, screenshotFollowup...)
		return input(req, in.DisplayID, string(p),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: in.X, Y: in.Y, Button: in.Button, Clicks: max(in.Clicks, 1)})
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_move",
		Description: "Move the pointer to a point of this computer's screen without clicking, for hover menus and tooltips. " + computerXYHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerPointInput) (*sdkmcp.CallToolResult, any, error) {
		var buf [128]byte
		p := append(buf[:0], "Moved the pointer to ("...)
		p = strconv.AppendFloat(p, in.X, 'g', -1, 64)
		p = append(p, ", "...)
		p = strconv.AppendFloat(p, in.Y, 'g', -1, 64)
		p = append(p, ")."...)
		p = append(p, screenshotFollowup...)
		return input(req, in.DisplayID, string(p),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputMove, X: in.X, Y: in.Y})
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_drag",
		Description: "Press the left button at one point of this computer's screen, move to another and release it, to drag a window, a file or a selection. Coordinates are pixels of the latest computer_screenshot of the same display.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerDragInput) (*sdkmcp.CallToolResult, any, error) {
		var buf [160]byte
		p := append(buf[:0], "Dragged from ("...)
		p = strconv.AppendFloat(p, in.FromX, 'g', -1, 64)
		p = append(p, ", "...)
		p = strconv.AppendFloat(p, in.FromY, 'g', -1, 64)
		p = append(p, ") to ("...)
		p = strconv.AppendFloat(p, in.ToX, 'g', -1, 64)
		p = append(p, ", "...)
		p = strconv.AppendFloat(p, in.ToY, 'g', -1, 64)
		p = append(p, ")."...)
		p = append(p, screenshotFollowup...)
		return input(req, in.DisplayID, string(p),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputDown, X: in.FromX, Y: in.FromY, Button: protocol.RemoteButtonLeft},
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputMove, X: in.ToX, Y: in.ToY},
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputUp, X: in.ToX, Y: in.ToY, Button: protocol.RemoteButtonLeft})
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_scroll",
		Description: "Scroll by wheel lines over a point of this computer's screen. " + computerXYHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerScrollInput) (*sdkmcp.CallToolResult, any, error) {
		var buf [160]byte
		p := append(buf[:0], "Scrolled "...)
		p = strconv.AppendInt(p, int64(in.DX), 10)
		p = append(p, ", "...)
		p = strconv.AppendInt(p, int64(in.DY), 10)
		p = append(p, " lines at ("...)
		p = strconv.AppendFloat(p, in.X, 'g', -1, 64)
		p = append(p, ", "...)
		p = strconv.AppendFloat(p, in.Y, 'g', -1, 64)
		p = append(p, ")."...)
		p = append(p, screenshotFollowup...)
		return input(req, in.DisplayID, string(p),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputScroll, X: in.X, Y: in.Y, DX: in.DX, DY: in.DY})
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_type",
		Description: "Type text on this computer into whatever has the keyboard focus; click the field first.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerTypeInput) (*sdkmcp.CallToolResult, any, error) {
		var buf [128]byte
		p := append(buf[:0], "Typed "...)
		p = strconv.AppendInt(p, int64(utf8.RuneCountInString(in.Text)), 10)
		p = append(p, " characters."...)
		p = append(p, screenshotFollowup...)
		return input(req, in.DisplayID, string(p),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: in.Text})
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_key",
		Description: "Press a key on this computer, with modifiers held for shortcuts such as cmd+c.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerKeyInput) (*sdkmcp.CallToolResult, any, error) {
		var buf [128]byte
		p := append(buf[:0], "Pressed "...)
		for _, m := range in.Modifiers {
			p = append(p, m...)
			p = append(p, '+')
		}
		p = append(p, in.Key...)
		p = append(p, '.')
		p = append(p, screenshotFollowup...)
		return input(req, in.DisplayID, string(p),
			protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: in.Key, Modifiers: in.Modifiers})
	})

	if ct != nil && ct.CanReadControls() {
		s.registerControlTools(c, sessionOf, fail, ok)
	}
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
