//go:build !js

package providers

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"slices"
)

// runFakeOpenCode2 emulates OpenCode 2: it reports its version and speaks ACP. session/load streams the earlier conversation again and session/resume does not; FAKE_NO_RESUME hides session/resume. A prompt answers with the MCP servers the session was opened with, and every method called is appended to FAKE_CALLS.
func runFakeOpenCode2() {
	if slices.Contains(os.Args, "--version") {
		fmt.Println("opencode v2.5.1")
		return
	}
	if !slices.Contains(os.Args, "acp") {
		os.Exit(3)
	}
	enc := json.NewEncoder(os.Stdout)
	reply := func(id json.RawMessage, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	say := func(text string) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "ses_2", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}}})
	}
	noResume := os.Getenv("FAKE_NO_RESUME") != ""
	servers := ""
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var msg rpcEnvelope
		if json.Unmarshal(sc.Bytes(), &msg) != nil || msg.Method == "" {
			continue
		}
		if f, err := os.OpenFile(os.Getenv("FAKE_CALLS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, _ = fmt.Fprintln(f, msg.Method)
			_ = f.Close()
		}
		var params struct {
			McpServers []struct {
				Name    string              `json:"name"`
				URL     string              `json:"url"`
				Headers []map[string]string `json:"headers"`
			} `json:"mcpServers"`
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		for _, s := range params.McpServers {
			servers += s.Name + " " + s.URL
			for _, h := range s.Headers {
				servers += " " + h["name"] + "=" + h["value"]
			}
		}
		switch msg.Method {
		case "initialize":
			caps := map[string]any{"resume": map[string]any{}}
			if noResume {
				caps = map[string]any{}
			}
			reply(msg.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true, "sessionCapabilities": caps}})
		case "session/new":
			reply(msg.ID, map[string]any{"sessionId": "ses_2"})
		case "session/resume":
			reply(msg.ID, map[string]any{})
		case "session/load":
			say("EARLIER REPLY ")
			reply(msg.ID, map[string]any{})
		case "session/prompt":
			say(params.Prompt[len(params.Prompt)-1].Text + "|" + servers)
			reply(msg.ID, map[string]any{"stopReason": "end_turn"})
		default:
			reply(msg.ID, map[string]any{})
		}
	}
}
