//go:build !js

package automationcmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/terminal/agenthooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewHooksCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "hooks <agent> <event>",
		Short: "Report an agent hook event's activity to the Kaji terminal it runs in",
		Long:  "Run by the hooks Kaji installs into Claude Code, Codex and OpenCode. Inside a Kaji terminal it maps the event to running, idle or needs-input and reports it to the terminal's activity endpoint; elsewhere it forwards the raw event to the local daemon's /hooks/activity. Failures are ignored, so hooks never break the agent.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			terminalID := os.Getenv("KAJI_TERMINAL_ID")
			token := os.Getenv("KAJI_ACTIVITY_TOKEN")
			url := os.Getenv("KAJI_TERMINAL_ACTIVITY_URL")
			if terminalID != "" && token != "" && url != "" {
				state := agenthooks.ResolveActivity(args[0], args[1], readHookInput)
				if state == "" {
					return nil
				}
				payload, _ := json.Marshal(protocol.TerminalActivityReport{TerminalID: terminalID, Token: token, State: state})
				cli := &http.Client{Timeout: 500 * time.Millisecond}
				resp, err := cli.Post(url, "application/json", bytes.NewReader(payload))
				if err == nil {
					_ = resp.Body.Close()
				}
				return nil
			}
			// Terminals without an activity token (started before activity endpoints existed) and hooks outside Kaji terminals report through the daemon's authenticated /hooks/activity route.
			if url == "" || token == "" {
				ws, err := cmdutil.ResolveWSURL()
				if err != nil {
					return nil
				}
				url = strings.Replace(strings.Replace(ws, "wss://", "https://", 1), "ws://", "http://", 1)
				url = strings.TrimSuffix(url, "/ws") + "/hooks/activity"
			}
			payload, _ := json.Marshal(map[string]string{
				"terminalId": terminalID,
				"provider":   args[0],
				"event":      args[1],
				"state":      hookActivityState(args[0], args[1], os.Stdin),
			})
			req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
			if err != nil {
				return nil
			}
			req.Header.Set("Content-Type", "application/json")
			if authToken := cmdutil.LocalAuthToken(url); authToken != "" {
				req.Header.Set("Authorization", "Bearer "+authToken)
			}
			cli := &http.Client{Timeout: 800 * time.Millisecond}
			resp, err := cli.Do(req)
			if err == nil {
				_ = resp.Body.Close()
			}
			return nil
		},
	}
}

// readHookInput reads the JSON an agent pipes to its hook, giving up after a moment so a hook never hangs the agent; a terminal on stdin gives nothing.
func readHookInput() string {
	if st, err := os.Stdin.Stat(); err != nil || st.Mode()&os.ModeCharDevice != 0 {
		return ""
	}
	ch := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		ch <- b
	}()
	select {
	case b := <-ch:
		return string(b)
	case <-time.After(500 * time.Millisecond):
		return ""
	}
}
