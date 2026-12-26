package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RenameTerminal sets a terminal's title; it then no longer follows the titles its shell sets.
func (c *Client) RenameTerminal(ctx context.Context, terminalID, title string) (protocol.TerminalInfo, error) {
	var out protocol.TerminalInfo
	err := c.Call(ctx, protocol.MsgTerminalRenameReq, protocol.TerminalRenameRequest{TerminalID: terminalID, Title: title}, &out)
	return out, err
}

// SendTerminalInput writes data to a terminal as if typed.
func (c *Client) SendTerminalInput(ctx context.Context, terminalID, data string) error {
	return c.Call(ctx, protocol.MsgTerminalInputReq, protocol.TerminalInputRequest{TerminalID: terminalID, Data: data}, nil)
}

// FocusTerminal tells the daemon the user is looking at a terminal, which clears its finished or needs-input attention; it reports whether there was any.
func (c *Client) FocusTerminal(ctx context.Context, terminalID string) (bool, error) {
	var out struct {
		Cleared bool `json:"cleared"`
	}
	err := c.Call(ctx, protocol.MsgTerminalFocusReq, map[string]string{"terminalId": terminalID}, &out)
	return out.Cleared, err
}

// RunningTerminals tells which of the terminals run a program that closing them would end.
func (c *Client) RunningTerminals(ctx context.Context, terminalIDs []string) ([]protocol.RunningTerminal, error) {
	var out protocol.TerminalRunningResult
	err := c.Call(ctx, protocol.MsgTerminalRunningReq, protocol.TerminalRunningRequest{TerminalIDs: terminalIDs}, &out)
	return out.Running, err
}

// CaptureTerminalLines captures the selected lines of a terminal's scrollback and screen.
func (c *Client) CaptureTerminalLines(ctx context.Context, req protocol.TerminalCaptureRequest) (protocol.TerminalCaptureResult, error) {
	var out protocol.TerminalCaptureResult
	err := c.Call(ctx, protocol.MsgTerminalCaptureReq, req, &out)
	return out, err
}
