//go:build !js

package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLISearchQueryAndFile(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	host := d.WSURL()
	// The demo turn edits main.go, which the files index records.
	if _, err := runCLI(t, "--host", host, "-o", "json", "run", "--provider", "demo", "--cwd", t.TempDir(), "--title", "Greeting fix", "--wait-timeout", "30s", "tidy the greeting"); err != nil {
		t.Fatalf("run: %v", err)
	}

	out, err := runCLI(t, "--host", host, "--json", "search", "provider:demo", "greeting", "status:sleeping")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	var res protocol.SearchSessionsResponse
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("search output %q: %v", out, err)
	}
	if len(res.Matches) == 0 || res.Matches[0].MatchKind != protocol.SearchKindTitle || len(res.Warnings) != 1 {
		t.Fatalf("search result: %+v", res)
	}
	if out, err := runCLI(t, "--host", host, "search", "greeting", "-q"); err != nil || out != res.Matches[0].SessionID+"\n" {
		t.Fatalf("search -q = %q %v", out, err)
	}
	if out, err := runCLI(t, "--host", host, "provider", "ls", "-q"); err != nil || !slices.Contains(strings.Split(out, "\n"), "demo") {
		t.Fatalf("provider ls -q = %q %v", out, err)
	}
	if out, err := runCLI(t, "--host", host, "search", "provider:codex", "greeting"); err != nil || !strings.Contains(out, "No matches.") {
		t.Fatalf("provider filter: %q %v", out, err)
	}

	out, err = runCLI(t, "--host", host, "--json", "search", "--file", "main.go")
	if err != nil {
		t.Fatalf("search --file: %v", err)
	}
	var found protocol.FindSessionsResponse
	if err := json.Unmarshal([]byte(out), &found); err != nil {
		t.Fatalf("find output %q: %v", out, err)
	}
	if len(found.Rows) != 1 || found.Rows[0].SessionTitle != "Greeting fix" || found.Rows[0].Path != "main.go" {
		t.Fatalf("search --file: %+v", found)
	}
	if _, err := runCLI(t, "--host", host, "search"); err == nil {
		t.Fatal("search without a query or --file should fail")
	}
}
