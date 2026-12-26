//go:build !js

package mcp

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type computerControlsInput struct {
	App    string `json:"app,omitempty" jsonschema:"Name of a running app; the one in front when omitted"`
	Search string `json:"search,omitempty" jsonschema:"Only controls whose name, value or kind contains this, such as save or button"`
	Menus  bool   `json:"menus,omitempty" jsonschema:"Read the app's menu bar with all its items instead of its window"`
}

type computerPressInput struct {
	Control int    `json:"control" jsonschema:"Number from the latest computer_controls"`
	Action  string `json:"action,omitempty" jsonschema:"show menu for its context menu, or an action that computer_controls lists for it in brackets; press when omitted"`
}

type computerSetTextInput struct {
	Control int    `json:"control" jsonschema:"Number of a text field from the latest computer_controls"`
	Text    string `json:"text" jsonschema:"The new text, which replaces what is in the field"`
}

type (
	computerCaller = func(*sdkmcp.CallToolRequest) (remotedesktop.Controller, error)
	toolFail       = func(error) (*sdkmcp.CallToolResult, any, error)
	toolOK         = func(string) (*sdkmcp.CallToolResult, any, error)
)

// registerControlTools adds the computer_* tools that name controls instead of points. They follow the same switch, notice and Disconnect as the others.
func (s *Server) registerControlTools(c *catalog, sessionOf computerCaller, fail toolFail, ok toolOK) {
	ct := s.deps.Computer
	group := protocol.KajiToolGroupComputer

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_controls",
		Description: "List the buttons, fields, menus and text in the window of an app on this Mac, as assistive software sees them, each with a number for computer_press and computer_set_text and the pixel of a computer_screenshot where it is. Prefer this to a screenshot when the app has named controls: it needs no picture, does not move the pointer and works on windows behind others. Take a screenshot when the list is empty or says too little.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerControlsInput) (*sdkmcp.CallToolResult, any, error) {
		a, err := sessionOf(req)
		if err != nil {
			return fail(err)
		}
		list, err := ct.Controls(a, in.App, in.Search, in.Menus)
		if err != nil {
			return fail(err)
		}
		return ok(describeControls(list))
	})

	const followup = " Call computer_controls again to see what changed."
	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_press",
		Description: "Press a control from computer_controls, such as a button, a checkbox or a menu item, or have it do another action it lists.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerPressInput) (*sdkmcp.CallToolResult, any, error) {
		a, err := sessionOf(req)
		if err != nil {
			return fail(err)
		}
		action := cmp.Or(strings.ToLower(strings.TrimSpace(in.Action)), "press")
		if err := ct.ControlDo(a, in.Control, action); err != nil {
			return fail(err)
		}
		return ok(fmt.Sprintf("Did %q on control %d.%s", action, in.Control, followup))
	})

	addTool(c, group, &sdkmcp.Tool{
		Name:        "computer_set_text",
		Description: "Replace the text of a field from computer_controls.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in computerSetTextInput) (*sdkmcp.CallToolResult, any, error) {
		a, err := sessionOf(req)
		if err != nil {
			return fail(err)
		}
		if err := ct.ControlText(a, in.Control, in.Text); err != nil {
			return fail(err)
		}
		return ok(fmt.Sprintf("Set the text of control %d.%s", in.Control, followup))
	})
}

// describeControls writes a line for each control, indented by what it is in: 12 button "Save" (640, 420) disabled.
func describeControls(list remotedesktop.ControlList) string {
	var b strings.Builder
	b.Grow(64 + len(list.Controls)*64)
	b.WriteString(list.App.Name)
	if len(list.Controls) == 0 {
		b.WriteString(": no such controls.")
		return b.String()
	}
	b.WriteString(":\n")
	for i, c := range list.Controls {
		b.WriteString(strings.Repeat("  ", min(c.Depth, 12)))
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteByte(' ')
		b.WriteString(c.Role)
		if c.Name != "" {
			b.WriteByte(' ')
			b.WriteString(strconv.Quote(c.Name))
		}
		if c.Value != "" {
			b.WriteString(" = ")
			b.WriteString(strconv.Quote(c.Value))
		}
		if c.Visible {
			fmt.Fprintf(&b, " (%d, %d)", c.X, c.Y)
			if !c.Primary {
				fmt.Fprintf(&b, " on display %d", c.DisplayID)
			}
		}
		for _, is := range []struct {
			set  bool
			word string
		}{{c.Disabled, "disabled"}, {c.Focused, "focused"}, {c.Selected, "selected"}} {
			if is.set {
				b.WriteByte(' ')
				b.WriteString(is.word)
			}
		}
		// Nearly every control has a menu, so it goes without saying, as pressing does.
		rest := slices.DeleteFunc(slices.Clone(c.Actions), func(action string) bool { return action == "press" || action == "show menu" })
		if len(rest) > 0 {
			b.WriteString(" [")
			b.WriteString(strings.Join(rest, ", "))
			b.WriteByte(']')
		}
		b.WriteByte('\n')
	}
	if list.More {
		b.WriteString("There is more; narrow it with search.")
	}
	return strings.TrimSpace(b.String())
}
