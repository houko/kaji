//go:build !js && !ios && !android

package rollout

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"golang.org/x/sync/errgroup"
)

// split names the packages whose tests take longest in a row, nearly all of it waiting, and into how many parts that run at the same time their tests are divided. They start first. A package that is not here, or was renamed, is tested in one part after them.
var split = map[string]int{
	"github.com/yldm-ai/kaji/apps/cli":                    6,
	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd": 1, // each part would build its daemons again
	"github.com/yldm-ai/kaji/packages/daemon/agentworker": 1,
	"github.com/yldm-ai/kaji/packages/daemon/cluster":     2,
	"github.com/yldm-ai/kaji/packages/daemon/devrelease":  1,
	"github.com/yldm-ai/kaji/packages/daemon/git":         3,
	"github.com/yldm-ai/kaji/packages/daemon/mcp":         1,
	"github.com/yldm-ai/kaji/packages/daemon/providers":   2,
	"github.com/yldm-ai/kaji/packages/daemon/schedule":    1,
	"github.com/yldm-ai/kaji/packages/daemon/scripts":     1,
	"github.com/yldm-ai/kaji/packages/daemon/server":      8,
	"github.com/yldm-ai/kaji/packages/daemon/session":     3,
}

// testLinkMemory is what linking a test program takes. The largest ones take more, but seldom at the same time.
const testLinkMemory = 1 << 30

// maxReport limits what of a failed check is kept in the state and shown.
const maxReport = 4000

// Check vets and tests the backend and the CLI of a fetched commit as the job "backend" of ci.yml does. The tests run in a clone, because some look at the history, and with an empty home, so that they cannot reach the Kaji, the sign-ins and the settings of the person who runs the rollout.
//
// A commit whose files are those of the last one that passed, apart from the ones that tested leaves out, passes without another run; about half of the merges change the desktop app only. For all others every test runs, because Go's cache of test results does not notice a change of the files outside of a module that some tests read. What was compiled is reused, for which -trimpath keeps the directory of the clone out of the key.
func (s Source) Check(ctx context.Context, commit string) error {
	tree, err := git(ctx, s.repo(), "-c", "core.quotePath=false", "ls-tree", "-r", commit)
	if err != nil {
		return err
	}
	version, err := exec.CommandContext(ctx, "go", "env", "GOVERSION").Output()
	if err != nil {
		return fmt.Errorf("go env: %w", err)
	}
	var untested []string
	sum := sha256.New()
	sum.Write(version)
	for line := range strings.Lines(tree) {
		if _, name, _ := strings.Cut(strings.TrimSpace(line), "\t"); tested(name) {
			_, _ = io.WriteString(sum, line)
		} else {
			untested = append(untested, name)
		}
	}
	key, passed := hex.EncodeToString(sum.Sum(nil)), filepath.Join(s.Dir, "checked")
	if last, err := os.ReadFile(passed); err == nil && string(last) == key {
		s.log("%s changes nothing that the tests of the backend and the CLI reach, and they passed before", short(commit))
		return nil
	}
	if err := s.runTests(ctx, commit, untested); err != nil {
		return err
	}
	return os.WriteFile(passed, []byte(key), 0o600)
}

// tested reports whether a file of the repository can matter to the tests of the backend and the CLI. The clone they run in lacks the others, so a test that needs one of those fails instead of missing a change of it.
func tested(name string) bool {
	if name == "apps/kaji/nsgo.yaml" || strings.HasPrefix(name, "apps/kaji/tools/") {
		return true
	}
	for _, dir := range []string{".agents/", ".claude/", "apps/kaji/", "apps/site/", "docs/"} {
		if strings.HasPrefix(name, dir) {
			return false
		}
	}
	return strings.Contains(name, "/") || !strings.HasSuffix(name, ".md")
}

