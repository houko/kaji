//go:build !js && !ios && !android

package rollout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// maxReport limits what of a failed check is kept in the state and shown.
const maxReport = 4000

// Check vets and tests the backend and the CLI of a fetched commit as the job "backend" of ci.yml does. The tests run in a clone, because some look at the history, and with an empty home, so that they cannot reach the Kaji, the sign-ins and the settings of the person who runs the rollout.
func (s Source) Check(ctx context.Context, commit string) error {
	dir, err := os.MkdirTemp(s.Dir, ".check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// Go sees the physical directory, also when the work directory is behind a symlink.
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return err
	}
	src, home := filepath.Join(dir, "source"), filepath.Join(dir, "home")
	if err := errors.Join(os.Mkdir(home, 0o700), os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = Kaji\n\temail = rollout@example.invalid\n"), 0o600)); err != nil {
		return err
	}
	if _, err := git(ctx, s.Dir, "clone", "--quiet", "--shared", "--no-checkout", s.repo(), src); err != nil {
		return err
	}
	if _, err := git(ctx, src, "checkout", "--quiet", "--detach", commit); err != nil {
		return err
	}

	out, err := exec.CommandContext(ctx, "go", "env", "-json", "GOCACHE", "GOENV", "GOMODCACHE", "GOPATH").Output()
	if err != nil {
		return fmt.Errorf("go env: %w", err)
	}
	var cache map[string]string
	if err := json.Unmarshal(out, &cache); err != nil {
		return fmt.Errorf("go env: %w", err)
	}
	env := slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "KAJI_") || strings.HasPrefix(v, "XDG_") || strings.HasPrefix(v, "GIT_")
	})
	for name, value := range cache {
		env = append(env, name+"="+value)
	}
	env = append(env, "HOME="+home, "GOWORK="+filepath.Join(src, "go.work"))
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "go", args...)
		cmd.Dir, cmd.Env = src, env
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return stdout.String(), fmt.Errorf("go %s: %w: %s", args[0], err, report(stdout.String()+stderr.String()))
		}
		return stdout.String(), nil
	}

	// The desktop app needs private modules. Its go.mod declares the tool that a test of the daemon signs with.
	if _, err := run("work", "edit", "-dropuse=./apps/kaji"); err != nil {
		return err
	}
	if _, err := run("mod", "edit", "-tool=github.com/nsgo-dev/nsgo/cmd/nsgo", "packages/daemon/go.mod"); err != nil {
		return err
	}
	modules, err := run("list", "-m", "-f", "{{.Path}}/...")
	if err != nil {
		return err
	}
	packages := strings.Fields(modules)
	if _, err := run(append([]string{"vet"}, packages...)...); err != nil {
		return err
	}
	test := func(packages []string) ([]string, error) {
		out, err := run(append([]string{"test", "-timeout", "15m"}, packages...)...)
		return failedPackages(out), err
	}
	failed, err := test(packages)
	if err == nil || len(failed) == 0 || ctx.Err() != nil {
		return err
	}
	// A test that fails now and then must not keep a release from everybody until the next merge. One that fails twice in a row does.
	if _, again := test(failed); again != nil {
		return again
	}
	if s.Log != nil {
		s.Log("the tests of %s failed once and passed when they were repeated: %v", strings.Join(failed, ", "), err)
	}
	return nil
}

// failedPackages returns the packages that the output of "go test" names as failed.
func failedPackages(out string) []string {
	var failed []string
	for line := range strings.Lines(out) {
		if rest, ok := strings.CutPrefix(line, "FAIL\t"); ok {
			failed = append(failed, strings.Fields(rest)[0])
		}
	}
	return failed
}

// report leaves out what the go command says about packages without a problem, and what tests printed before the first failure.
func report(out string) string {
	var b strings.Builder
	for line := range strings.Lines(out) {
		if !strings.HasPrefix(line, "ok  \t") && !strings.HasPrefix(line, "?   \t") && !strings.HasPrefix(line, "go: downloading ") {
			b.WriteString(line)
		}
	}
	text := strings.TrimSpace(b.String())
	if i := strings.Index("\n"+text, "\n--- FAIL"); i >= 0 {
		text = text[i:]
	}
	if len(text) > maxReport {
		text = strings.ToValidUTF8(text[:maxReport], "") + "\n(more was left out)"
	}
	return text
}
