package git

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMeasureLargeChange(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("LARGE_CHANGE_GIT"))
	if n == 0 {
		t.Skip()
	}
	dir := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "gc.auto=0"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(rev string) {
		for i := range n {
			p := filepath.Join(dir, fmt.Sprintf("pkg/area_%03d/mod_%02d/file_%05d.go", i/300, i/30%10, i))
			if i%30 == 0 {
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
			}
			if err := os.WriteFile(p, fmt.Appendf(nil, "package mod\n\nfunc F%d() string { return %q }\n", i, rev), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	git("init", "-q", "-b", "main")
	write("one")
	git("add", "-A")
	git("commit", "-q", "-m", "one")
	write("two, longer")
	s := NewService()
	for _, mode := range []protocol.CheckoutDiffMode{protocol.DiffModeAll, protocol.DiffModeWorkingTree} {
		for i := range 2 {
			start := time.Now()
			resp, err := s.DiffWithOptions(t.Context(), dir, DiffOptions{Mode: mode})
			if err != nil {
				t.Fatal(err)
			}
			took := time.Since(start)
			start = time.Now()
			raw, _ := json.Marshal(resp)
			t.Logf("%d files, %s, run %d: %s, JSON %d KB in %s", len(resp.Files), mode, i+1, took.Round(time.Millisecond), len(raw)>>10, time.Since(start).Round(time.Millisecond))
		}
	}
	start := time.Now()
	s.Status(t.Context(), dir, "")
	t.Logf("status: %s", time.Since(start).Round(time.Millisecond))
}
