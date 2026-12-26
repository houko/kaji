package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Browser automation host protocol, ported from Paseo's browser-automation RPC schemas: a UI client that hosts web views registers as a browser host, the daemon's broker routes browser_* tool commands to the host that owns the target tab, and the host answers with a correlated response.
const (
	MsgBrowserHostRegisterReq        = "browser.host.register.request"
	MsgBrowserHostRegisterResp       = "browser.host.register.response"
	MsgBrowserAutomationExecuteEvent = "browser.automation.execute.request"
	MsgBrowserAutomationResultReq    = "browser.automation.execute.response"
	MsgBrowserAutomationResultResp   = "browser.automation.execute.ack"
)

// Browser automation command names.
const (
	BrowserCmdListTabs   = "list_tabs"
	BrowserCmdNewTab     = "new_tab"
	BrowserCmdSnapshot   = "snapshot"
	BrowserCmdClick      = "click"
	BrowserCmdFill       = "fill"
	BrowserCmdWait       = "wait"
	BrowserCmdType       = "type"
	BrowserCmdKeypress   = "keypress"
	BrowserCmdNavigate   = "navigate"
	BrowserCmdBack       = "back"
	BrowserCmdForward    = "forward"
	BrowserCmdReload     = "reload"
	BrowserCmdScreenshot = "screenshot"
	BrowserCmdUpload     = "upload"
	BrowserCmdSelect     = "select"
	BrowserCmdHover      = "hover"
	BrowserCmdDrag       = "drag"
	BrowserCmdLogs       = "logs"
	BrowserCmdEvaluate   = "evaluate"
	BrowserCmdScroll     = "scroll"
	BrowserCmdResize     = "resize"
	BrowserCmdCloseTab   = "close_tab"
)

// BrowserAutomationCommandNames lists every command a browser host may support, in Paseo's order.
var BrowserAutomationCommandNames = []string{
	BrowserCmdListTabs, BrowserCmdNewTab, BrowserCmdSnapshot, BrowserCmdClick, BrowserCmdFill,
	BrowserCmdWait, BrowserCmdType, BrowserCmdKeypress, BrowserCmdNavigate, BrowserCmdBack,
	BrowserCmdForward, BrowserCmdReload, BrowserCmdScreenshot, BrowserCmdUpload, BrowserCmdSelect,
	BrowserCmdHover, BrowserCmdDrag, BrowserCmdLogs, BrowserCmdEvaluate, BrowserCmdScroll,
	BrowserCmdResize, BrowserCmdCloseTab,
}

// Browser automation error codes.
const (
	BrowserErrDisabled      = "browser_disabled"
	BrowserErrNoHost        = "browser_no_host"
	BrowserErrHostAmbiguous = "browser_host_ambiguous"
	BrowserErrTabNotFound   = "browser_tab_not_found"
	BrowserErrTabClosed     = "browser_tab_closed"
	BrowserErrTimeout       = "browser_timeout"
	BrowserErrLoadFailed    = "browser_load_failed"
	BrowserErrNoFrame       = "screenshot_no_frame"
	BrowserErrDenied        = "browser_denied"
	BrowserErrUnsupported   = "browser_unsupported"
	BrowserErrStaleRef      = "browser_stale_ref"
	BrowserErrUnknown       = "browser_unknown_error"
)

// Limits shared by the daemon validation and the UI host.
const (
	BrowserWaitMaxTimeoutMs     = 30_000
	BrowserWaitDefaultTimeoutMs = 5_000
	BrowserLogsDefaultEntries   = 50
	BrowserLogsMaxEntries       = 200
	BrowserUploadMaxBytes       = 5 << 20 // base64 must fit the 8 MB outbound session frame budget
	// BrowserScreenshotMaxBytes caps a screenshot PNG: its base64 inside the host's response, and again inside an E2EE frame, must stay under the daemon's 16 MB websocket read limit, which otherwise closes the whole UI connection.
	BrowserScreenshotMaxBytes = 8 << 20
)

// BrowserHostRegistration is sent by a UI client that can host browser tabs.
type BrowserHostRegistration struct {
	HostKind          string   `json:"hostKind"`
	Label             string   `json:"label,omitempty"`
	InstanceID        string   `json:"instanceId,omitempty"`
	SupportedCommands []string `json:"supportedCommands"`
}

