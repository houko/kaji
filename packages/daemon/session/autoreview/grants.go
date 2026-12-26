//go:build !js

package autoreview

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// grantTools are the programs an "always allow" may cover with any arguments the checks below let through. Only development tools that work on the project are here; interpreters, shells, file, container and network tools can do anything with other arguments, so only their exact command can be allowed for good.
var grantTools = map[string]bool{"pytest": true, "jest": true, "vitest": true, "tsc": true, "eslint": true, "prettier": true, "ruff": true, "mypy": true, "black": true, "gofmt": true, "rustfmt": true, "swiftlint": true}

// grantCommands are the same for programs whose next word says what they do. It lists what may be allowed rather than what may not: such a program can have commands of its own that run anything, and new versions add more.
var grantCommands = map[string]map[string]bool{
	"git":           set("add", "commit", "status", "diff", "log", "show", "blame", "branch", "tag", "fetch", "pull", "merge", "rebase", "cherry-pick", "revert", "switch", "mv", "rm"),
	"go":            set("build", "test", "vet", "fmt", "list", "doc", "version"),
	"cargo":         set("build", "check", "test", "bench", "clippy", "fmt", "doc", "metadata", "tree"),
	"npm":           set("test", "ci"),
	"pnpm":          set("test"),
	"yarn":          set("test"),
	"bun":           set("test"),
	"swift":         set("build", "test"),
	"flutter":       set("analyze", "test"),
	"dart":          set("analyze", "test", "format"),
	"golangci-lint": set("run", "fmt"),
}

func set(words ...string) map[string]bool {
	out := make(map[string]bool, len(words))
	for _, w := range words {
		out[w] = true
	}
	return out
}

// targetBins run every operand as a target of its own, so each target needs its own rule: "make test deploy" is not covered by "make test".
var targetBins = map[string]bool{"make": true, "just": true, "ninja": true, "gradle": true, "mvn": true}

// isTargetOption matches options that leave a targetBins program at the project's own build file and settings:
// ^(-[jkl]\d*|-[qsB]|--(jobs|keep-going|silent|quiet|offline|no-daemon|always-make)(=\d+)?|\d+)$
func isTargetOption(s string) bool {
	if s == "" {
		return false
	}
	if s[0] >= '0' && s[0] <= '9' {
		for i := 1; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
		return true
	}
	if s[0] != '-' || len(s) < 2 {
		return false
	}
	if s[1] != '-' {
		switch s[1] {
		case 'j', 'k', 'l':
			for i := 2; i < len(s); i++ {
				if s[i] < '0' || s[i] > '9' {
					return false
				}
			}
			return true
		case 'q', 's', 'B':
			return len(s) == 2
		}
		return false
	}
	name, val, hasEq := strings.Cut(s[2:], "=")
	switch name {
	case "jobs", "keep-going", "silent", "quiet", "offline", "no-daemon", "always-make":
	default:
		return false
	}
	if !hasEq {
		return true
	}
	if val == "" {
		return false
	}
	for i := 0; i < len(val); i++ {
		if val[i] < '0' || val[i] > '9' {
			return false
		}
	}
	return true
}

