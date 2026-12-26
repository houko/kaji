//go:build !js

package providers

import (
	"strings"
	"testing"
)

func TestIsPassingError(t *testing.T) {
	// The Claude Code 2.1.358 and Codex texts were recorded against a local server that refused every request.
	for text, want := range map[string]bool{
		"API Error: 529 Overloaded. This is a server-side issue, usually temporary — try again in a moment. If it persists, check your inference gateway (127.0.0.1:47311).":          true,
		"API Error: 503 Service unavailable. This is a server-side issue, usually temporary — try again in a moment. If it persists, check your inference gateway (127.0.0.1:47312).": true,
		"API Error: Connection dropped (ECONNRESET). Check the gateway set in ANTHROPIC_BASE_URL, then try again.":                                                                    true,
		"API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)":                                                                                              true,
		"unexpected status 503 Service Unavailable: Service unavailable, url: http://127.0.0.1:47341/v1/responses":                                                                    true,
		"stream disconnected before completion: error sending request":                                                                                                                true,
		"exceeded retry limit, last status: 429 Too Many Requests. Try again later. If this keeps happening, check your provider's rate limits.":                                      true,
		`Post "https://api.example.com/v1/messages": dial tcp: lookup api.example.com: no such host`:                                                                                  true,

		"API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)":             false,
		"Failed to authenticate. API Error: 401 Service unavailable":                                        false,
		"API Error: 400 Service unavailable":                                                                false,
		"unexpected status 401 Unauthorized: Service unavailable, url: http://127.0.0.1:47344/v1/responses": false,
		"claude exited with error: signal: killed":                                                          false,
		"codex CLI not found on PATH; install Codex or choose another provider":                             false,
		"": false,
		"mcp server lost: connection reset by peer\n" + strings.Repeat("loading\n", 200) + "error: unknown model \"gpt-nope\"": false,
	} {
		if got := IsPassingError(text); got != want {
			t.Errorf("IsPassingError(%.90q) = %v, want %v", text, got, want)
		}
	}
}

func TestIsRefusedError(t *testing.T) {
	for text, want := range map[string]bool{
		"Failed to authenticate. API Error: 401 Service unavailable":                                            true,
		"Not logged in · Please run /login":                                                                     true,
		"There's an issue with the selected model (opus-9). It may not exist or you may not have access to it.": true,
		"unexpected status 404 Not Found: The model `gpt-nope` does not exist":                                  true,
		"error: unknown model \"gpt-nope\"":                                                                     true,
		"Your access token could not be refreshed. Please log out and sign in again.":                           true,

		"API Error: 529 Overloaded":                false,
		"API Error: 400 messages: text is empty":   false,
		"claude exited with error: signal: killed": false,
		"open /repo/main.go: file not found":       false,
		"":                                         false,
	} {
		if got := IsRefusedError(text); got != want {
			t.Errorf("IsRefusedError(%.90q) = %v, want %v", text, got, want)
		}
	}
}