// runTests is Check without the shortcut, in a clone without the files untested.
func (s Source) runTests(ctx context.Context, commit string, untested []string) error {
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
	for _, name := range untested {
		if err := os.Remove(filepath.Join(src, name)); err != nil {
			return err
		}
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
	output := func(dir, name string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir, cmd.Env = dir, env
		// What a test left running must not hold the rollout up. The go command waits as long.
		cmd.WaitDelay = time.Minute
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return stdout.String(), fmt.Errorf("%w: %s", err, report(stdout.String()+stderr.String()))
		}
		return stdout.String(), nil
	}
	run := func(args ...string) (string, error) {
		out, err := output(src, "go", args...)
		if err != nil {
			err = fmt.Errorf("go %s: %w", args[0], err)
		}
		return out, err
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
	list, err := run(append([]string{"list", "-f", "{{.ImportPath}}\t{{.Dir}}\t{{or .TestGoFiles .XTestGoFiles | len}}"}, packages...)...)
	if err != nil {
		return err
	}
	// The programs are compiled in groups, and those of a group run while the next one is compiled. The first has the packages that take longest. The go command names a program after the last element of its package, so a group has each name once.
	type program struct{ pkg, dir, path string }
	var groups [][]program
	named := map[string]bool{}
	for line := range strings.Lines(list) {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) != 3 {
			return fmt.Errorf("go list: unexpected line %q", line)
		}
		if f[2] == "0" {
			continue
		}
		i := 1
		if split[f[0]] > 0 {
			i = 0
		}
		folder := func() string { return filepath.Join(dir, "bin", strconv.Itoa(i)) }
		file := path.Base(f[0]) + ".test"
		for named[filepath.Join(folder(), file)] {
			i++
		}
		named[filepath.Join(folder(), file)] = true
		for len(groups) <= i {
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], program{f[0], f[1], filepath.Join(folder(), file)})
	}

	// again holds what failed once, to be repeated when nothing else of the check runs.
	type repeat struct {
		pkg   string
		first error
		run   func() error
	}
	var (
		mu    sync.Mutex
		again []repeat
		vet   sync.WaitGroup
		tests errgroup.Group
		// starting waits until every program of the compiled groups was given to tests.
		starting sync.WaitGroup
		// The part that took longest is where the next minute is to be found.
		longest time.Duration
		slowest string
	)
	// A failure that is not repeated ends the rest, and is the one to tell about.
	ctx, fail := context.WithCancelCause(ctx)
	defer fail(nil)
	// start runs the tests of a program. They mostly wait, so more of them run at the same time than there are processors.
	procs := runtime.GOMAXPROCS(0)
	tests.SetLimit(2 * procs)
	start := func(p program) error {
		parts := []string{"-test.run=."}
		if n := split[p.pkg]; n > 1 {
			names, err := output(p.dir, p.path, "-test.list=.")
			if err != nil {
				return fmt.Errorf("list the tests of %s: %w", p.pkg, err)
			}
			parts = divide(testNames(names), n)
		}
		for _, only := range parts {
			// As the go command starts it.
			test := func() error {
				if _, err := output(p.dir, p.path, "-test.paniconexit0", "-test.timeout=15m", only); err != nil {
					return fmt.Errorf("go test %s: %w", p.pkg, err)
				}
				return nil
			}
			tests.Go(func() error {
				if ctx.Err() != nil {
					return nil
				}
				began := time.Now()
				err := test()
				mu.Lock()
				defer mu.Unlock()
				if d := time.Since(began); d > longest {
					longest, slowest = d, p.pkg
				}
				if err != nil {
					again = append(again, repeat{p.pkg, err, test})
				}
				return nil
			})
		}
		return nil
	}
	startVet := sync.OnceFunc(func() {
		vet.Go(func() {
			if _, err := run(append([]string{"vet", fmt.Sprintf("-p=%d", max(1, procs/4)), "-trimpath"}, packages...)...); err != nil {
				fail(err)
			}
		})
	})
	began, count := time.Now(), 0
	for i, group := range groups {
		if len(group) == 0 {
			continue
		}
		folder := filepath.Dir(group[0].path)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			fail(err)
			break
		}
		// Linking takes memory and processors, of which the builds for the platforms, beside this, get the other half.
		args := []string{"test", fmt.Sprintf("-p=%d", devrelease.Lanes(ctx, max(1, procs/2), testLinkMemory)), "-trimpath", "-c", "-o", folder + string(filepath.Separator)}
		for _, p := range group {
			args = append(args, p.pkg)
		}
		if _, err := run(args...); err != nil {
			fail(err)
			break
		}
		if i == len(groups)-1 {
			// Most of its work is done by now.
			startVet()
		}
		count += len(group)
		// Waiting for a free place must not hold up the next group.
		starting.Go(func() {
			for _, p := range group {
				if err := start(p); err != nil {
					fail(err)
					return
				}
			}
		})
	}
	startVet() // also when there is no test
	compiled := time.Now()
	starting.Wait()
	_ = tests.Wait()
	ran := time.Now()
	vet.Wait()
	s.log("%s: the last of %d test programs was compiled after %s and ended after %s, the longest part took %s for %s, and vet %s more", short(commit), count, compiled.Sub(began).Round(time.Second), ran.Sub(began).Round(time.Second), longest.Round(time.Second), slowest, time.Since(ran).Round(time.Second))
	// A test that fails now and then must not keep a release from everybody until the next merge. One that fails twice in a row does.
	for _, r := range again {
		if ctx.Err() != nil {
			break
		}
		if err := r.run(); err != nil {
			return err
		}
		s.log("the tests of %s failed once and passed when they were repeated: %v", r.pkg, r.first)
	}
	return context.Cause(ctx)
}

func (s Source) log(format string, args ...any) {
	if s.Log != nil {
		s.Log(format, args...)
	}
}

// testNames returns what a test program runs by default, from the output of its flag -test.list.
func testNames(list string) []string {
	return slices.DeleteFunc(strings.Fields(list), func(name string) bool { return strings.HasPrefix(name, "Benchmark") })
}

// divide returns a flag for each of up to n runs of a test program that together run every test once. The last one leaves out what the others run instead of naming its own, so that no test can be missed.
func divide(tests []string, n int) []string {
	n = max(1, min(n, len(tests)))
	groups := make([][]string, n)
	for i, name := range tests {
		groups[i%n] = append(groups[i%n], name)
	}
	var flags, others []string
	for _, names := range groups[:n-1] {
		flags = append(flags, "-test.run=^("+strings.Join(names, "|")+")$")
		others = append(others, names...)
	}
	if len(others) == 0 {
		return []string{"-test.run=."}
	}
	return append(flags, "-test.skip=^("+strings.Join(others, "|")+")$")
}

// report leaves out what the go command says about downloads, and what tests printed before the first failure.
func report(out string) string {
	var b strings.Builder
	for line := range strings.Lines(out) {
		if !strings.HasPrefix(line, "go: downloading ") {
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
