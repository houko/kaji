package automation

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// SkillsFromRepository looks into a repository, installs one of its skills, sees what changed there since, updates it and removes it again.
func SkillsFromRepository(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	repo := filepath.Join(t.TempDir(), "office-skills")
	write := func(name, text string, mode os.FileMode) {
		t.Helper()
		file := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@kaji.dev"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write("skills/tables/SKILL.md", "---\nname: tables\ndescription: Fill in spreadsheets from a list of values.\n---\n\n# Tables\n\n1. Ask which sheet to fill in.\n2. Run `scripts/fill.sh` with the values.\n3. Show the changed cells.\n", 0o644)
	write("skills/tables/scripts/fill.sh", "#!/bin/sh\necho \"$@\"\n", 0o755)
	write("skills/minutes/SKILL.md", "---\nname: minutes\ndescription: Write the minutes of a meeting.\n---\n\nList decisions first.\n", 0o644)
	write("skills/kaji/SKILL.md", "---\nname: kaji\ndescription: Another skill for Kaji.\n---\n", 0o644)
	git("init", "-q", "-b", "main")
	git("add", "-A")
	git("commit", "-q", "-m", "Start")

	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "profiles")
	app.WaitFor("id:skill-repository-input", 5*time.Second)
	app.ScrollIntoView("id:settings-repository-skills")

	installed := filepath.Join(home, ".claude", "skills", "tables")
	app.Type("id:skill-repository-input", repo)
	app.Press("id:skill-repository-look")
	app.WaitFor("id:skill-review-dialog", 20*time.Second)
	app.WaitFor("text:Kaji comes with a skill of that name", 3*time.Second)
	app.Press("id:skill-review-pick-tables")
	app.Press("id:skill-review-file-skills/tables/SKILL.md")
	app.WaitFor("id:skill-review-text", 3*time.Second)
	app.WaitFor("text:Can be run", 3*time.Second)
	app.Screenshot("skills-repository/review")
	if _, err := os.Stat(installed); err == nil {
		t.Fatal("looking at a skill installed it")
	}
	app.Press("id:skill-review-install")
	app.WaitFor("id:repository-skill-tables", 20*time.Second)
	app.WaitForGone("id:skill-review-dialog", 5*time.Second)
	if _, err := os.Stat(filepath.Join(installed, "scripts", "fill.sh")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "minutes")); err == nil {
		t.Fatal("a skill that was not picked is installed")
	}
	app.ScrollIntoView("id:repository-skill-tables")
	app.Screenshot("skills-repository/installed")

	write("skills/tables/SKILL.md", "---\nname: tables\ndescription: Fill in spreadsheets from a list of values.\n---\n\nAsk first.\n", 0o644)
	git("commit", "-q", "-am", "Ask first")
	app.Press("id:repository-skill-update-tables")
	app.WaitFor("text:Installed; changed since: ~SKILL.md", 20*time.Second)
	app.WaitFor("id:skill-review-text", 3*time.Second)
	app.Screenshot("skills-repository/update")
	app.Press("id:skill-review-install")
	app.WaitForGone("id:skill-review-dialog", 20*time.Second)
	if b, err := os.ReadFile(filepath.Join(installed, "SKILL.md")); err != nil || string(b[len(b)-11:]) != "Ask first.\n" {
		t.Fatalf("SKILL.md after the update = %q, %v", b, err)
	}

	app.Press("id:repository-skill-remove-tables")
	app.WaitFor("id:repository-skill-remove-dialog", 3*time.Second)
	app.Press("id:repository-skill-remove-go")
	app.WaitForGone("id:repository-skill-tables", 10*time.Second)
	if _, err := os.Stat(installed); !os.IsNotExist(err) {
		t.Fatalf("the removed skill is still there: %v", err)
	}
}
