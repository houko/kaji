//go:build !js && !windows

package scripts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func adoptionPair(t *testing.T, command string) (old, next *Manager, cwd string, st protocol.ScriptStatus) {
	t.Helper()
	cwd = t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "kaji.yaml"), []byte("scripts:\n  - id: dev\n    type: service\n    command: "+command+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old = NewManager(nil)
	t.Cleanup(old.StopAll)
	st, err := old.Start("w", cwd, "dev")
	if err != nil {
		t.Fatal(err)
	}
	old.HandOver()
	next = NewManager(nil)
	t.Cleanup(next.Close)
	red := secrets.NewRedactor(map[string]string{"TOKEN": "hunter2"})
	next.SetOutputRedactor(func(string) *secrets.Redactor { return red })
	return old, next, cwd, st
}

func only(t *testing.T, m *Manager, cwd string) protocol.ScriptStatus {
	t.Helper()
	list, err := m.ListStatuses("w", cwd)
	if err != nil || len(list) != 1 {
		t.Fatalf("scripts %+v, %v", list, err)
	}
	return list[0]
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out: " + what)
		}
	}
}

func TestAdoptedScriptIsShownAndStopped(t *testing.T) {
	old, next, cwd, started := adoptionPair(t, `"echo token hunter2; sleep 60"`)
	src := func(context.Context) ([]Snapshot, error) { return old.Own(), nil }
	if err := next.Adopt(src); err != nil {
		t.Fatal(err)
	}
	if st := only(t, next, cwd); !st.Running || st.PID != started.PID || st.Port != started.Port {
		t.Fatalf("adopted %+v, started %+v", st, started)
	}
	eventually(t, "the output arrives, redacted", func() bool {
		return strings.Contains(only(t, next, cwd).OutputTail, "token "+protocol.RedactedMarker("TOKEN"))
	})
	out, err := next.Output(protocol.ScriptOutputRequest{WorkspaceID: "w", Cwd: cwd, ScriptID: "dev"})
	if want := "token " + protocol.RedactedMarker("TOKEN") + "\n"; err != nil || out.Output != want || out.Skipped != 0 {
		t.Fatalf("output %+v, %v, want %q", out, err, want)
	}
	// It belongs to the daemon that started it, so a third one asks that one.
	if own := next.Own(); len(own) != 0 {
		t.Fatalf("own scripts %+v", own)
	}
	next.StopOwn()
	if !only(t, next, cwd).Running {
		t.Fatal("StopOwn stopped an adopted script")
	}
	if err := next.Stop("w", cwd, "dev"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the script ends in both", func() bool { return !only(t, next, cwd).Running && !old.Own()[0].Status.Running })
}

func TestRestartingAnAdoptedScriptKeepsItsPort(t *testing.T) {
	old, next, cwd, started := adoptionPair(t, `"sleep 60"`)
	if err := next.Adopt(func(context.Context) ([]Snapshot, error) { return old.Own(), nil }); err != nil {
		t.Fatal(err)
	}
	again, err := next.Start("w", cwd, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if again.PID == started.PID || again.Port != started.Port || old.Own()[0].Status.Running {
		t.Fatalf("restarted %+v, was %+v", again, started)
	}
	if own := next.Own(); len(own) != 1 || !own[0].Status.Running {
		t.Fatalf("own scripts %+v", own)
	}
}

func TestAdoptedScriptEndsWithItsDaemon(t *testing.T) {
	old, next, cwd, _ := adoptionPair(t, `"sleep 60"`)
	list := old.Own()
	calls := 0
	err := next.Adopt(func(context.Context) ([]Snapshot, error) {
		if calls++; calls == 1 {
			return list, nil
		}
		return nil, errors.New("connection refused")
	})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the script counts as ended", func() bool {
		st := only(t, next, cwd)
		return !st.Running && strings.Contains(st.OutputTail, "lost the daemon")
	})
}

func TestScriptsOfADirectoryWithoutWorkspaceAreAdopted(t *testing.T) {
	old, next := NewManager(nil), NewManager(nil)
	t.Cleanup(old.StopAll)
	t.Cleanup(next.Close)
	var dirs [2]string
	for i := range dirs {
		dirs[i] = t.TempDir()
		if err := os.WriteFile(filepath.Join(dirs[i], "kaji.yaml"), []byte("scripts:\n  - id: dev\n    command: sleep 60\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := old.Start("", dirs[i], "dev"); err != nil {
			t.Fatal(err)
		}
	}
	next.SetWorkspaceDir(func(workspaceID string) string {
		if workspaceID == "w" {
			return dirs[0]
		}
		return ""
	})
	old.HandOver()
	if err := next.Adopt(func(context.Context) ([]Snapshot, error) { return old.Own(), nil }); err != nil {
		t.Fatal(err)
	}
	running := func(m *Manager, workspaceID, dir string) bool {
		list, err := m.ListStatuses(workspaceID, dir)
		if err != nil || len(list) != 1 {
			t.Fatalf("scripts %+v, %v", list, err)
		}
		return list[0].Running
	}
	for _, dir := range dirs {
		if !running(next, "", dir) {
			t.Fatalf("the script in %s is not adopted", dir)
		}
	}
	// The first directory becomes a workspace, which takes its script over.
	if !running(next, "w", dirs[0]) {
		t.Fatal("the new workspace does not see its script")
	}
	if err := next.Stop("w", dirs[0], "dev"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the script ends", func() bool { return !running(next, "w", dirs[0]) })
	if !running(next, "", dirs[1]) {
		t.Fatal("the script of the other directory ended too")
	}
}
