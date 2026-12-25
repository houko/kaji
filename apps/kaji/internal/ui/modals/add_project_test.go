//go:build !js && !windows

package modals

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startAddProject opens the add project dialog on a desktop whose host has one project, and returns the address of a repository to clone.
func startAddProject(t *testing.T) (*nsgotest.App, *state.AppState, string) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	first := filepath.Join(t.TempDir(), "first")
	if err := os.Mkdir(first, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "add-project-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: first}); err != nil {
		t.Fatal(err)
	}
	rocket := filepath.Join(t.TempDir(), "rocket.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", rocket).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return addProjectDialog(cx, st)
	}, nsgotest.Size(1100, 760), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitUntil(30*time.Second, func() bool { return picked(st) == "first" })
	return app, st, "file://" + rocket
}

// picked is the name of the project that Home starts a task in.
func picked(st *state.AppState) string {
	if p := st.Home.Project(); p != nil {
		return filepath.Base(p.Path)
	}
	return ""
}

func openAddProject(app *nsgotest.App, st *state.AppState, tab string) {
	app.Post(func() {
		st.OpenProjects(state.ProjectsTabList)
		st.Shell.AddProjectTab.Set(tab)
		st.Shell.AddProjectOpen.Set(true)
	})
	app.WaitFor("id:add-project-submit", 3*time.Second)
}

func TestMadeProjectIsReadyForATask(t *testing.T) {
	app, st, rocket := startAddProject(t)
	parent := t.TempDir()

	openAddProject(app, st, state.AddProjectClone)
	app.Type("id:add-project-repo", rocket)
	app.Type("id:add-project-clone-dir", parent)
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-submit", 20*time.Second)
	if nav := st.ActiveNav.GetUntracked(); nav != state.NavHome || picked(st) != "rocket" {
		t.Fatalf("after the clone: %s with project %q", nav, picked(st))
	}

	openAddProject(app, st, state.AddProjectNewFolder)
	app.Type("id:add-project-parent", parent)
	app.Type("id:add-project-name", "ledger")
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-submit", 20*time.Second)
	if nav := st.ActiveNav.GetUntracked(); nav != state.NavHome || picked(st) != "ledger" {
		t.Fatalf("after the new folder: %s with project %q", nav, picked(st))
	}

	// The next clone goes where the last one went.
	openAddProject(app, st, state.AddProjectClone)
	if got := app.Find("id:add-project-clone-dir").Text; got != parent {
		t.Fatalf("the dialog offers %q, want %q", got, parent)
	}
	// A folder in use is refused, and the dialog stays to say so.
	app.Type("id:add-project-repo", rocket)
	app.Press("id:add-project-submit")
	app.WaitFor("id:add-project-dialog >> text:/already exists/", 20*time.Second)
}

func TestMadeProjectStaysInOnboarding(t *testing.T) {
	app, st, rocket := startAddProject(t)
	app.Post(func() { st.Shell.StartOnboarding([]int{state.OnboardingAppearance}) })
	openAddProject(app, st, state.AddProjectClone)
	app.Type("id:add-project-repo", rocket)
	app.Type("id:add-project-clone-dir", t.TempDir())
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-submit", 20*time.Second)
	if nav := st.ActiveNav.GetUntracked(); nav != state.NavProjects || picked(st) != "rocket" {
		t.Fatalf("after the clone: %s with project %q", nav, picked(st))
	}
}

// holdClones keeps the clones asked for from now on from starting until the function it returns is called.
func holdClones(t *testing.T) (release func()) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, gate := t.TempDir(), filepath.Join(t.TempDir(), "go")
	script := "#!/bin/sh\nif [ \"$1\" = clone ]; then while [ ! -e '" + gate + "' ]; do sleep 0.05; done; fi\nexec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() {
		if err := os.WriteFile(gate, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCloneInTheBackground closes the dialog before the clone is done.
func TestCloneInTheBackground(t *testing.T) {
	app, st, rocket := startAddProject(t)
	release := holdClones(t)
	openAddProject(app, st, state.AddProjectClone)
	app.Type("id:add-project-repo", rocket)
	app.Type("id:add-project-clone-dir", t.TempDir())
	app.Press("id:add-project-submit")
	app.Post(func() { st.Shell.AddProjectOpen.Set(false) })
	app.WaitForGone("id:add-project-submit", 5*time.Second)
	release()
	app.WaitUntil(20*time.Second, func() bool { return len(st.Projects.GetUntracked()) == 2 })
	app.Settle()
	if nav := st.ActiveNav.GetUntracked(); nav != state.NavProjects || picked(st) != "first" {
		t.Fatalf("after the clone: %s with project %q", nav, picked(st))
	}
}

// TestCloneLeavesTheNextAdditionAlone opens the dialog again while an earlier clone still runs: it takes the next project at once, and the end of the clone does not close it.
func TestCloneLeavesTheNextAdditionAlone(t *testing.T) {
	app, st, rocket := startAddProject(t)
	release := holdClones(t)
	openAddProject(app, st, state.AddProjectClone)
	app.Type("id:add-project-repo", rocket)
	app.Type("id:add-project-clone-dir", t.TempDir())
	app.Press("id:add-project-submit")
	app.Post(func() { st.Shell.AddProjectOpen.Set(false) })
	app.WaitForGone("id:add-project-submit", 5*time.Second)

	openAddProject(app, st, state.AddProjectNewFolder)
	app.Type("id:add-project-parent", t.TempDir())
	app.Type("id:add-project-name", "ledger")
	release()
	app.WaitUntil(20*time.Second, func() bool { return len(st.Projects.GetUntracked()) == 2 })
	app.Settle()
	if !app.Exists("id:add-project-submit") || app.Find("id:add-project-name").Text != "ledger" || picked(st) != "first" {
		t.Fatalf("the clone interfered with the folder being added, and Home has project %q", picked(st))
	}

	release = holdClones(t)
	app.Post(func() { st.Shell.AddProjectTab.Set(state.AddProjectClone) })
	app.WaitFor("id:add-project-repo", 3*time.Second)
	app.Clear("id:add-project-repo")
	app.Type("id:add-project-repo", rocket)
	app.Type("id:add-project-clone-dir", t.TempDir())
	app.Press("id:add-project-submit")
	app.Post(func() { st.Shell.AddProjectOpen.Set(false) })
	app.WaitForGone("id:add-project-submit", 5*time.Second)
	openAddProject(app, st, state.AddProjectNewFolder)
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-submit", 20*time.Second)
	if nav := st.ActiveNav.GetUntracked(); nav != state.NavHome || picked(st) != "ledger" {
		t.Fatalf("while a clone runs, the new folder led to %s with project %q", nav, picked(st))
	}
	release()
	app.WaitUntil(20*time.Second, func() bool { return len(st.Projects.GetUntracked()) == 4 })
}
