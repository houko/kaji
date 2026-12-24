//go:build !js

package githost

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// What a client may run. Whoever holds workspace.write can also open a terminal, so this is not what keeps strangers out: it keeps this request to what a Git view does, so that it cannot be used as a general command runner by mistake or by a client with a bug. In particular it refuses every option that makes git run another command or work on files outside the repository.

// gitCommands are the git commands a Git view uses.
var gitCommands = []string{
	"add", "am", "apply", "bisect", "blame", "branch", "cat-file", "checkout", "cherry-pick", "clean", "commit", "commit-tree", "config", "diff", "diff-tree", "fetch", "for-each-ref", "format-patch", "hash-object", "lfs", "log", "ls-files", "ls-tree", "merge", "merge-base", "pull", "push", "rebase", "remote", "replay", "reset", "restore", "rev-list", "rev-parse", "revert", "rm", "show", "show-ref", "stash", "status", "submodule", "switch", "symbolic-ref", "tag", "update-index", "update-ref", "worktree",
}

// gitActions are the actions allowed of the commands that take one as their first argument.
var gitActions = map[string][]string{
	"am":        {"--continue", "--abort", "--skip"},
	"bisect":    {"start", "good", "bad", "skip", "reset"},
	"lfs":       {"version", "track", "untrack", "ls-files", "status", "locks", "lock", "unlock", "pull", "fetch", "prune"},
	"submodule": {"status", "init", "update", "sync", "add", "deinit"},
	"worktree":  {"list", "add", "remove", "prune", "lock", "unlock"},
}

// deniedGitOptions run another command, or read or write files outside the repository.
var deniedGitOptions = []string{
	"--exec", "--exec-path", "--upload-pack", "--receive-pack", "--ext-diff", "--textconv", "--open-files-in-pager", "--no-index", "--output", "--output-directory", "--git-dir", "--work-tree", "--separate-git-dir", "--unsafe-paths", "--pathspec-from-file", "--contents", "--template", "--reference", "--config", "--config-env", "--global", "--system", "--edit", "--editor", "--exclude-from",
}

// shortenedLookalikes are options of their own that a denied one begins with.
var shortenedLookalikes = []string{"--path", "--text"}

// writableConfig are the settings a Git view changes; others, such as core.fsmonitor or an alias, can name a command.
var writableConfig = regexp.MustCompile(`^(user\.(name|email)|gitflow\.(branch|prefix)\.[a-z]+)$`)

// hostingCommands are the commands and options allowed of the hosting CLIs, by program.
var hostingCommands = map[string]map[string][]string{
	"gh": {
		"pr list":     {"--repo", "--state", "--limit", "--json"},
		"pr view":     {"--repo", "--json"},
		"pr create":   {"--repo", "--title", "--body", "--base", "--head", "--draft"},
		"repo create": {"--public", "--private", "--source", "--remote"},
	},
	"glab": {
		"mr list":   {"--repo", "--output", "--per-page", "--closed", "--merged", "--all"},
		"mr view":   {"--repo", "--output"},
		"mr create": {"--repo", "--yes", "--title", "--description", "--target-branch", "--source-branch", "--draft"},
	},
}

// allowedEnv are the variables a client may set, with their values; GIT_EDITOR and GIT_SEQUENCE_EDITOR may also run a script in one of the client's temporary directories, which is how an interactive rebase receives its plan.
var allowedEnv = []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_EDITOR=true", "GH_PROMPT_DISABLED=1", "GLAB_NO_PROMPT=1", "NO_COLOR=1"}

// pathCheck reports why a path is outside what a command may use.
type pathCheck func(path string) error

