//go:build !windows && !js

package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cloneBench is a host whose github.com is a local folder and whose gh is a script: git clones from the folder, and calls records the clones that gh and git were asked for.
type cloneBench struct {
	t      *testing.T
	svc    *Service
	github string
	parent string
	log    string
	bin    string
	path   string
}

func newCloneBench(t *testing.T) *cloneBench {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	r := newTestRepo(t)
	b := &cloneBench{t: t, svc: r.svc, github: filepath.Join(r.root, "github"), parent: filepath.Join(r.root, "code"), log: filepath.Join(r.root, "calls"), bin: filepath.Join(r.root, "bin"), path: filepath.Dir(realGit)}
	for _, dir := range []string{b.parent, b.bin, filepath.Join(r.root, "home")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.gitIn(r.root, "clone", "-q", "--bare", r.dir, filepath.Join(b.github, "acme", "rocket.git"))
	t.Setenv("PATH", b.bin+string(os.PathListSeparator)+b.path+string(os.PathListSeparator)+"/bin:/usr/bin")
	t.Setenv("HOME", filepath.Join(r.root, "home"))
	t.Setenv("GH_CONFIG_DIR", filepath.Join(r.root, "gh"))
	t.Setenv("CALLS", b.log)
	t.Setenv("REAL_GIT", realGit)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+b.github+"/.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/")
	b.git("")
	return b
}

func (b *cloneBench) script(name, body string) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		b.t.Fatal(err)
	}
}

// git makes git record its clones and run clone in their place, or the real clone when it is empty. The folder to clone into is $target.
func (b *cloneBench) git(clone string) {
	b.script("git", `if [ "$1" = clone ]; then
echo "git $*" >>"$CALLS"
for target; do :; done
`+clone+`
fi
exec "$REAL_GIT" "$@"`)
}

// gh installs a gh that has an account for github.com, or none.
func (b *cloneBench) gh(signedIn bool) {
	token := `echo "no oauth token found for github.com" >&2; exit 1`
	if signedIn {
		token = "echo gho_secret; exit 0"
	}
	b.script("gh", `if [ "$1 $2" = "auth token" ]; then `+token+`; fi
echo "gh $*" >>"$CALLS"
exec "$REAL_GIT" clone -q "$3" "$4"`)
}

func (b *cloneBench) calls() string {
	data, _ := os.ReadFile(b.log)
	return string(data)
}

func (b *cloneBench) clone(repo string) (string, error) {
	return b.svc.CloneRepo(context.Background(), repo, filepath.Join(b.parent, "rocket"), "https")
}

// wantParent checks what is in the folder the clones go into.
func (b *cloneBench) wantParent(names ...string) {
	b.t.Helper()
	entries, err := os.ReadDir(b.parent)
	if err != nil {
		b.t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, " ") != strings.Join(names, " ") {
		b.t.Fatalf("the parent folder holds %v, want %v", got, names)
	}
}

func (b *cloneBench) wantClone(dir string, err error) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "app.txt")); err != nil || !strings.HasPrefix(string(data), "one") {
		b.t.Fatalf("clone = %q, %v", data, err)
	}
	b.wantParent("rocket")
}

func TestCloneUsesTheAccountGHIsSignedInTo(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(*cloneBench)
		repo  string
		with  string
	}{
		{"signed in", func(b *cloneBench) { b.gh(true) }, "acme/rocket", "gh"},
		{"signed in, by address", func(b *cloneBench) { b.gh(true) }, "https://github.com/acme/rocket.git", "gh"},
		{"signed out", func(b *cloneBench) { b.gh(false) }, "acme/rocket", "git"},
		{"no gh", func(*cloneBench) {}, "acme/rocket", "git"},
		{"another address", func(b *cloneBench) { b.gh(true) }, "file://GITHUB/acme/rocket.git", "git"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newCloneBench(t)
			c.setup(b)
			dir, err := b.clone(strings.Replace(c.repo, "GITHUB", b.github, 1))
			b.wantClone(dir, err)
			if got := b.calls(); !strings.HasPrefix(got, c.with+" ") || strings.Count(got, "\n") != 1 {
				t.Fatalf("cloned with %q, want %s alone", got, c.with)
			}
			if info, err := os.Stat(dir); err != nil || info.Mode().Perm()&0o055 == 0 {
				t.Fatalf("the clone is private to the daemon: %v, %v", info.Mode(), err)
			}
		})
	}
}

