//go:build !js

package mcp

import (
	"context"
	"encoding/base64"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/browsertools"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BrowserTools is the daemon's browser tool broker as the MCP tools use it.
type BrowserTools interface {
	Enabled() bool
	ListHosts() []protocol.BrowserHostTarget
	Execute(ctx context.Context, in browsertools.ExecuteInput) protocol.BrowserAutomationResponse
}

type browserCallerContext struct {
	SessionID   string `json:"sessionId,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	BrowserID   string `json:"browserId,omitempty"`
}

type browserToolStructured struct {
	OK      bool                              `json:"ok"`
	Result  *protocol.BrowserAutomationResult `json:"result,omitempty"`
	Error   *protocol.BrowserAutomationError  `json:"error,omitempty"`
	Dialogs []protocol.BrowserDialogEvent     `json:"dialogs,omitempty"`
	Context browserCallerContext              `json:"context"`
}

type browserListHostsInput struct{}

type browserListTabsInput struct{}

type browserNewTabInput struct {
	URL           string `json:"url,omitempty" jsonschema:"An HTTP or HTTPS URL. A URL without a scheme uses HTTP."`
	BrowserHostID string `json:"browserHostId,omitempty" jsonschema:"Destination ID from browser_list_hosts."`
}

type browserTabInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
}

type browserResizeInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	Width     int    `json:"width" jsonschema:"Viewport width in CSS pixels"`
	Height    int    `json:"height" jsonschema:"Viewport height in CSS pixels"`
}

type browserScreenshotInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	FullPage  bool   `json:"fullPage,omitempty" jsonschema:"Capture the whole scrollable page instead of the viewport"`
}

type browserLogsInput struct {
	BrowserID  string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	MaxEntries int    `json:"maxEntries,omitempty" jsonschema:"Maximum console and network entries each (default 50, max 200)"`
}

type browserWaitInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	Text      string `json:"text,omitempty" jsonschema:"Wait until the page text contains this (exactly one of text or url)"`
	URL       string `json:"url,omitempty" jsonschema:"Wait until the page URL contains this fragment (exactly one of text or url)"`
	TimeoutMs int    `json:"timeoutMs,omitempty" jsonschema:"Timeout in milliseconds (default 5000, max 30000)"`
}

type browserClickInput struct {
	BrowserID   string   `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	Ref         string   `json:"ref" jsonschema:"Element ref such as @e3 from the latest browser_snapshot"`
	Button      string   `json:"button,omitempty" jsonschema:"left (default), right or middle"`
	DoubleClick bool     `json:"doubleClick,omitempty" jsonschema:"Double-click instead of a single click"`
	Modifiers   []string `json:"modifiers,omitempty" jsonschema:"Held keys: Alt, Control, Meta, Shift"`
}

type browserFillInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	Ref       string `json:"ref" jsonschema:"Element ref such as @e3 from the latest browser_snapshot"`
	Value     string `json:"value" jsonschema:"Value to set"`
}

type browserTypeInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	Text      string `json:"text" jsonschema:"Text to type"`
	Ref       string `json:"ref,omitempty" jsonschema:"Element ref to type into; the focused element when omitted"`
}

type browserKeypressInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	Key       string `json:"key" jsonschema:"Key name as KeyboardEvent.key: Enter, Escape, Tab, Space, ArrowDown…"`
	Ref       string `json:"ref,omitempty" jsonschema:"Element ref to focus first; the focused element when omitted"`
}

type browserRefInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	Ref       string `json:"ref" jsonschema:"Element ref such as @e3 from the latest browser_snapshot"`
}

type browserSelectInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	Ref       string `json:"ref" jsonschema:"Ref of a select element from the latest browser_snapshot"`
	Value     string `json:"value" jsonschema:"Option value to choose"`
}

type browserDragInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	SourceRef string `json:"sourceRef" jsonschema:"Ref of the element to drag"`
	TargetRef string `json:"targetRef" jsonschema:"Ref of the element to drop onto"`
}

type browserUploadInput struct {
	BrowserID string   `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	Ref       string   `json:"ref" jsonschema:"Ref of a file input from the latest browser_snapshot"`
	FilePaths []string `json:"filePaths" jsonschema:"Files inside the session's workspace, absolute or relative to it"`
}

type browserScrollInput struct {
	BrowserID string  `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	DeltaX    float64 `json:"deltaX" jsonschema:"Horizontal scroll in CSS pixels"`
	DeltaY    float64 `json:"deltaY" jsonschema:"Vertical scroll in CSS pixels"`
	Ref       string  `json:"ref,omitempty" jsonschema:"Element ref to scroll over; the page when omitted"`
}

type browserNavigateInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	URL       string `json:"url" jsonschema:"An http(s) URL, or a scheme-less host URL treated as http"`
}

type browserEvaluateInput struct {
	BrowserID string `json:"browserId" jsonschema:"Tab ID from browser_new_tab or browser_list_tabs"`
	Function  string `json:"function" jsonschema:"JavaScript function source, e.g. (el) => el.textContent; it is called with the ref's element when ref is given"`
	Ref       string `json:"ref,omitempty" jsonschema:"Element ref passed to the function as its first argument"`
}