// checkGit refuses a git command line outside the policy. dir checks a directory the command would work in, newWorktree one it would create.
func checkGit(args []string, dir, newWorktree pathCheck) error {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "--no-optional-locks", "--literal-pathspecs", "--no-pager":
			args = args[1:]
		case "-C":
			if len(args) < 2 {
				return errors.New("git -C needs a directory")
			}
			if err := dir(args[1]); err != nil {
				return err
			}
			args = args[2:]
		default:
			return fmt.Errorf("git option %s is not allowed", args[0])
		}
	}
	if len(args) == 0 {
		return errors.New("no git command")
	}
	command, args := args[0], args[1:]
	if !slices.Contains(gitCommands, command) {
		return fmt.Errorf("git %s is not allowed", command)
	}
	if actions := gitActions[command]; actions != nil && (len(args) == 0 || !slices.Contains(actions, args[0])) {
		return fmt.Errorf("this git %s command is not allowed", command)
	}
	options, paths := splitArgs(args)
	for i, arg := range options {
		if !strings.HasPrefix(arg, "--") {
			continue
		}
		name, value, assigned := strings.Cut(arg, "=")
		// A message is read from standard input, and .gitmodules is the one other file a view reads settings from.
		if name == "--file" {
			if !assigned && i+1 < len(options) {
				value = options[i+1]
			}
			if value == "-" || command == "config" && filepath.Base(value) == ".gitmodules" && dir(filepath.Dir(value)) == nil {
				continue
			}
			return fmt.Errorf("git %s %s is not allowed", command, arg)
		}
		// git takes any unambiguous beginning of an option for the option.
		if !slices.Contains(shortenedLookalikes, name) && slices.ContainsFunc(deniedGitOptions, func(denied string) bool { return strings.HasPrefix(denied, name) }) {
			return fmt.Errorf("git %s %s is not allowed", command, name)
		}
	}
	switch command {
	case "config":
		return checkConfig(options)
	case "commit", "tag":
		for i, arg := range options {
			if shortOption(arg, "Ft") && (i+1 >= len(options) || options[i+1] != "-") {
				return fmt.Errorf("git %s %s is not allowed", command, arg)
			}
		}
	case "rebase":
		if slices.ContainsFunc(options, func(arg string) bool { return shortOption(arg, "x") }) {
			return errors.New("git rebase --exec is not allowed")
		}
	case "ls-files":
		if slices.ContainsFunc(options, func(arg string) bool { return shortOption(arg, "X") }) {
			return errors.New("git ls-files -X is not allowed")
		}
	case "diff":
		// Outside paths turn git diff into a plain diff of any two files.
		for _, arg := range append(positional(options), paths...) {
			if filepath.IsAbs(arg) || strings.HasPrefix(filepath.ToSlash(filepath.Clean(arg)), "../") {
				return fmt.Errorf("git diff %s is outside the repository", arg)
			}
		}
	case "hash-object", "apply":
		if len(positional(options)) > 0 || len(paths) > 0 || command == "hash-object" && !slices.Contains(options, "--stdin") {
			return fmt.Errorf("git %s reads standard input only", command)
		}
	case "format-patch":
		if !slices.Contains(options, "--stdout") {
			return errors.New("git format-patch writes standard output only")
		}
	case "worktree":
		if args[0] == "add" {
			target := worktreeTarget(args[1:])
			if target == "" {
				return errors.New("git worktree add needs a directory")
			}
			return newWorktree(target)
		}
	}
	return nil
}

// splitArgs separates what precedes "--" from the paths after it.
func splitArgs(args []string) (options, paths []string) {
	if i := slices.Index(args, "--"); i >= 0 {
		return args[:i], args[i+1:]
	}
	return args, nil
}

func positional(args []string) []string {
	var out []string
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			out = append(out, arg)
		}
	}
	return out
}

// shortOption reports whether arg is a cluster of short options holding one of letters.
func shortOption(arg, letters string) bool {
	return len(arg) > 1 && arg[0] == '-' && arg[1] != '-' && strings.ContainsAny(arg[1:], letters)
}

// worktreeTarget is the directory git worktree add creates.
func worktreeTarget(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "-b" || args[i] == "-B":
			i++
		case !strings.HasPrefix(args[i], "-"):
			return args[i]
		}
	}
	return ""
}

// checkConfig allows reading settings, and changing those of writableConfig in the repository.
func checkConfig(options []string) error {
	read, file := false, false
	var rest []string
	for i := 0; i < len(options); i++ {
		switch options[i] {
		case "--get", "--get-regexp", "--get-all":
			read = true
		case "--file":
			file = true
			i++
		case "--local", "--path", "--unset":
		default:
			if strings.HasPrefix(options[i], "-") {
				return fmt.Errorf("git config %s is not allowed", options[i])
			}
			rest = append(rest, options[i])
		}
	}
	if read {
		return nil
	}
	if file || len(rest) == 0 || !writableConfig.MatchString(rest[0]) {
		return errors.New("this git setting cannot be changed here")
	}
	return nil
}

// checkHosting refuses a gh or glab command line outside the policy.
func checkHosting(program string, args []string, dir pathCheck) error {
	if len(args) < 2 {
		return fmt.Errorf("this %s command is not allowed", program)
	}
	command := args[0] + " " + args[1]
	allowed, ok := hostingCommands[program][command]
	if !ok {
		return fmt.Errorf("%s %s is not allowed", program, command)
	}
	for i := 2; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			continue
		}
		if !slices.Contains(allowed, args[i]) {
			return fmt.Errorf("%s %s %s is not allowed", program, command, args[i])
		}
		switch args[i] {
		case "--draft", "--closed", "--merged", "--all", "--yes", "--public", "--private":
			continue
		}
		// The value may begin with a dash, as a title can, and is not an option.
		i++
		if args[i-1] == "--source" {
			if i >= len(args) {
				return errors.New("--source needs a directory")
			}
			if err := dir(args[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkEnv refuses variables outside allowedEnv; script reports whether a path is in one of the client's temporary directories.
func checkEnv(env []string, script func(path string) bool) error {
	for _, entry := range env {
		if slices.Contains(allowedEnv, entry) {
			continue
		}
		name, value, _ := strings.Cut(entry, "=")
		if name == "GIT_EDITOR" || name == "GIT_SEQUENCE_EDITOR" {
			if quoted, ok := strings.CutPrefix(value, "sh '"); ok {
				if path, ok := strings.CutSuffix(quoted, "'"); ok && !strings.Contains(path, "'") && script(filepath.FromSlash(path)) {
					continue
				}
			}
		}
		return fmt.Errorf("environment variable %s is not allowed", name)
	}
	return nil
}
