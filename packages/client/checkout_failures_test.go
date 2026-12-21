//go:build !js

package client_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestCommitHookFailureCrossesRPC checks that a typed checkout failure reaches the client with its code and hook output.
func TestCommitHookFailureCrossesRPC(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("config", "user.email", "test@kaji.dev")
	git("config", "user.name", "Kaji Test")
	if err := os.WriteFile(filepath.Join(dir, ".git", "hooks", "pre-commit"), []byte("#!/bin/sh\necho 'lint: main.go:3: unused import'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "main.go")

	err = cl.Commit(ctx, dir, "feat: add main")
	var ce *protocol.CheckoutError
	if !errors.As(err, &ce) || ce.Code != protocol.CheckoutErrCommitHookFailed {
		t.Fatalf("expected COMMIT_HOOK_FAILED, got %T %v", err, err)
	}
	if !strings.Contains(ce.Output, "lint: main.go:3: unused import") || ce.Message != "Lint failed during commit" {
		t.Fatalf("typed error lost its details: %+v", ce)
	}
}
