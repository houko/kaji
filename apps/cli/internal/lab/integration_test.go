//go:build labintegration

package lab

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDevelopmentHandoff(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	base := t.TempDir()
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	l, err := openLab(base, "test-machine")
	require(err)
	defer func() {
		if l != nil {
			l.lock.Release()
		}
	}()
	reload := func() { t.Helper(); l.lock.Release(); l, err = openLab(base, "test-machine"); require(err) }
	first, second := stageBuilds(t, l, require)
	require(l.activate(ctx, first))
	cwd := t.TempDir()
	require(os.WriteFile(filepath.Join(cwd, "paseo.json"), []byte("{\"scripts\":{\"long\":\"sleep 90\"}}"), 0600))
	parent, err := l.launch(ctx, "original", cwd, "demo", "Review the workspace")
	require(err)
	addr := l.Groups["original"].Listen
	oldHome := l.home("original")
	newHome := l.home("next")
	defer func() {
		if err := devrelease.Shutdown(oldHome, false); err != nil {
			t.Error(err)
		}
		if err := devrelease.Shutdown(newHome, false); err != nil {
			t.Error(err)
		}
	}()
	connectGroup := func(name string) *client.Client { t.Helper(); cl, err := l.route(ctx, name); require(err); return cl }
	cl := connectGroup("original")
	defer cl.Close()
	wait := func(cl *client.Client, id string) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			a, err := cl.GetSession(ctx, id)
			require(err)
			if a.Status == protocol.SessionStatusIdle && len(a.QueuedMessages) == 0 {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("session failed to settle")
	}
	wait(cl, parent)
	a, err := cl.GetSession(ctx, parent)
	require(err)
	term, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: cwd, WorkspaceID: a.WorkspaceID, Rows: 24, Cols: 80})
	require(err)
	run, err := cl.StartScript(ctx, a.WorkspaceID, cwd, "long")
	require(err)
	require(l.child(ctx, "original", "demo", "Summarize the directory"))
	draft := filepath.Join(oldHome, "unsent.txt")
	require(os.WriteFile(draft, []byte("unfinished"), 0600))

	bad, err := os.MkdirTemp(l.Root, "broken-")
	require(err)
	m, err := l.Verify(second)
	require(err)
	require(os.Link(devrelease.Binary(l.Release(second), "kaji"), devrelease.Binary(bad, "kaji")))
	broken := []byte("not executable")
	require(os.WriteFile(devrelease.Binary(bad, "kaji-cli"), broken, 0700))
	m.Server = devrelease.Hash(broken)
	invalid, err := l.Publish(bad, m)
	require(err)
	if err = l.activate(ctx, invalid); err == nil || l.Active != first {
		t.Fatal("failed startup displaced working version")
	}
	require(l.activate(ctx, second))
	_, err = l.launch(ctx, "next", t.TempDir(), "demo", "Check current files")
	require(err)
	if l.Groups["next"].Owner != second || l.Groups["original"].Owner != first {
		t.Fatal("new tasks did not follow activation")
	}
	if err = l.prepare(ctx, "original"); err == nil || l.Groups["original"].Move != nil {
		t.Fatal("moved a running script")
	}
	results, err := l.syncGroups(ctx)
	require(err)
	if len(results) != 2 || results[1].State != "busy" || l.Groups["original"].Move != nil {
		t.Fatalf("automatic migration ignored the running task: %+v", results)
	}
	require(cl.StopScriptRun(ctx, run))
	wait(cl, l.Groups["original"].Child.ID)
	cl.Close()
	for _, step := range []string{"prepare", "abort", "prepare", "adopt", "commit"} {
		require(l.transfer(ctx, "original", step))
		reload()
		require(l.transfer(ctx, "original", step))
		if step == "abort" {
			c := connectGroup("original")
			wait(c, parent)
			c.Close()
			require(l.child(ctx, "original", "demo", "List task changes"))
			c = connectGroup("original")
			wait(c, l.Groups["original"].Child.ID)
			c.Close()
		}
	}
	g := l.Groups["original"]
	if g.Listen == "" || g.Listen != addr {
		t.Fatal("desktop reconnect address changed")
	}
	if g.Owner != second || !g.Child.Delivered || g.Move != nil {
		t.Fatal("handoff incomplete")
	}
	g.Child.Delivered = false
	require(l.save())
	reload()
	require(l.deliverChild(ctx, "original"))
	cl = connectGroup("original")
	defer cl.Close()
	wait(cl, parent)
	page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: parent, Limit: 200, Direction: protocol.TimelineDirectionTail})
	require(err)
	count := 0
	for _, r := range page.Rows {
		if r.Item.ID == "result-"+g.Child.Key {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("received %d copies of result", count)
	}
	terms, err := cl.ListTerminals(ctx, a.WorkspaceID)
	require(err)
	if len(terms) != 1 || terms[0].ID != term.ID {
		t.Fatal("terminal was not preserved")
	}
	require(cl.KillTerminal(ctx, term.ID))
	text, err := os.ReadFile(draft)
	require(err)
	if strings.TrimSpace(string(text)) != "unfinished" {
		t.Fatal("unsent data changed")
	}
}

func stageBuilds(t *testing.T, l *Lab, require func(error)) (string, string) {
	t.Helper()
	versions := os.Getenv("KAJI_TEST_VERSIONS")
	first, second := os.Getenv("KAJI_TEST_FIRST"), os.Getenv("KAJI_TEST_SECOND")
	if first == second || len(first) != 64 || len(second) != 64 {
		t.Fatal("provide two distinct packaged build digests")
	}
	for _, id := range []string{first, second} {
		require(os.MkdirAll(l.Release(id), 0700))
		require(os.CopyFS(l.Release(id), os.DirFS(filepath.Join(versions, id))))
		for _, name := range []string{"kaji", "kaji-cli"} {
			require(os.Chmod(devrelease.Binary(l.Release(id), name), 0700))
		}
	}
	return first, second
}
