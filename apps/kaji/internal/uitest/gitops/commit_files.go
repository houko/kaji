//go:build !js

package gitops

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// CommitFiles covers a chosen commit: its files stand in a folder tree beside their diffs, to read only, a large generated file loads when asked for, and a file opens as it was after the commit although the file on disk has moved on. A commit that cannot be read says why.
func CommitFiles(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 900)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cwd := fixture.DemoWorkspaceCwd(t, d)
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(cwd, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	save := func(subject string) {
		t.Helper()
		fixture.RunGitT(t, cwd, "add", "-A")
		fixture.RunGitT(t, cwd, "commit", "-q", "-m", subject)
	}
	const oldPrices = "package pricing\n\n// Total adds up the prices.\nfunc Total(prices []int) int {\n\tsum := 0\n\tfor _, p := range prices {\n\t\tsum += p\n\t}\n\treturn sum\n}\n"
	write("internal/pricing/total.go", oldPrices)
	write("internal/pricing/names.go", "package pricing\n\nconst Currency = \"EUR\"\n")
	save("Add prices")
	write("internal/pricing/total.go", strings.Replace(oldPrices, "\treturn sum\n", "\treturn sum - Discount(sum)\n", 1))
	write("internal/pricing/discount.go", "package pricing\n\n// Discount is ten percent of large totals.\nfunc Discount(total int) int {\n\tif total < 100 {\n\t\treturn 0\n\t}\n\treturn total / 10\n}\n")
	write("docs/pricing.md", "# Pricing\n\nTotals of 100 and more get ten percent off.\n")
	var sums strings.Builder
	for i := range 300 {
		fmt.Fprintf(&sums, "example.com/module%03d v1.0.0 h1:abc=\n", i)
	}
	write("go.sum", sums.String())
	save("Give large totals a discount")
	write("internal/pricing/discount.go", "package pricing\n\n// Discount is gone.\nfunc Discount(int) int { return 0 }\n")
	save("Drop the discount")

	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor("id:git-commit-graph >> text:Drop the discount", 10*time.Second)
	app.Press("id:git-commit-graph >> text:Give large totals a discount")
	app.WaitFor("id:git-commit-diff-viewer", 5*time.Second)
	app.Settle()
	app.Screenshot("commit-files/files")

	const panel = "id:git-commit-diff >> "
	const discount = panel + "id:diff-file-internal/pricing/discount.go"
	app.WaitFor(panel+`id:diff-file-tree >> label:"internal/pricing"`, 5*time.Second)
	// Git's changes to the files on disk have no place in a commit that is already made.
	for _, action := range []string{"open", "stage", "discard", "viewed"} {
		if app.Exists(panel + "id:diff-file-" + action + "-internal/pricing/discount.go") {
			t.Errorf("a commit's file offers %q", action)
		}
	}

	app.Press(panel + `id:diff-file-tree >> label:"internal/pricing/discount.go"`)
	app.WaitFor(discount+" >> id:diff-viewer", 5*time.Second)
	app.Settle()
	app.Press(panel + "id:diff-file-version-internal/pricing/discount.go")
	app.WaitFor("id:diff-file-version-text >> text:/ten percent of large totals/", 5*time.Second)
	app.Settle()
	app.Screenshot("commit-files/version")
	app.Press("id:diff-file-version-close")
	app.WaitForGone("id:diff-file-version-text", 3*time.Second)

	// The large lockfile's change is loaded when asked for.
	app.Press(panel + `id:diff-file-tree >> label:"go.sum"`)
	app.WaitFor(panel+"id:diff-file-load-go.sum", 5*time.Second)
	app.Settle()
	app.Press(panel + "id:diff-file-load-go.sum")
	app.WaitFor(panel+"id:diff-file-go.sum >> id:diff-viewer", 10*time.Second)
	app.WaitForGone(panel+"id:diff-file-load-go.sum", 3*time.Second)

	// Another commit starts with its own files.
	app.Press("id:git-commit-graph >> text:Drop the discount")
	app.WaitForGone(panel+"id:diff-file-go.sum", 5*time.Second)
	app.WaitFor(discount+" >> id:diff-viewer", 5*time.Second)

	// A commit that cannot be read says so under its own name, without the files of the one before, and can be read again.
	out, err := exec.Command("git", "-C", cwd, "rev-parse", "HEAD~2").Output()
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.TrimSpace(string(out))
	object := filepath.Join(cwd, ".git", "objects", sha[:2], sha[2:])
	if err := os.Rename(object, object+".away"); err != nil {
		t.Fatal(err)
	}
	app.Press("id:git-commit-graph >> text:Add prices")
	app.WaitFor(panel+"id:git-commit-error", 5*time.Second)
	app.WaitFor(panel+"text:Add prices", 3*time.Second)
	if app.Exists(discount) {
		t.Error("the panel shows the files of the commit chosen before")
	}
	app.Settle()
	app.Screenshot("commit-files/unreadable")
	if err := os.Rename(object+".away", object); err != nil {
		t.Fatal(err)
	}
	app.Press(panel + "id:git-commit-retry")
	app.WaitFor(panel+"id:diff-file-internal/pricing/names.go", 5*time.Second)
	app.Press("id:git-commit-diff-close")
	app.WaitForGone("id:git-commit-diff", 3*time.Second)
}
