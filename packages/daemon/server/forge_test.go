//go:build !js

package server_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeGlabScript answers the glab calls the forge layer makes with demo data.
const fakeGlabScript = `#!/bin/sh
case "$*" in
  "issue list"*) echo '[{"iid":4,"title":"Engine overheats","web_url":"https://gitlab.com/acme/rocket/-/issues/4","state":"opened","updated_at":"2026-11-01T00:00:00Z"}]' ;;
  "mr list"*) echo '[{"iid":9,"title":"Engine cooling","web_url":"https://gitlab.com/acme/rocket/-/merge_requests/9","state":"opened","source_branch":"cool","target_branch":"main","updated_at":"2026-11-02T00:00:00Z"}]' ;;
  "issue view 4 -F json") echo '{"iid":4,"title":"Engine overheats","description":"Temp > 900K","web_url":"https://gitlab.com/acme/rocket/-/issues/4","state":"opened"}' ;;
  *) echo "unexpected glab call: $*" >&2; exit 1 ;;
esac
`

func TestForgeRPCsWithGitLabRemote(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "glab"), []byte(fakeGlabScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-b", "main"}, {"remote", "add", "origin", "git@gitlab.com:acme/rocket.git"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	info, err := cl.ForgeInfo(ctx, repo)
	if err != nil || info == nil || info.ID != "gitlab" || info.WebURL != "https://gitlab.com/acme/rocket" || !info.CLIInstalled {
		t.Fatalf("forge info = %+v, %v", info, err)
	}
	issues, err := cl.ListForgeIssues(ctx, repo, "open", 10)
	if err != nil || len(issues) != 1 || issues[0].Provider != "gitlab" || issues[0].State != "open" {
		t.Fatalf("issues = %+v, %v", issues, err)
	}
	items, err := cl.SearchForgeItems(ctx, protocol.ForgeSearchRequest{Cwd: repo, Query: "engine"})
	if err != nil || len(items) != 2 || items[0].Number != 9 || items[0].Kind != protocol.ForgeItemChangeRequest {
		t.Fatalf("search = %+v, %v", items, err)
	}
	item, err := cl.GetForgeItem(ctx, repo, protocol.ForgeItemIssue, 4)
	if err != nil || item.Body != "Temp > 900K" || item.URL != "https://gitlab.com/acme/rocket/-/issues/4" {
		t.Fatalf("item = %+v, %v", item, err)
	}
	if err := cl.SetChangeRequestAutoMerge(ctx, protocol.ForgeAutoMergeRequest{Cwd: repo, Number: 9, Method: "octopus", Enabled: true}); err == nil {
		t.Fatal("expected unsupported merge method error")
	}

	plain := t.TempDir()
	if out, err := exec.Command("git", "-C", plain, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if info, err := cl.ForgeInfo(ctx, plain); err != nil || info != nil {
		t.Fatalf("plain repo forge = %+v, %v", info, err)
	}
	if _, err := cl.SearchForgeItems(ctx, protocol.ForgeSearchRequest{Cwd: plain}); err == nil {
		t.Fatal("expected no-forge error")
	}
}
