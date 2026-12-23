//go:build !js

package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The fake gh answers only once a second workspace asks too, so workspaces read one after another get no pull request.
func TestReadCheckoutsAtOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	bin, met := t.TempDir(), t.TempDir()
	script := strings.ReplaceAll(`#!/bin/sh
[ "$1 $2" = "pr view" ] || exit 1
: > "MET/$$"
n=0
while [ "$(ls "MET" | wc -l)" -lt 2 ]; do
  n=$((n+1)); [ $n -gt 60 ] && exit 1
  sleep 0.05
done
printf '{"number":9,"title":"%s","state":"OPEN","headRefName":"x","baseRefName":"main"}' "$(basename "$PWD")"
`, "MET", met)
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	root := t.TempDir()
	var list []protocol.Workspace
	for i := range 2 {
		name := fmt.Sprintf("task-%d", i)
		dir := filepath.Join(root, name)
		for _, args := range [][]string{{"init", "-q", "-b", name, dir}, {"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@kaji.local", "commit", "-q", "--allow-empty", "-m", "initial"}} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %s (%v)", args, out, err)
			}
		}
		list = append(list, protocol.Workspace{ID: name, Cwd: dir, BaseBranch: "main"})
	}
	(&Daemon{git: git.NewService()}).readCheckouts(context.Background(), list)
	for _, w := range list {
		st := w.CheckoutStatus
		if st == nil || st.Branch != w.ID || st.PullRequest == nil || st.PullRequest.Title != w.ID {
			t.Errorf("%s: %+v", w.ID, st)
		}
	}
}