// isSubcommandWord matches ^[A-Za-z][A-Za-z0-9:_-]*$ without allocating.
func isSubcommandWord(s string) bool {
	if s == "" {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == ':' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func hasDotDotSegment(s string) bool {
	for start := 0; start < len(s); {
		slash := strings.IndexByte(s[start:], '/')
		var seg string
		if slash < 0 {
			seg = s[start:]
			start = len(s)
		} else {
			seg = s[start : start+slash]
			start += slash + 1
		}
		if seg == ".." {
			return true
		}
	}
	return false
}

// packageManagers name a script of the project after "run".
var packageManagers = map[string]bool{"npm": true, "pnpm": true, "yarn": true, "bun": true}

// ghActions are what the GitHub command line may do for good; the others can delete, change access or call any API.
var ghActions = map[string]bool{"list": true, "view": true, "status": true, "diff": true, "checks": true, "watch": true, "create": true, "comment": true}

// ghTopics are the GitHub objects those actions are harmless on.
var ghTopics = map[string]bool{"pr": true, "issue": true, "run": true, "release": true, "label": true, "workflow": true, "repo": true}

// CommandRules returns the permission rules that "always allow this command" adds for a shell request, nil when it runs no shell command in the workspace. A command made only of grantTools and grantCommands is covered with other arguments too, one rule for each; any other is covered as it is.
func CommandRules(req protocol.SessionPermissionRequest, cwd string) []protocol.PermissionRule {
	a := FromRequest(req, cwd)
	if a.Kind != KindShell || a.Command == "" || len(a.Command) > maxShellChars {
		return nil
	}
	var rootBuf [1]string
	var roots []string
	cleanRoot := cleanPathFast(cwd)
	if cleanRoot != "" {
		rootBuf[0] = resolvePath(cleanRoot)
		roots = rootBuf[:]
	}
	cmdCwd := cleanRoot
	cmdCwdResolved := rootBuf[0]
	if a.Cwd != "" && a.Cwd != cwd {
		cmdCwd = absPath(a.Cwd, cwd)
		if cmdCwd != cleanRoot {
			cmdCwdResolved = resolvePath(cmdCwd)
		}
	}
	if !insideResolvedRoots(cmdCwdResolved, roots) {
		return nil
	}
	c := &shellCheck{cwd: cmdCwd, cwdResolved: cmdCwdResolved, roots: roots, verdict: Verdict{Outcome: Allow}, naming: true}
	c.script(a.Command)
	names := c.names
	if len(names) == 0 {
		names = c.reads
	}
	if c.verdict.Outcome != Allow || len(names) == 0 {
		return []protocol.PermissionRule{{Command: a.Command, Exact: true}}
	}
	out := make([]protocol.PermissionRule, 0, len(names))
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
	for _, a := range args {
		if c.leavesWorkspace(a) {
			c.review(reasonOutsideWorkspace)
			return
		}
	}
	if targetBins[name] {
		c.targets(name, args)
		return
	}
	words := commandWords(name, args)
	if words < 0 {
		c.review(reasonNotAllowlisted)
		return
	}
	rest := args[words:]
	switch {
	case name == "git" && riskyGit(args[0], rest),
		name == "pytest" && hasAnyFlag(rest, pytestUnsafeFlags...),
		name == "swift" && hasAnyFlag(rest, swiftUnsafeFlags...):
		c.review(reasonUnsafeOption)
		return
	}
	if words > 0 {
		c.options(name, args[0], rest)
	}
	var label string
	switch words {
	case 0:
		label = name
	case 1:
		label = name + " " + args[0]
	case 2:
		label = name + " " + args[0] + " " + args[1]
	default:
		label = strings.Join(append([]string{name}, args[:words]...), " ")
	}
	c.names = append(c.names, label)
}

// commandWords is how many of the arguments say what the program does: none for "pytest", one for "git commit", two for "npm run lint" and "gh pr create". It is negative for what only its exact command may allow.
func commandWords(name string, args []string) int {
	switch {
	case grantTools[name]:
		return 0
	case len(args) == 0:
		return -1
	case grantCommands[name][args[0]]:
		return 1
	case len(args) == 1:
		return -1
	case packageManagers[name] && args[0] == "run" && isSubcommandWord(args[1]),
		name == "gh" && ghTopics[args[0]] && ghActions[args[1]] && (args[0] != "repo" || args[1] != "create"):
		return 2
	}
	return -1
}

// targets names every target of a build tool. An option or variable that could point it at another build file or change what the target runs leaves only the exact command.
func (c *shellCheck) targets(name string, args []string) {
	named := false
	for _, a := range args {
		switch {
		case isTargetOption(a):
		case isSubcommandWord(a):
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
	if !filepath.IsAbs(arg) && !strings.HasPrefix(arg, "/") && !strings.HasPrefix(arg, "~") && !hasDotDotSegment(arg) {
		return false
	}
	return !insideResolvedRoots(resolvePath(absPath(arg, c.cwd)), c.roots)
}

// swiftUnsafeFlags hand options to the compiler or linker, which can load plugins, or lift the sandbox of the package's own plugins.
var swiftUnsafeFlags = []string{"-Xcc", "-Xcxx", "-Xswiftc", "-Xlinker", "--disable-sandbox", "--toolchain", "--toolset"}

// gitUnsafeOptions discard work, rewrite a remote or run a program, whatever the command.
var gitUnsafeOptions = append([]string{"--force", "--hard", "--delete", "--mirror", "--prune", "--discard-changes"}, gitExternalOptions...)

// riskyGit reports arguments that make one of git's everyday commands discard work, reach another repository or run a program.
func riskyGit(sub string, args []string) bool {
	letters := "fDdx"
	switch sub {
	case "branch", "switch":
		// Forced renames, copies and creations lose the branch that had the name.
		letters += "MC"
	case "merge", "pull", "rebase":
		// A strategy that git does not know is a program of that name.
		letters += "s"
	}
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "+"), strings.HasPrefix(a, ":"):
			// A forced or deleting refspec.
			return true
		case (sub == "fetch" || sub == "pull") && strings.Contains(a, ":"):
			// An address instead of a configured remote, or a refspec that writes a local branch.
			return true
		case a == "--strategy", strings.HasPrefix(a, "--strategy="):
			return true
		case slices.ContainsFunc(gitUnsafeOptions, func(opt string) bool { return strings.HasPrefix(a, opt) || abbreviates(a, opt) }):
			return true
		case strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsAny(a, letters):
			return true
		}
	}
	return false
}
