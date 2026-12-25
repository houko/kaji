//go:build !js

package githost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReadPartSinglePassAndMultiPartUnpacked(t *testing.T) {
	dir := t.TempDir()
	small := bytes.Repeat([]byte("line of code\n"), 200)
	if err := os.WriteFile(filepath.Join(dir, "small.go"), small, 0o600); err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("0123456789abcdef", 40<<10) // 640 KB (> GitHostPartBytes)
	if err := os.WriteFile(filepath.Join(dir, "large.txt"), []byte(large), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	// Matching Known hash returns Same=true.
	sum := sha256.Sum256(small)
	resp, err := readPart(root, "small.go", protocol.GitHostFileRequest{Op: protocol.GitHostRead, Known: sum[:]})
	if err != nil || !resp.Same || len(resp.Data) != 0 {
		t.Fatalf("expected Same=true, got %+v err=%v", resp, err)
	}
	// Mismatched Known hash returns packed/unpacked bytes matching small.
	wrong := sha256.Sum256([]byte("other"))
	resp, err = readPart(root, "small.go", protocol.GitHostFileRequest{Op: protocol.GitHostRead, Known: wrong[:]})
	if err != nil || resp.Same {
		t.Fatalf("expected changed content, got %+v err=%v", resp, err)
	}
	gotSmall, err := protocol.UnpackGitHostOutput(resp.Data, resp.Packed)
	if err != nil || !bytes.Equal(gotSmall, small) {
		t.Fatalf("small mismatch: len=%d err=%v", len(gotSmall), err)
	}
	// Multi-part read with unpacking reconstructs large file exactly.
	var assembled []byte
	for more := true; more; {
		r, err := readPart(root, "large.txt", protocol.GitHostFileRequest{Op: protocol.GitHostRead, Offset: int64(len(assembled))})
		if err != nil {
			t.Fatal(err)
		}
		chunk, err := protocol.UnpackGitHostOutput(r.Data, r.Packed)
		if err != nil {
			t.Fatal(err)
		}
		assembled = append(assembled, chunk...)
		more = r.More
	}
	if string(assembled) != large {
		t.Fatalf("large mismatch: got %d want %d", len(assembled), len(large))
	}
}

func BenchmarkCheckGitPolicy(b *testing.B) {
	noop := func(string) error { return nil }
	cases := [][]string{
		{"--no-optional-locks", "log", "--all", "--date-order", "--topo-order", "--format=%H%x00%P%x00%an%x00%s", "-n", "200", "--", "README.md"},
		{"--no-optional-locks", "blame", "--line-porcelain", "-w", "-M", "-C", "--", "main.go"},
		{"--no-optional-locks", "diff", "--cached", "--numstat", "--no-color", "-z", "-M", "--", "a/b.go", "c/d.go"},
		{"--no-optional-locks", "status", "--porcelain=v2", "--branch", "--untracked-files=all", "-z"},
		{"--no-optional-locks", "for-each-ref", "--format=%(refname)%00%(objectname)", "--sort=-committerdate"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, args := range cases {
			if _, err := checkGit(args, noop, noop); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkLookPath(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := lookPath("git"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReadPartFile(b *testing.B) {
	dir := b.TempDir()
	content := bytes.Repeat([]byte("func example() { return 42 }\n"), 4000) // ~116 KB
	file := filepath.Join(dir, "sample.go")
	if err := os.WriteFile(file, content, 0o600); err != nil {
		b.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer root.Close()
	wrongHash := sha256.Sum256([]byte("stale"))
	rightHash := sha256.Sum256(content)

	b.Run("ChangedWithKnown", func(b *testing.B) {
		req := protocol.GitHostFileRequest{Op: protocol.GitHostRead, Path: file, Known: wrongHash[:]}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			resp, err := readPart(root, "sample.go", req)
			if err != nil || resp.Same || len(resp.Data) == 0 {
				b.Fatalf("unexpected resp=%+v err=%v", resp, err)
			}
		}
	})
	b.Run("SameWithKnown", func(b *testing.B) {
		req := protocol.GitHostFileRequest{Op: protocol.GitHostRead, Path: file, Known: rightHash[:]}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			resp, err := readPart(root, "sample.go", req)
			if err != nil || !resp.Same {
				b.Fatalf("unexpected resp=%+v err=%v", resp, err)
			}
		}
	})
}

func BenchmarkInScopeColdConcurrent(b *testing.B) {
	dir := b.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		b.Skipf("git init failed: %v", err)
	}
	svc := New(Options{Workspace: func(string) (string, error) { return dir, nil }})
	defer svc.Close()

	b.ReportAllocs()
	b.ResetTimer()
	// Also synchronize scope clearing in BenchmarkInScopeColdConcurrent with scopeMu.
	for range b.N {
		svc.scopeMu.Lock()
		clear(svc.scopes)
		svc.scopeMu.Unlock()
		var wg sync.WaitGroup
		for range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := svc.inScope(context.Background(), "ws-1", func(*scope) error { return nil }); err != nil {
					b.Error(err)
				}
			}()
		}
		wg.Wait()
	}
}

func TestPolicyAndEnvFastPathParity(t *testing.T) {
	for _, k := range []string{"user.name", "user.email", "gitflow.branch.master", "gitflow.prefix.feature"} {
		if !isWritableConfigKey(k) {
			t.Fatalf("expected writable: %q", k)
		}
	}
	for _, k := range []string{"core.fsmonitor", "user.signingkey", "gitflow.branch.", "gitflow.branch.A", "gitflow.other.x"} {
		if isWritableConfigKey(k) {
			t.Fatalf("expected non-writable: %q", k)
		}
	}
	for _, p := range []string{"kaji-tmp-*", "abc_123", "a"} {
		if !isValidTempPattern(p) {
			t.Fatalf("expected valid temp pattern: %q", p)
		}
	}
	for _, p := range []string{"", "*", "a/b", "a*b", strings.Repeat("a", 65)} {
		if isValidTempPattern(p) {
			t.Fatalf("expected invalid temp pattern: %q", p)
		}
	}
	for _, path := range []string{"/repo/.git/HEAD", "/repo/.GIT/config", "/repo/git~1/index", ".git"} {
		if !namesGit(path) {
			t.Fatalf("expected namesGit(%q) = true", path)
		}
	}
	for _, path := range []string{"/repo/src/main.go", "/repo/.github/workflows/ci.yml", "/repo/my.git.bak"} {
		if namesGit(path) {
			t.Fatalf("expected namesGit(%q) = false", path)
		}
	}
}
