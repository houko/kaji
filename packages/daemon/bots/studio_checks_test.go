//go:build !js

package bots

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioChecksBindApprovalToVerifiedFiles(t *testing.T) {
	s, _ := newTestBotsService(t)
	s.deps.RedactOutput = func(_, out string) string { return strings.ReplaceAll(out, "internal-test", "[filtered]") }
	dir := t.TempDir()
	if err := exec.Command("git", "init", "-q", dir).Run(); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBot(protocol.BotCreateRequest{Name: "Ada", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := s.deps.Store.SaveWorkspace(protocol.Workspace{ID: "ws-studio", ProjectID: "project", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	base, err := git.SnapshotTree(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	m := &protocol.StudioMission{Phase: "review", Room: "engineering", Provider: "studio-fixture", ProjectID: ws.ProjectID, BaseTree: base}
	if validateCheck(m) == nil {
		t.Fatal("accepted missing command")
	}
	m.Check = "echo internal-test; exit 9"
	run := studioRun{ctx: t.Context(), s: s, ws: ws, item: protocol.BotItem{ID: "studio-test", Title: "Build", BotID: b.ID, WorkspaceID: ws.ID, Status: protocol.BotItemNeedsYou, Studio: m}}
	if e := run.checkWorkspace(); !strings.Contains(e.Failure, "no changes") {
		t.Fatal(e)
	}
	write := func(v string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(v), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("ready")
	failed := run.checkWorkspace()
	if failed.Checkpoint == "" || len(failed.Paths) != 1 || failed.Paths[0] != "index.html" {
		t.Fatalf("missing snapshot metadata: %+v", failed)
	}
	if data, err := exec.Command("git", "-C", dir, "show", failed.Checkpoint+":index.html").Output(); err != nil || string(data) != "ready" {
		t.Fatal("incorrect pinned files", err)
	}
	if failed.ExitCode == nil || *failed.ExitCode != 9 || failed.Passed() || failed.Failure == "" || failed.Output != "[filtered]" {
		t.Fatal(failed)
	}
	m.Evidence = &failed
	saved, err := s.saveItem(run.item)
	if err != nil {
		t.Fatal(err)
	}
	m.Check = "echo changed > index.html"
	if e := run.checkWorkspace(); !strings.Contains(e.Failure, "during verification") {
		t.Fatal(e)
	}
	write("ready")
	m.Check = "git grep --no-index -q ready -- index.html"
	e := run.checkWorkspace()
	if !e.Passed() || e.Diff.Files != 1 {
		t.Fatal(e)
	}
	m.Evidence = &e
	saved.Status = protocol.BotItemClosed
	saved.Studio = m
	if _, err := s.UpsertItem(saved); err == nil {
		t.Fatal("accepted client-supplied evidence")
	}
	saved, err = s.saveItem(run.item)
	if err != nil {
		t.Fatal(err)
	}
	saved.Status = protocol.BotItemClosed
	write("other")
	if _, err := s.UpsertItem(saved); err == nil {
		t.Fatal("approved later edits")
	}
	write("ready")
	if _, err := s.UpsertItem(saved); err != nil {
		t.Fatal(err)
	}
}

func TestStudioTaskDependencies(t *testing.T) {
	for _, plan := range []string{`[]`, `[{"title":"loop","dependsOn":[1]}]`, `[{"title":"A"},{"title":"B","dependsOn":[1,1]}]`, `[{"title":"A","dependsOn":[2]},{"title":"B"}]`} {
		if _, err := parseStudioTasks(plan); err == nil {
			t.Fatal(plan)
		}
	}
	tasks, err := parseStudioTasks(`[{"title":"A","status":"integrated","sessionId":"foreign"},{"title":"B","dependsOn":[1]}]`)
	if err != nil || tasks[0].Status != "queued" || tasks[0].SessionID != "" || tasks[1].DependsOn[0] != 1 {
		t.Fatal(tasks, err)
	}
}

func TestStudioQueuePriorityAcrossProjects(t *testing.T) {
	var list []protocol.BotItem
	for i, priority := range []int{1, 2, 0, 2} {
		list = append(list, protocol.BotItem{Number: i + 1, CreatedAt: time.Unix(int64(i), 0), Studio: &protocol.StudioMission{Priority: priority, ProjectID: []string{"client", "server"}[i%2]}})
	}
	sortQueue(list)
	for i, n := range []int{2, 4, 1, 3} {
		if list[i].Number != n {
			t.Fatalf("wrong claim at %d", i)
		}
	}
}
