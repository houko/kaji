//go:build !js

package workspaces

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// AddProjectReadyForATask clones a repository and makes a new folder: each lands on Home with the new project picked. A clone into a folder in use says so and touches nothing.
func AddProjectReadyForATask(t *testing.T) {
	// The home folder shows in the pictures, so it has a short, neutral path.
	base := ""
	if runtime.GOOS != "windows" {
		base = "/tmp"
	}
	home, err := os.MkdirTemp(base, "demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	// GitHub is a folder here, and nobody is signed in to it.
	github := t.TempDir()
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+filepath.ToSlash(github)+"/.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/")
	source := seedLifecycleRepo(t)
	fixture.RunGitT(t, source, "clone", "-q", "--bare", source, filepath.Join(github, "acme", "shop.git"))

	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 5*time.Second)
	clone := func() {
		fixture.OpenFromMore(app, "nav-projects")
		app.WaitFor("id:screen-projects", 3*time.Second)
		app.Press("id:projects-clone-toggle")
		app.WaitFor("id:add-project-repo", 3*time.Second)
		app.Type("id:add-project-repo", "acme/shop")
		app.Press("id:add-project-submit")
	}

	taken := filepath.Join(home, "shop")
	notes := filepath.Join(taken, "notes.txt")
	if err := os.Mkdir(taken, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clone()
	app.WaitFor("id:add-project-dialog >> text:/already exists/", 20*time.Second)
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("add-project/clone-folder-in-use")
	// The daemon keeps folders of its own in the home folder, so look for what a clone could leave.
	if left, err := filepath.Glob(filepath.Join(home, ".kaji-clone-*")); err != nil || len(left) != 0 {
		t.Fatalf("the refused clone left %v (%v)", left, err)
	}
	if entries, err := os.ReadDir(taken); err != nil || len(entries) != 1 {
		t.Fatalf("the refused clone changed the folder in use: %v (%v)", entries, err)
	}
	if err := os.RemoveAll(taken); err != nil {
		t.Fatal(err)
	}

	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-dialog", 20*time.Second)
	app.WaitFor("id:home-project >> text:shop", 5*time.Second)
	if _, err := os.Stat(filepath.Join(taken, "README.md")); err != nil {
		t.Fatal(err)
	}
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("add-project/cloned")

	fixture.OpenFromMore(app, "nav-projects")
	app.WaitFor("id:screen-projects", 3*time.Second)
	app.Press("id:projects-add-btn")
	app.WaitFor("id:add-project-dialog", 3*time.Second)
	app.Press("id:add-project-tab-new-folder")
	app.Type("id:add-project-parent", home)
	app.Type("id:add-project-name", "ledger")
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-dialog", 5*time.Second)
	app.WaitFor("id:home-project >> text:ledger", 5*time.Second)
}
