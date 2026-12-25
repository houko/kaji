//go:build !js

package fixture

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPollImmediateAndAdaptive(t *testing.T) {
	if !Poll(time.Second, func() bool { return true }) {
		t.Fatal("Poll should return true immediately when condition holds")
	}

	var ready atomic.Bool
	go func() {
		time.Sleep(4 * time.Millisecond)
		ready.Store(true)
	}()
	start := time.Now()
	if !Poll(time.Second, ready.Load) {
		t.Fatal("Poll did not observe condition becoming true")
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("Poll took %v for a 4ms condition, want fast adaptive resolution", elapsed)
	}

	if Poll(10*time.Millisecond, func() bool { return false }) {
		t.Fatal("Poll should return false on timeout")
	}
}

func TestNextPollDelay(t *testing.T) {
	got := []time.Duration{
		NextPollDelay(0, 25*time.Millisecond),
		NextPollDelay(2*time.Millisecond, 25*time.Millisecond),
		NextPollDelay(5*time.Millisecond, 25*time.Millisecond),
		NextPollDelay(10*time.Millisecond, 25*time.Millisecond),
		NextPollDelay(20*time.Millisecond, 25*time.Millisecond),
		NextPollDelay(25*time.Millisecond, 25*time.Millisecond),
	}
	want := []time.Duration{
		2 * time.Millisecond,
		5 * time.Millisecond,
		10 * time.Millisecond,
		20 * time.Millisecond,
		25 * time.Millisecond,
		25 * time.Millisecond,
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("step %d: got %v, want %v", i, got[i], want[i])
		}
	}
}

func TestFastGitInitAndOrigin(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	RunGitT(t, dir, "init", "-b", "main")
	if _, err := os.Stat(filepath.Join(dir, ".git", "hooks")); err != nil {
		t.Fatalf("hooks dir missing: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	RunGitT(t, dir, "add", "-A")
	RunGitT(t, dir, "commit", "-m", "initial")
	if branch := ShipGitOutput(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); branch != "main" {
		t.Fatalf("branch = %q, want main", branch)
	}
	RunGitT(t, dir, "fsck", "--strict")

	// Fast git config & remote add write .git/config directly and match real git behavior.
	RunGitT(t, dir, "config", "user.name", "Mira Chen")
	RunGitT(t, dir, "config", "user.email", "mira@example.com")
	RunGitT(t, dir, "remote", "add", "origin", "https://github.com/acme/widgets.git")
	if got := ShipGitOutput(t, dir, "config", "--get", "user.name"); got != "Mira Chen" {
		t.Fatalf("user.name = %q, want Mira Chen", got)
	}
	if got := ShipGitOutput(t, dir, "config", "--get", "user.email"); got != "mira@example.com" {
		t.Fatalf("user.email = %q, want mira@example.com", got)
	}
	if got := ShipGitOutput(t, dir, "remote", "get-url", "origin"); got != "https://github.com/acme/widgets.git" {
		t.Fatalf("origin = %q", got)
	}

	// Custom branch init works without spawning git.
	devRepo := filepath.Join(t.TempDir(), "dev-repo")
	if err := os.MkdirAll(devRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	RunGitT(t, devRepo, "init", "-q", "-b", "develop")
	if err := os.WriteFile(filepath.Join(devRepo, "a.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	RunGitT(t, devRepo, "add", "-A")
	RunGitT(t, devRepo, "commit", "-q", "-m", "init")
	if branch := ShipGitOutput(t, devRepo, "rev-parse", "--abbrev-ref", "HEAD"); branch != "develop" {
		t.Fatalf("branch = %q, want develop", branch)
	}

	// InitRepoWithOrigin links a bare origin and working checkout cleanly.
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "work")
	InitRepoWithOrigin(t, origin, work, "Demo Dev", "dev@example.com")
	if err := os.WriteFile(filepath.Join(work, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	MoveGit(t, work, "add", ".")
	MoveGit(t, work, "commit", "--quiet", "-m", "initial")
	MoveGit(t, work, "push", "--quiet", "origin", "main")
	if got := ShipGitOutput(t, origin, "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Fatalf("bare origin HEAD = %q, want main", got)
	}
	if got := ShipGitOutput(t, work, "log", "-1", "--format=%an <%ae>"); got != "Demo Dev <dev@example.com>" {
		t.Fatalf("author = %q", got)
	}

	// GIT_TEMPLATE_DIR bypasses the cached template so UseDemoGitLabForge works unchanged.
	tpl := t.TempDir()
	if err := os.WriteFile(filepath.Join(tpl, "config"), []byte("[remote \"origin\"]\n\turl = https://gitlab.com/acme/rocket.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_TEMPLATE_DIR", tpl)
	custom := filepath.Join(t.TempDir(), "custom")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	RunGitT(t, custom, "init", "-b", "main")
	if url := ShipGitOutput(t, custom, "remote", "get-url", "origin"); !strings.Contains(url, "gitlab.com/acme/rocket.git") {
		t.Fatalf("template origin = %q", url)
	}
}

func BenchmarkFastGitInit(b *testing.B) {
	// Warm the process-wide template once.
	if err := materializeGitTemplate(filepath.Join(b.TempDir(), "warm"), false); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		dir := filepath.Join(b.TempDir(), "repo")
		if err := materializeGitTemplate(dir, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSubprocessGitInit(b *testing.B) {
	for range b.N {
		dir := filepath.Join(b.TempDir(), "repo")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		cmd := exec.Command("git", "init", "-b", "main")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("git init: %s (%v)", out, err)
		}
	}
}

func BenchmarkFastGitConfigAndRemote(b *testing.B) {
	dir := filepath.Join(b.TempDir(), "repo")
	if err := materializeGitTemplate(dir, false); err != nil {
		b.Fatal(err)
	}
	baseCfg, err := os.ReadFile(filepath.Join(dir, ".git", "config"))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := os.WriteFile(filepath.Join(dir, ".git", "config"), baseCfg, 0o644); err != nil {
			b.Fatal(err)
		}
		if ok, err := tryFastGit(dir, []string{"config", "user.name", "Mira Chen"}); !ok || err != nil {
			b.Fatalf("config user.name: ok=%v err=%v", ok, err)
		}
		if ok, err := tryFastGit(dir, []string{"config", "user.email", "mira@example.com"}); !ok || err != nil {
			b.Fatalf("config user.email: ok=%v err=%v", ok, err)
		}
		if ok, err := tryFastGit(dir, []string{"remote", "add", "origin", "https://github.com/acme/widgets.git"}); !ok || err != nil {
			b.Fatalf("remote add: ok=%v err=%v", ok, err)
		}
	}
}