// BrowserHostRegisterResponse returns the opaque host ID the broker assigned.
type BrowserHostRegisterResponse struct {
	BrowserHostID string `json:"browserHostId"`
}

// BrowserHostTarget describes a registered browser host as sessions see it.
type BrowserHostTarget struct {
	BrowserHostID string `json:"browserHostId"`
	Label         string `json:"label"`
	CanOpenTabs   bool   `json:"canOpenTabs"`
}

// BrowserUploadFile is a workspace file the daemon read for browser_upload.
type BrowserUploadFile struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	MimeType   string `json:"mimeType,omitempty"`
	DataBase64 string `json:"dataBase64"`
}

// BrowserAutomationCommand is the flattened union of Paseo's per-command args.
type BrowserAutomationCommand struct {
	Command     string              `json:"command"`
	BrowserID   string              `json:"browserId,omitempty"`
	URL         string              `json:"url,omitempty"`
	Ref         string              `json:"ref,omitempty"`
	Button      string              `json:"button,omitempty"`
	DoubleClick bool                `json:"doubleClick,omitempty"`
	Modifiers   []string            `json:"modifiers,omitempty"`
	Value       string              `json:"value,omitempty"`
	Text        string              `json:"text,omitempty"`
	Key         string              `json:"key,omitempty"`
	TimeoutMs   int                 `json:"timeoutMs,omitempty"`
	FullPage    bool                `json:"fullPage,omitempty"`
	FilePaths   []string            `json:"filePaths,omitempty"`
	Files       []BrowserUploadFile `json:"files,omitempty"`
	SourceRef   string              `json:"sourceRef,omitempty"`
	TargetRef   string              `json:"targetRef,omitempty"`
	MaxEntries  int                 `json:"maxEntries,omitempty"`
	Function    string              `json:"function,omitempty"`
	DeltaX      float64             `json:"deltaX,omitempty"`
	DeltaY      float64             `json:"deltaY,omitempty"`
	Width       int                 `json:"width,omitempty"`
	Height      int                 `json:"height,omitempty"`
}

// BrowserAutomationRequest is pushed from the daemon to the browser host that should run Command.
type BrowserAutomationRequest struct {
	RequestID   string                   `json:"requestId"`
	SessionID   string                   `json:"sessionId,omitempty"`
	Cwd         string                   `json:"cwd,omitempty"`
	WorkspaceID string                   `json:"workspaceId,omitempty"`
	Command     BrowserAutomationCommand `json:"command"`
}

// BrowserTabInfo describes one browser tab.
type BrowserTabInfo struct {
	BrowserID    string             `json:"browserId"`
	WorkspaceID  string             `json:"workspaceId,omitempty"`
	URL          string             `json:"url"`
	Title        string             `json:"title"`
	IsActive     bool               `json:"isActive"`
	IsLoading    bool               `json:"isLoading"`
	CanGoBack    bool               `json:"canGoBack,omitempty"`
	CanGoForward bool               `json:"canGoForward,omitempty"`
	BrowserHost  *BrowserHostTarget `json:"browserHost,omitempty"`
}

// BrowserSnapshotStats summarizes an ARIA snapshot.
type BrowserSnapshotStats struct {
	NodeCount   int `json:"nodeCount"`
	RefCount    int `json:"refCount"`
	TextLength  int `json:"textLength"`
	IframeCount int `json:"iframeCount,omitempty"`
	MaxDepth    int `json:"maxDepth,omitempty"`
}

// BrowserConsoleLogEntry is one captured console message or page error.
type BrowserConsoleLogEntry struct {
	Level     string  `json:"level"`
	Message   string  `json:"message"`
	Source    string  `json:"source,omitempty"`
	Line      int     `json:"line,omitempty"`
	Timestamp float64 `json:"timestamp"`
}

// BrowserNetworkLogEntry is one resource timing entry.
type BrowserNetworkLogEntry struct {
	URL          string  `json:"url"`
	Method       string  `json:"method,omitempty"`
	Status       int     `json:"status,omitempty"`
	Type         string  `json:"type,omitempty"`
	StartTime    float64 `json:"startTime"`
	Duration     float64 `json:"duration"`
	TransferSize float64 `json:"transferSize,omitempty"`
}