const browserIDHint = " Use browserId from browser_new_tab or browser_list_tabs."
const browserRefHint = " Refs come from the latest browser_snapshot of the same tab and expire when the page changes."

// registerBrowserTools adds Paseo's browser_* tool catalog.
func registerBrowserTools(c *catalog, am *session.Manager, bt BrowserTools) {
	caller := func(req *sdkmcp.CallToolRequest) browserCallerContext {
		var cc browserCallerContext
		cc.SessionID, _ = callerSessionID(c.caller, req, "")
		if cc.SessionID != "" && am != nil {
			if ag, ok := am.Get(cc.SessionID); ok {
				cc.Cwd = ag.Cwd
				cc.WorkspaceID = ag.WorkspaceID
			}
		}
		return cc
	}

	run := func(ctx context.Context, req *sdkmcp.CallToolRequest, cmd protocol.BrowserAutomationCommand, prepare func(cc browserCallerContext, in *browsertools.ExecuteInput) *protocol.BrowserAutomationResponse) (*sdkmcp.CallToolResult, any, error) {
		cc := caller(req)
		cc.BrowserID = cmd.BrowserID
		if bt == nil || !bt.Enabled() {
			return browserToolResult(protocol.BrowserFailure("", protocol.BrowserErrDisabled, "Browser tools are disabled.", false), cc), nil, nil
		}
		in := browsertools.ExecuteInput{Command: cmd, SessionID: cc.SessionID, Cwd: cc.Cwd, WorkspaceID: cc.WorkspaceID}
		if prepare != nil {
			if fail := prepare(cc, &in); fail != nil {
				return browserToolResult(*fail, cc), nil, nil
			}
		}
		return browserToolResult(bt.Execute(ctx, in), cc), nil, nil
	}

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_list_hosts",
		Description: "List connected Kaji browser hosts, including hosts with no tabs. Use a browserHostId from this list to choose where browser_new_tab opens.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, _ browserListHostsInput) (*sdkmcp.CallToolResult, any, error) {
		cc := caller(req)
		if bt == nil || !bt.Enabled() {
			return browserToolResult(protocol.BrowserFailure("", protocol.BrowserErrDisabled, "Browser tools are disabled.", false), cc), nil, nil
		}
		hosts := bt.ListHosts()
		return &sdkmcp.CallToolResult{
			Content:           []sdkmcp.Content{&sdkmcp.TextContent{Text: browsertools.SummarizeHosts(hosts)}},
			StructuredContent: map[string]any{"browserHosts": hosts},
		}, nil, nil
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_list_tabs",
		Description: "List open Kaji browser tabs for this session's workspace across connected browser hosts. Use returned browserId values with tab-scoped tools.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, _ browserListTabsInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_new_tab",
		Description: "Open a background browser tab in this session's workspace. Choose a browserHostId when multiple browser hosts can open tabs. Use the returned browserId for tab commands.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserNewTabInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: in.URL}, func(_ browserCallerContext, ex *browsertools.ExecuteInput) *protocol.BrowserAutomationResponse {
			ex.BrowserHostID = in.BrowserHostID
			return nil
		})
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_close_tab",
		Description: "Close a Kaji browser tab and clean up its web view." + browserIDHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserTabInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdCloseTab, BrowserID: in.BrowserID}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_resize",
		Description: "Resize a tab's viewport, to check a layout at phone or tablet dimensions." + browserIDHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserResizeInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdResize, BrowserID: in.BrowserID, Width: in.Width, Height: in.Height}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_snapshot",
		Description: "Return a model-readable accessibility snapshot of a Kaji browser tab with element refs." + browserIDHint + browserRefHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserTabInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: in.BrowserID}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_screenshot",
		Description: "Capture a PNG of a tab's viewport, or the full page with fullPage." + browserIDHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserScreenshotInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdScreenshot, BrowserID: in.BrowserID, FullPage: in.FullPage}, func(_ browserCallerContext, ex *browsertools.ExecuteInput) *protocol.BrowserAutomationResponse {
			// Full-page captures scroll and stitch several frames on the host.
			ex.Timeout = 30 * time.Second
			return nil
		})
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_logs",
		Description: "Read recent console messages and network entries (URL, timing, size and HTTP status) of a tab." + browserIDHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserLogsInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdLogs, BrowserID: in.BrowserID, MaxEntries: in.MaxEntries}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_wait",
		Description: "Wait until a tab contains text or reaches a URL fragment (exactly one of the two); waits up to 5s by default." + browserIDHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserWaitInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: in.BrowserID, Text: in.Text, URL: in.URL, TimeoutMs: in.TimeoutMs}, func(_ browserCallerContext, ex *browsertools.ExecuteInput) *protocol.BrowserAutomationResponse {
			if in.TimeoutMs > 0 {
				ex.Timeout = time.Duration(in.TimeoutMs+1000) * time.Millisecond
			}
			return nil
		})
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_click",
		Description: "Click an element in a Kaji browser tab: left, right or middle button, double-click, keyboard modifiers." + browserIDHint + browserRefHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserClickInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: in.BrowserID, Ref: in.Ref, Button: in.Button, DoubleClick: in.DoubleClick, Modifiers: in.Modifiers}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_fill",
		Description: "Set the value of an input-like element in a Kaji browser tab." + browserIDHint + browserRefHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserFillInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdFill, BrowserID: in.BrowserID, Ref: in.Ref, Value: in.Value}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_type",
		Description: "Type text into an element, or into the focused element when ref is omitted." + browserIDHint + browserRefHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserTypeInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdType, BrowserID: in.BrowserID, Ref: in.Ref, Text: in.Text}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_keypress",
		Description: "Press a key (Enter, Escape, Tab, Space, …) on an element, or on the focused element when ref is omitted." + browserIDHint + browserRefHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserKeypressInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdKeypress, BrowserID: in.BrowserID, Ref: in.Ref, Key: in.Key}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_hover",
		Description: "Hover an element in a Kaji browser tab." + browserIDHint + browserRefHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserRefInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdHover, BrowserID: in.BrowserID, Ref: in.Ref}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_select",
		Description: "Choose an option in a <select> element." + browserIDHint + browserRefHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserSelectInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSelect, BrowserID: in.BrowserID, Ref: in.Ref, Value: in.Value}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_drag",
		Description: "Drag one element onto another." + browserIDHint + browserRefHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserDragInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdDrag, BrowserID: in.BrowserID, SourceRef: in.SourceRef, TargetRef: in.TargetRef}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_upload",
		Description: "Set files on a file input. Paths must be inside the session's workspace." + browserIDHint + browserRefHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserUploadInput) (*sdkmcp.CallToolResult, any, error) {
		cmd := protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdUpload, BrowserID: in.BrowserID, Ref: in.Ref, FilePaths: in.FilePaths}
		return run(ctx, req, cmd, func(cc browserCallerContext, ex *browsertools.ExecuteInput) *protocol.BrowserAutomationResponse {
			if len(in.FilePaths) == 0 {
				return nil
			}
			files, err := browsertools.ResolveUploadFiles(cc.Cwd, in.FilePaths)
			if err != nil {
				f := protocol.BrowserFailure("", protocol.BrowserErrUnsupported, err.Error(), false)
				return &f
			}
			ex.Command.Files = files
			paths := make([]string, 0, len(files))
			for _, f := range files {
				paths = append(paths, f.Path)
			}
			ex.Command.FilePaths = paths
			return nil
		})
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_scroll",
		Description: "Scroll the page, or the scrollable area under an element with ref." + browserIDHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserScrollInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdScroll, BrowserID: in.BrowserID, Ref: in.Ref, DeltaX: in.DeltaX, DeltaY: in.DeltaY}, nil)
	})

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_navigate",
		Description: "Navigate a Kaji browser tab to an http(s) URL; a scheme-less host URL is treated as http." + browserIDHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserNavigateInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNavigate, BrowserID: in.BrowserID, URL: in.URL}, nil)
	})

	for _, nav := range []struct{ name, command, desc string }{
		{"browser_back", protocol.BrowserCmdBack, "Go back in a Kaji browser tab; errors when there is no history to go to."},
		{"browser_forward", protocol.BrowserCmdForward, "Go forward in a Kaji browser tab; errors when there is no forward entry."},
		{"browser_reload", protocol.BrowserCmdReload, "Reload a Kaji browser tab."},
	} {
		command := nav.command
		addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{Name: nav.name, Description: nav.desc + browserIDHint},
			func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserTabInput) (*sdkmcp.CallToolResult, any, error) {
				return run(ctx, req, protocol.BrowserAutomationCommand{Command: command, BrowserID: in.BrowserID}, nil)
			})
	}

	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_evaluate",
		Description: "Run a JavaScript function in a Kaji browser tab. With ref, the resolved element is passed as the first argument. Results return as bounded JSON." + browserIDHint + browserRefHint,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserEvaluateInput) (*sdkmcp.CallToolResult, any, error) {
		return run(ctx, req, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdEvaluate, BrowserID: in.BrowserID, Ref: in.Ref, Function: in.Function}, nil)
	})
}

func browserToolResult(resp protocol.BrowserAutomationResponse, cc browserCallerContext) *sdkmcp.CallToolResult {
	structured := browsertools.StructuredResult(resp)
	res := &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: browsertools.Summarize(resp)}},
		StructuredContent: browserToolStructured{
			OK:      resp.OK,
			Result:  structured.Result,
			Error:   resp.Error,
			Dialogs: resp.Dialogs,
			Context: cc,
		},
		IsError: !resp.OK,
	}
	if resp.OK && resp.Result != nil && resp.Result.Command == protocol.BrowserCmdScreenshot && resp.Result.DataBase64 != "" {
		if png, err := base64.StdEncoding.DecodeString(resp.Result.DataBase64); err == nil {
			res.Content = append(res.Content, &sdkmcp.ImageContent{Data: png, MIMEType: resp.Result.MimeType})
		}
	}
	return res
}
