//go:build !js

package autoreview

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// grantWords are the programs an "always allow" may cover with any arguments, and how many words say what they do: "pytest", "git commit", "gh pr create". Only development tools whose named subcommand works on the project are here; interpreters, shells, file, container and network tools can do anything with other arguments, so only their exact command can be allowed for good.
var grantWords = map[string]int{
	"pytest": 1, "jest": 1, "vitest": 1, "tsc": 1, "eslint": 1, "prettier": 1, "ruff": 1, "mypy": 1, "black": 1, "gofmt": 1, "rustfmt": 1, "swiftlint": 1, "ctest": 1,
	"git": 2, "go": 2, "cargo": 2, "npm": 2, "pnpm": 2, "yarn": 2, "bun": 2, "swift": 2, "dotnet": 2, "flutter": 2, "dart": 2, "golangci-lint": 2,
	"gh": 3,
}

// targetBins run every operand as a target of its own, so each target needs its own rule: "make test deploy" is not covered by "make test".
var targetBins = map[string]bool{"make": true, "just": true, "ninja": true, "gradle": true, "mvn": true}

// targetOptions are the options that leave a targetBins program at the project's own build file and settings.
var targetOptions = regexp.MustCompile(`^(-[jkl]\d*|-[qsB]|--(jobs|keep-going|silent|quiet|offline|no-daemon|always-make)(=\d+)?|\d+)$`)

// subcommand is what a word must look like to name what a program does; anything else is an argument.
var subcommand = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9:_-]*$`)

// packageManagers name a script of the project after "run".
var packageManagers = map[string]bool{"npm": true, "pnpm": true, "yarn": true, "bun": true}

// ungrantable run code or change settings of the caller's choosing, destroy work or publish it, so their arguments always matter.
var ungrantable = map[string]bool{
	"git config": true, "git clean": true, "git checkout": true, "git restore": true, "git reset": true, "git stash": true, "git push": true, "git remote": true, "git submodule": true, "git bisect": true, "git filter-branch": true, "git worktree": true, "git update-ref": true, "git reflog": true, "git gc": true,
	"go run": true, "go generate": true, "go tool": true, "go install": true, "go env": true, "go clean": true,
	"cargo install": true, "cargo publish": true, "cargo login": true, "cargo owner": true, "cargo yank": true,
	"swift package": true, "dotnet tool": true, "dotnet nuget": true, "dotnet run": true, "dart run": true, "dart pub": true, "dart compile": true,
}

// ungrantableScripts are the same for the package managers, which also run a project's scripts by name.
var ungrantableScripts = map[string]bool{
	"exec": true, "x": true, "dlx": true, "node": true, "config": true, "set": true, "explore": true, "publish": true, "unpublish": true, "deprecate": true, "dist-tag": true, "owner": true, "access": true, "token": true, "login": true, "link": true, "create": true, "init": true,
}

// ghActions are what the GitHub command line may do for good; the others can delete, change access or call any API.
var ghActions = map[string]bool{"list": true, "view": true, "status": true, "diff": true, "checks": true, "watch": true, "create": true, "comment": true}

// ghTopics are the GitHub objects those actions are harmless on.
var ghTopics = map[string]bool{"pr": true, "issue": true, "run": true, "release": true, "label": true, "workflow": true, "repo": true}

// CommandRules returns the permission rules that "always allow this command" adds for a shell request, nil when it runs no shell command in the workspace. A command made only of grantWords programs is covered with other arguments too, one rule for each; any other is covered as it is.
func CommandRules(req protocol.SessionPermissionRequest, cwd string) []protocol.PermissionRule {
	a := FromRequest(req, cwd)
	roots := resolveRoots([]string{cwd})
	if a.Kind != KindShell || a.Command == "" || len(a.Command) > maxShellChars || !insideRoots(absPath(a.Cwd, cwd), roots) {
		return nil
	}
	c := &shellCheck{cwd: absPath(a.Cwd, cwd), roots: roots, verdict: Verdict{Outcome: Allow}, naming: true}
	c.script(a.Command)
	names := c.names
	if len(names) == 0 {
		names = c.reads
	}
	if c.verdict.Outcome != Allow || len(names) == 0 {
		return []protocol.PermissionRule{{Command: a.Command, Exact: true}}
	}
	var out []protocol.PermissionRule
	for _, n := range names {
		if r := (protocol.PermissionRule{Command: n}); !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// name records what one command of the script does, or asks for a review when only this exact command can be allowed for good. Programs that only read are named apart: next to another program they need no rule of their own.
func (c *shellCheck) name(name string, args []string) {
	switch {
	case name == "cd":
		c.cd(args)
		return
	case readOnlyBins[name]:
		if unsafeOption(name, args) {
			c.review(reasonUnsafeOption)
		}
		c.reads = append(c.reads, name)
		return
	}
	if slices.ContainsFunc(args, c.leavesWorkspace) {
		c.review(reasonOutsideWorkspace)
		return
	}
	if targetBins[name] {
		c.targets(name, args)
		return
	}
	depth := grantWords[name]
	if len(args) > 1 && packageManagers[name] && args[0] == "run" {
		depth++
	}
	if depth == 0 || len(args) < depth-1 {
		c.review(reasonNotAllowlisted)
		return
	}
	words, rest := args[:depth-1], args[depth-1:]
	if slices.ContainsFunc(words, func(w string) bool { return !subcommand.MatchString(w) }) {
		c.review(reasonNotAllowlisted)
		return
	}
	key := strings.Join(append([]string{name}, words...), " ")
	switch {
	case ungrantable[key],
		packageManagers[name] && ungrantableScripts[words[0]],
		name == "gh" && (!ghTopics[words[0]] || !ghActions[words[1]] || key == "gh repo create"),
		name == "git" && destructiveGit(rest),
		name == "pytest" && hasAnyFlag(rest, pytestUnsafeFlags...):
		c.review(reasonNotAllowlisted)
		return
	}
	if len(words) > 0 {
		c.options(name, words[0], rest)
	}
	c.names = append(c.names, key)
}

// targets names every target of a build tool. An option or variable that could point it at another build file or change what the target runs leaves only the exact command.
func (c *shellCheck) targets(name string, args []string) {
	named := false
	for _, a := range args {
		switch {
		case targetOptions.MatchString(a):
		case subcommand.MatchString(a):
			c.names = append(c.names, name+" "+a)
			named = true
		default:
			c.review(reasonUnsafeOption)
			return
		}
	}
	if !named {
		c.names = append(c.names, name)
	}
}

// leavesWorkspace reports an argument that names a path outside the workspace, also as the value of an option.
func (c *shellCheck) leavesWorkspace(arg string) bool {
	if strings.HasPrefix(arg, "-") {
		_, v, ok := strings.Cut(arg, "=")
		if !ok {
			return false
		}
		arg = v
	}
	if !filepath.IsAbs(arg) && !strings.HasPrefix(arg, "/") && !strings.HasPrefix(arg, "~") && !slices.Contains(strings.Split(arg, "/"), "..") {
		return false
	}
	return !insideResolvedRoots(resolvePath(absPath(arg, c.cwd)), c.roots)
}

// destructiveGit reports options that discard work, rewrite a remote or run a program, whatever the subcommand.
func destructiveGit(args []string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "+") || strings.HasPrefix(a, ":") {
			// A forced or deleting refspec of git push.
			return true
		}
		for _, opt := range append([]string{"--force", "--hard", "--delete", "--mirror", "--prune"}, gitExternalOptions...) {
			if strings.HasPrefix(a, opt) {
				return true
			}
		}
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsAny(a, "fDdx") {
			return true
		}
	}
	return false
}