// BrowserDialogEvent reports a JavaScript dialog the host handled during a command.
type BrowserDialogEvent struct {
	Type         string  `json:"type"` // alert | confirm | prompt | beforeunload
	Message      string  `json:"message"`
	DefaultValue string  `json:"defaultValue,omitempty"`
	Action       string  `json:"action"` // accepted | dismissed
	Timestamp    float64 `json:"timestamp"`
}

// BrowserAutomationResult is the flattened union of Paseo's per-command results; Command names which fields apply.
type BrowserAutomationResult struct {
	Command     string             `json:"command"`
	BrowserID   string             `json:"browserId,omitempty"`
	WorkspaceID string             `json:"workspaceId,omitempty"`
	URL         string             `json:"url,omitempty"`
	Title       string             `json:"title,omitempty"`
	BrowserHost *BrowserHostTarget `json:"browserHost,omitempty"`

	Tabs []BrowserTabInfo `json:"tabs,omitempty"`

	Format    string                `json:"format,omitempty"`
	Snapshot  string                `json:"snapshot,omitempty"`
	Truncated bool                  `json:"truncated,omitempty"`
	Stats     *BrowserSnapshotStats `json:"stats,omitempty"`

	Ref       string   `json:"ref,omitempty"`
	SourceRef string   `json:"sourceRef,omitempty"`
	TargetRef string   `json:"targetRef,omitempty"`
	Key       string   `json:"key,omitempty"`
	Value     string   `json:"value,omitempty"`
	Matched   string   `json:"matched,omitempty"`
	FilePaths []string `json:"filePaths,omitempty"`
	X         *float64 `json:"x,omitempty"`
	Y         *float64 `json:"y,omitempty"`
	DeltaX    float64  `json:"deltaX,omitempty"`
	DeltaY    float64  `json:"deltaY,omitempty"`
	Width     int      `json:"width,omitempty"`
	Height    int      `json:"height,omitempty"`

	MimeType   string `json:"mimeType,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`

	Console []BrowserConsoleLogEntry `json:"console,omitempty"`
	Network []BrowserNetworkLogEntry `json:"network,omitempty"`

	ResultJSON string `json:"resultJson,omitempty"`
}

// BrowserAutomationError is a structured browser tool failure.
type BrowserAutomationError struct {
	Code         string              `json:"code"`
	Message      string              `json:"message"`
	Retryable    bool                `json:"retryable"`
	BrowserHosts []BrowserHostTarget `json:"browserHosts,omitempty"`
}

// BrowserAutomationResponse answers a BrowserAutomationRequest.
type BrowserAutomationResponse struct {
	RequestID string                   `json:"requestId"`
	OK        bool                     `json:"ok"`
	Result    *BrowserAutomationResult `json:"result,omitempty"`
	Error     *BrowserAutomationError  `json:"error,omitempty"`
	Dialogs   []BrowserDialogEvent     `json:"dialogs,omitempty"`
}

// BrowserFailure builds a failed response.
func BrowserFailure(requestID, code, message string, retryable bool) BrowserAutomationResponse {
	return BrowserAutomationResponse{
		RequestID: requestID,
		OK:        false,
		Error:     &BrowserAutomationError{Code: code, Message: message, Retryable: retryable},
	}
}

// BrowserSuccess builds a successful response.
func BrowserSuccess(requestID string, result BrowserAutomationResult) BrowserAutomationResponse {
	return BrowserAutomationResponse{RequestID: requestID, OK: true, Result: &result}
}

var (
	browserIDPattern  = regexp.MustCompile(`(?i)^(?:[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}|\d{13,}-[0-9a-f]+)$`)
	browserRefPattern = regexp.MustCompile(`^@e\d+$`)
	nonHTTPScheme     = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)
)

var (
	browserButtons   = map[string]bool{"left": true, "right": true, "middle": true}
	browserModifiers = map[string]bool{"Alt": true, "Control": true, "Meta": true, "Shift": true}
)

// IsBrowserID reports whether id is a tab ID as browser_new_tab and browser_list_tabs return them.
func IsBrowserID(id string) bool { return browserIDPattern.MatchString(id) }

// IsBrowserRef reports whether ref is a snapshot element ref such as @e3.
func IsBrowserRef(ref string) bool { return browserRefPattern.MatchString(ref) }

