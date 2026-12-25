//go:build !js

package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// withStdin runs fn with text as the command's standard input.
func withStdin(t *testing.T, text string, fn func()) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = in
	defer func() {
		os.Stdin = old
		_ = in.Close()
	}()
	fn()
}

// stderrOf returns what fn writes to standard error.
func stderrOf(t *testing.T, fn func()) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stderr")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = out
	defer func() {
		os.Stderr = old
		_ = out.Close()
	}()
	fn()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCLIProviderConfigureAndVerify(t *testing.T) {
	f := newConversationFixture(t)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[{"id":"first"},{"id":"second"}]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"KAJI_OK\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(service.Close)
	url := service.URL + "/v1"
	options := func() map[string]any {
		t.Helper()
		cfg, err := f.cl.GetDaemonConfig(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Providers["kaji"].Options
	}

	var out struct {
		Status string `json:"status"`
		Models int    `json:"models"`
	}
	withStdin(t, "test-key\n", func() { f.ok(&out, "provider", "configure", "kaji", "--url", url, "--key") })
	if out.Status != string(protocol.ProviderStatusReady) || out.Models != 2 || options()[protocol.KajiAgentOptionBaseURL] != url {
		t.Fatalf("configure = %+v, options %v", out, options())
	}
	f.ok(nil, "provider", "verify", "kaji/first")
	f.fails("does not offer that model", "provider", "verify", "kaji/nosuch")

	f.fails("unknown --api", "provider", "configure", "kaji", "--api", "nosuch")
	f.fails("--url must start", "provider", "configure", "kaji", "--url", "ftp://x")
	f.fails("NSGo Bot", "provider", "configure", "kaji", "--address", "bot.example.com")
	f.fails("no service to configure", "provider", "configure", "claude", "--url", url)
	if options()[protocol.KajiAgentOptionBaseURL] != url {
		t.Fatalf("a refused change was stored: %v", options())
	}

	// The key belongs to the service it was entered for, so another one must not receive it.
	leaked := make(chan string, 16)
	stranger := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth == "Bearer test-key" {
			leaked <- auth
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"local"}]}`)
	}))
	t.Cleanup(stranger.Close)
	f.ok(&out, "provider", "configure", "kaji", "--url", stranger.URL+"/v1")
	if len(leaked) != 0 || out.Models != 1 {
		t.Fatalf("the new service got the old key %d times; configure = %+v", len(leaked), out)
	}

	f.ok(&out, "provider", "configure", "kaji", "--remove-key", "--url", "")
	if _, ok := options()[protocol.KajiAgentOptionBaseURL]; ok || out.Status == string(protocol.ProviderStatusReady) {
		t.Fatalf("unconfigured: %+v, options %v", out, options())
	}
	f.fails("is not usable", "provider", "verify", "kaji")
	f.fails("built-in demo agent", "provider", "verify", "demo")

	const removed = "saved API key was removed"
	if text := stderrOf(t, func() { f.ok(nil, "provider", "configure", "kaji", "--url", stranger.URL+"/v1") }); strings.Contains(text, removed) {
		t.Fatalf("there was no key to remove: %q", text)
	}
	withStdin(t, "test-key\n", func() { f.ok(nil, "provider", "configure", "kaji", "--url", url, "--key") })
	if text := stderrOf(t, func() { f.ok(nil, "provider", "configure", "kaji", "--url", stranger.URL+"/v1") }); !strings.Contains(text, removed) {
		t.Fatalf("the removed key was not mentioned: %q", text)
	}
}