// gh asks GitHub's API before it clones, and git does not need to.
func TestCloneGoesOnWithoutAPIQuota(t *testing.T) {
	b := newCloneBench(t)
	b.script("gh", `if [ "$1 $2" = "auth token" ]; then echo gho_secret; exit 0; fi
echo "gh $*" >>"$CALLS"
mkdir -p "$4"; echo part >"$4/part"
echo "GraphQL: API rate limit already exceeded for user ID 1." >&2; exit 1`)
	b.git(`"$REAL_GIT" config --get-all credential.https://github.com.helper >"$CALLS.helpers"`)
	b.wantClone(b.clone("acme/rocket"))
	if got := b.calls(); !strings.HasPrefix(got, "gh ") || !strings.Contains(got, "\ngit clone ") || strings.Count(got, "\n") != 2 {
		t.Fatalf("cloned with %q, want gh and then git", got)
	}
	if helpers, _ := os.ReadFile(b.log + ".helpers"); string(helpers) != "\n!gh auth git-credential\n" {
		t.Fatalf("git signs in with %q, want gh alone", helpers)
	}
	// Another failure of gh is not tried again.
	if err := errors.Join(os.RemoveAll(filepath.Join(b.parent, "rocket")), os.Remove(b.log)); err != nil {
		t.Fatal(err)
	}
	b.script("gh", `if [ "$1 $2" = "auth token" ]; then echo gho_secret; exit 0; fi
echo "gh $*" >>"$CALLS"; echo "something else" >&2; exit 1`)
	if _, err := b.clone("acme/rocket"); err == nil || strings.Contains(b.calls(), "git clone") {
		t.Fatalf("error = %v after %q", err, b.calls())
	}
}

func TestCloneThatFailsLeavesNothingAndCanBeRetried(t *testing.T) {
	b := newCloneBench(t)
	b.git(`mkdir -p "$target/.git"; echo part >"$target/part"
echo "remote: Repository not found." >&2
echo "fatal: repository 'https://demo:hunter2@example.com/acme/rocket.git/' not found" >&2
exit 128`)
	_, err := b.clone("https://demo:hunter2@example.com/acme/rocket.git")
	if err == nil || !strings.Contains(err.Error(), "example.com/acme/rocket") || !strings.Contains(err.Error(), "no access") {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("the error shows the password: %v", err)
	}
	b.wantParent()

	b.git("")
	b.wantClone(b.clone("acme/rocket"))
}

func TestCloneThatStallsIsStopped(t *testing.T) {
	b := newCloneBench(t)
	old := cloneTimeout
	cloneTimeout = time.Second
	t.Cleanup(func() { cloneTimeout = old })
	// What git starts goes on writing after git itself is gone.
	b.git(`mkdir -p "$target"
(while mkdir -p "$target" && echo more >>"$target/pack"; do sleep 0.05; done) &
echo $! >"$CALLS.pid"
sleep 60`)
	started := time.Now()
	_, err := b.clone("acme/rocket")
	if err == nil || !strings.Contains(err.Error(), "took longer than") {
		t.Fatalf("error = %v", err)
	}
	if d := time.Since(started); d > 20*time.Second {
		t.Fatalf("stopped after %s", d)
	}
	time.Sleep(200 * time.Millisecond)
	b.wantParent()
}

func TestCloneEndsWithTheConnectionThatAsked(t *testing.T) {
	b := newCloneBench(t)
	b.git(`mkdir -p "$target"; echo started >"$CALLS.started"; sleep 60`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(b.log + ".started"); err == nil {
				cancel()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if _, err := b.svc.CloneRepo(ctx, "acme/rocket", filepath.Join(b.parent, "rocket"), "https"); err == nil || !strings.Contains(err.Error(), "stopped before it finished") {
		t.Fatalf("error = %v", err)
	}
	b.wantParent()
}

func TestCloneRefusesAFolderInUse(t *testing.T) {
	b := newCloneBench(t)
	target := filepath.Join(b.parent, "rocket")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(target, "notes.txt")
	if err := os.WriteFile(notes, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := b.clone("acme/rocket"); err == nil || !strings.Contains(err.Error(), target+" already exists") {
		t.Fatalf("error = %v", err)
	}
	if got := b.calls(); got != "" {
		t.Fatalf("the clone was started: %s", got)
	}
	if data, err := os.ReadFile(notes); err != nil || string(data) != "mine\n" {
		t.Fatalf("notes = %q, %v", data, err)
	}
	b.wantParent("rocket")

	// An empty folder is as good as none.
	if err := os.Remove(notes); err != nil {
		t.Fatal(err)
	}
	b.wantClone(b.clone("acme/rocket"))
}

func TestCloneGoesToTheHomeFolderUnlessToldOtherwise(t *testing.T) {
	b := newCloneBench(t)
	dir, err := b.svc.CloneRepo(context.Background(), "acme/rocket", "", "https")
	if want := filepath.Join(os.Getenv("HOME"), "rocket"); err != nil || dir != want {
		t.Fatalf("cloned into %s (%v), want %s", dir, err, want)
	}
}