// NormalizeBrowserHTTPURL accepts an http(s) URL, or a scheme-less host URL which it treats as http, and returns "" for anything else.
func NormalizeBrowserHTTPURL(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	lower := strings.ToLower(v)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		if strings.ContainsAny(v, " \t\r\n") || nonHTTPScheme.MatchString(v) {
			return ""
		}
		v = "http://" + v
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return v
}

// ValidateBrowserCommand applies Paseo's per-command schema rules and fills defaults (button, maxEntries).
func ValidateBrowserCommand(cmd *BrowserAutomationCommand) error {
	known := false
	for _, n := range BrowserAutomationCommandNames {
		if n == cmd.Command {
			known = true
			break
		}
	}
	if !known {
		return fmt.Errorf("unknown browser command %q", cmd.Command)
	}
	if cmd.Command != BrowserCmdListTabs && cmd.Command != BrowserCmdNewTab && !IsBrowserID(cmd.BrowserID) {
		return errors.New("browserId must be a real id returned by browser_new_tab or browser_list_tabs")
	}
	needRef := func(ref, field string) error {
		if !IsBrowserRef(ref) {
			return fmt.Errorf("%s must be an element ref like @e1 from browser_snapshot", field)
		}
		return nil
	}
	optRef := func(ref string) error {
		if ref == "" {
			return nil
		}
		return needRef(ref, "ref")
	}
	switch cmd.Command {
	case BrowserCmdNewTab:
		if cmd.URL != "" {
			n := NormalizeBrowserHTTPURL(cmd.URL)
			if n == "" {
				return errors.New("URL must use http/https only")
			}
			cmd.URL = n
		}
	case BrowserCmdNavigate:
		n := NormalizeBrowserHTTPURL(cmd.URL)
		if n == "" {
			return errors.New("URL must use http/https only")
		}
		cmd.URL = n
	case BrowserCmdClick:
		if err := needRef(cmd.Ref, "ref"); err != nil {
			return err
		}
		if cmd.Button == "" {
			cmd.Button = "left"
		}
		if !browserButtons[cmd.Button] {
			return fmt.Errorf("button must be left, right or middle, not %q", cmd.Button)
		}
		for _, m := range cmd.Modifiers {
			if !browserModifiers[m] {
				return fmt.Errorf("modifier must be Alt, Control, Meta or Shift, not %q", m)
			}
		}
	case BrowserCmdFill, BrowserCmdSelect, BrowserCmdHover:
		if err := needRef(cmd.Ref, "ref"); err != nil {
			return err
		}
	case BrowserCmdType, BrowserCmdEvaluate, BrowserCmdScroll:
		if err := optRef(cmd.Ref); err != nil {
			return err
		}
		if cmd.Command == BrowserCmdEvaluate && strings.TrimSpace(cmd.Function) == "" {
			return errors.New("function must not be empty")
		}
	case BrowserCmdKeypress:
		if err := optRef(cmd.Ref); err != nil {
			return err
		}
		if cmd.Key == "" {
			return errors.New("key must not be empty")
		}
	case BrowserCmdWait:
		if (cmd.Text != "") == (cmd.URL != "") {
			return errors.New("browser_wait requires exactly one of text or url")
		}
		if cmd.TimeoutMs < 0 || cmd.TimeoutMs > BrowserWaitMaxTimeoutMs {
			return fmt.Errorf("timeoutMs must be between 1 and %d", BrowserWaitMaxTimeoutMs)
		}
	case BrowserCmdUpload:
		if err := needRef(cmd.Ref, "ref"); err != nil {
			return err
		}
		if len(cmd.FilePaths) == 0 {
			return errors.New("filePaths must list at least one file")
		}
	case BrowserCmdDrag:
		if err := needRef(cmd.SourceRef, "sourceRef"); err != nil {
			return err
		}
		if err := needRef(cmd.TargetRef, "targetRef"); err != nil {
			return err
		}
	case BrowserCmdLogs:
		if cmd.MaxEntries == 0 {
			cmd.MaxEntries = BrowserLogsDefaultEntries
		}
		if cmd.MaxEntries < 0 || cmd.MaxEntries > BrowserLogsMaxEntries {
			return fmt.Errorf("maxEntries must be between 1 and %d", BrowserLogsMaxEntries)
		}
	case BrowserCmdResize:
		if cmd.Width <= 0 || cmd.Height <= 0 {
			return errors.New("width and height must be positive integers")
		}
	}
	return nil
}
