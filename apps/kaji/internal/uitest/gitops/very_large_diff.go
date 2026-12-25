//go:build !js

package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// VeryLargeDiff covers a change over the diff's size cap: a table too large to carry whole still shows the edit at its end, and the files there was no room for say so and load on request, on the desktop and on a phone.
func VeryLargeDiff(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)

	// A short neutral path keeps the machine's temp directory out of screenshots.
	repo, err := os.MkdirTemp("/tmp", "price-tables-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	write := func(rel, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// table is a price table of n rows of 24 bytes, whose last row has the given price.
	table := func(n, last int) string {
		var b strings.Builder
		for i := range n - 1 {
			fmt.Fprintf(&b, "item-%06d,in stock,100\n", i)
		}
		fmt.Fprintf(&b, "item-%06d,in stock,%d\n", n-1, last)
		return b.String()
	}
	// The whole catalog is over the cap for one file, and three regions are over the cap for the diff.
	tables := []struct {
		name string
		rows int
	}{{"all.csv", 25000}, {"eu.csv", 15000}, {"jp.csv", 15000}, {"uk.csv", 15000}, {"us.csv", 15000}}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	for _, f := range tables {
		write(f.name, table(f.rows, 100))
	}
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	for _, f := range tables {
		write(f.name, table(f.rows, 125))
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		Title:          "Raise prices",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Raise prices"},
		InitialPrompt:  "Summarize this workspace",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}
	wsID := res.Workspace.ID
	start := func(size core.Size, idiom core.Idiom) *nsgotest.App {
		return nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		}, fixture.EnglishStorage(nil), nsgotest.Size(size.Width, size.Height), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(idiom))
	}

	app := start(core.Size{Width: 1280, Height: 860}, core.IdiomDesktop)
	app.WaitFor("id:ws-row-"+wsID, 20*time.Second)
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:diff-file-all.csv", 10*time.Second)
	app.WaitFor("id:diff-file-eu.csv >> id:diff-viewer", 5*time.Second)
	app.Settle()
	app.Screenshot("very-large-diff/desktop")

	// The catalog's edit is past the point its contents would be cut at.
	app.WaitFor("id:diff-file-all.csv >> id:diff-viewer-patch >> text:/item-024999,in stock,125/", 5*time.Second)
	app.WaitFor("id:diff-file-jp.csv >> id:diff-viewer", 3*time.Second)
	for _, name := range []string{"uk.csv", "us.csv"} {
		app.WaitFor("id:diff-file-"+name+` >> id:diff-file-notice >> text:"Too many changes; this file was not loaded"`, 3*time.Second)
		app.WaitFor("id:diff-file-load-"+name, 3*time.Second)
	}
	app.ScrollIntoView("id:diff-file-load-us.csv")
	app.Press("id:diff-file-load-us.csv")
	app.WaitFor("id:diff-file-us.csv >> id:diff-viewer >> text:/item-014999,in stock,125/", 10*time.Second)
	app.WaitForGone("id:diff-file-load-us.csv", 3*time.Second)
	app.WaitFor("id:diff-file-load-uk.csv", 3*time.Second)
	app.Settle()
	app.Screenshot("very-large-diff/desktop-loaded")

	// An edit after a file was marked viewed opens it again, though its line counts stay the same and its text was never loaded.
	app.Press("id:diff-file-viewed-uk.csv")
	app.WaitForGone("id:diff-file-load-uk.csv", 3*time.Second)
	write("uk.csv", table(15000, 130))
	app.WaitFor("id:diff-file-uk.csv >> text:Changed", 25*time.Second)
	app.WaitFor("id:diff-file-load-uk.csv", 3*time.Second)

	phone := start(core.Size{Width: 390, Height: 844}, core.IdiomPhone)
	phone.WaitFor("id:tab-bar", 8*time.Second)
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, wsID)
	phone.Press("id:ws-row-" + wsID)
	phone.WaitFor("id:thread-diff", 10*time.Second)
	phone.Press("id:thread-diff")
	phone.WaitFor("id:diff-files", 5*time.Second)
	phone.Press("id:diff-files")
	phone.WaitFor("id:diff-list-us.csv", 5*time.Second)
	phone.Press("id:diff-list-us.csv")
	phone.WaitForGone("id:diff-list-us.csv", 3*time.Second)
	phone.Settle()
	phone.Screenshot("very-large-diff/phone")
	phone.WaitFor(`id:diff-file-notice >> text:"Too many changes; this file was not loaded"`, 3*time.Second)
	phone.Press("id:diff-file-load")
	phone.WaitFor("id:diff-viewer >> text:/item-014999,in stock,125/", 10*time.Second)
	phone.WaitForGone("id:diff-file-notice", 3*time.Second)
}
