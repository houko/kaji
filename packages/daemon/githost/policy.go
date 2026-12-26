//go:build !js

package githost

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// What a client may run. Whoever holds workspace.write can also open a terminal, so this is not what keeps strangers out: it keeps this request to what a Git view does, so that it cannot be used as a general command runner by mistake or by a client with a bug. In particular no option passes that makes git run another command or work on files outside the repository: each command has a list of those it takes, spelled out in full.

const (
	flagOpt uint8 = 1 << iota
	flagVal
	flagInput
)

// gitCommand is what a Git view uses of a git command. The lists are separated by spaces.
type gitCommand struct {
	// actions, unless empty, are what its first argument may be.
	actions string
	// options are those without a value or with one after "=", and values those followed by one, which a short option may also have attached.
	options, values string
	// input are the options that name a file, which must be "-", standard input.
	input string
	// reads marks a command that changes nothing, and readActions the first arguments with which others do not.
	reads       bool
	readActions string

	// Pre-parsed lookup sets populated in init() to avoid allocations per command check.
	changeName    string
	actionSet     map[string]struct{}
	flagKinds     map[string]uint8
	readActionSet map[string]struct{}
}

// gitCommands are the git commands a Git view uses, but for git config, which checkConfig knows.
var gitCommands = map[string]*gitCommand{
	"add":          {options: "--all -A --update -u --intent-to-add -N --force -f"},
	"am":           {actions: "--continue --abort --skip", options: "--continue --abort --skip"},
	"apply":        {options: "--check --cached --index --3way --reverse -R --recount --unidiff-zero --whitespace"},
	"bisect":       {actions: "start good bad skip reset"},
	"blame":        {options: "--porcelain --line-porcelain -w -M -C", reads: true},
	"branch":       {options: "--delete -d -D --move -m --no-track --track --set-upstream-to --unset-upstream --force -f"},
	"cat-file":     {options: "-e -p -s -t", reads: true},
	"checkout":     {options: "--quiet --ours --theirs --detach --track --no-track", values: "-b"},
	"cherry-pick":  {options: "--quiet --no-commit -x --continue --abort --skip", values: "-m"},
	"clean":        {options: "--force -f --quiet -d -x"},
	"commit":       {options: "--quiet --amend --only --no-edit --allow-empty --cleanup --signoff", values: "-m --message", input: "-F --file"},
	"commit-tree":  {values: "-p -m", input: "-F"},
	"diff":         {options: "--cached --staged --name-only --name-status --numstat --stat --diff-filter --no-color --text --binary -z -M", reads: true},
	"diff-tree":    {options: "--root --no-commit-id --name-only --name-status --numstat -r -p -z -M", reads: true},
	"fetch":        {options: "--all --prune --quiet --tags"},
	"for-each-ref": {options: "--format --count --sort --merged --no-merged --contains --points-at", reads: true},
	"format-patch": {options: "--stdout --max-count", reads: true},
	"hash-object":  {options: "--stdin -w"},
	"lfs":          {actions: "version track untrack ls-files status locks lock unlock pull fetch prune", options: "--json --force -l --long -s --size", readActions: "version ls-files status locks"},
	"log":          {options: "--all --branches --remotes --tags --date-order --topo-order --reverse --follow --no-merges --first-parent --format --pretty --decorate-refs --regexp-ignore-case --grep --author --since --until --max-count -g -z", values: "-n -G", reads: true},
	"ls-files":     {options: "--cached --others --deleted --modified --unmerged --stage --exclude-standard -z", reads: true},
	"ls-tree":      {options: "--name-only --long -l -r -z", reads: true},
	"merge":        {options: "--quiet --no-edit --no-autostash --autostash --squash --no-commit --no-ff --ff-only --abort --continue", values: "-m"},
	"merge-base":   {options: "--is-ancestor --all", reads: true},
	"pull":         {options: "--quiet --no-edit --rebase --no-rebase --autostash --no-autostash --ff-only --prune"},
	"push":         {options: "--quiet --tags --force-with-lease --set-upstream -u --delete"},
	"rebase":       {options: "--quiet --interactive --root --autostash --no-autostash --update-refs --continue --abort --skip"},
	"remote":       {options: "-v"},
	"replay":       {options: "--ref-action", values: "--onto"},
	"reset":        {options: "--soft --mixed --hard --merge --keep --quiet"},
	"restore":      {options: "--staged --worktree --source --quiet"},
	"rev-list":     {options: "--all --count --left-right --not --branches --remotes --tags --max-count", reads: true},
	"rev-parse":    {options: "--verify --quiet --short --abbrev-ref --symbolic-full-name --show-toplevel --show-prefix --absolute-git-dir --git-common-dir --path-format", reads: true},
	"revert":       {options: "--quiet --no-commit --no-edit --continue --abort --skip", values: "-m"},
	"rm":           {options: "--cached --force -f --ignore-unmatch --quiet -r"},
	"show":         {options: "--no-patch --stat --name-only --name-status --format --pretty -z", reads: true},
	"show-ref":     {options: "--verify --quiet", reads: true},
	"stash":        {options: "--quiet --include-untracked -u --staged --keep-index --index --format -p", values: "--message -m", readActions: "list show"},
	"status":       {options: "--porcelain --short --branch --untracked-files --ignored -z", reads: true},
	"submodule":    {actions: "status init update sync add deinit", options: "--init --recursive --force -f", readActions: "status"},
	"switch":       {options: "--quiet --discard-changes --detach --track --no-track", values: "--create -c"},
	"symbolic-ref": {options: "--quiet --short"},
	"tag":          {options: "--annotate -a --delete -d --cleanup", values: "-m --message", input: "-F --file"},
	"update-index": {options: "--add --remove --cacheinfo"},
	"update-ref":   {options: "-d", values: "-m"},
	"worktree":     {actions: "list add remove prune lock unlock", options: "--porcelain -z --quiet --force -f --detach --track --no-track", values: "-b -B --reason", readActions: "list"},
}

// remoteCommands may talk to a remote, over ssh for one.
var remoteCommands = []string{"git fetch", "git lfs", "git pull", "git push", "git remote", "git submodule"}

// reachesRemote reports whether the command that makes change, as checkGit calls it, may talk to a remote.
func reachesRemote(change string) bool { return slices.Contains(remoteCommands, change) }

// isWritableConfigKey matches ^(user\.(name|email)|gitflow\.(branch|prefix)\.[a-z]+)$ without regex overhead.
func isWritableConfigKey(k string) bool {
	if k == "user.name" || k == "user.email" {
		return true
	}
	rest, ok := strings.CutPrefix(k, "gitflow.")
	if !ok {
		return false
	}
	if tail, ok := strings.CutPrefix(rest, "branch."); ok {
		return isNonEmptyLowerASCII(tail)
	}
	if tail, ok := strings.CutPrefix(rest, "prefix."); ok {
		return isNonEmptyLowerASCII(tail)
	}
	return false
}

func isNonEmptyLowerASCII(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return true
}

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

var (
	allowedEnvSet  map[string]struct{}
	hostingAllowed map[string]map[string]map[string]map[string]struct{}
)

func wordSet(list string) map[string]struct{} {
	fields := strings.Fields(list)
	if len(fields) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		set[f] = struct{}{}
	}
	return set
}

func init() {
	for name, cmd := range gitCommands {
		cmd.changeName = "git " + name
		cmd.actionSet = wordSet(cmd.actions)
		cmd.readActionSet = wordSet(cmd.readActions)
		opts := strings.Fields(cmd.options)
		vals := strings.Fields(cmd.values)
		inps := strings.Fields(cmd.input)
		if n := len(opts) + len(vals) + len(inps); n > 0 {
			fk := make(map[string]uint8, n)
			for _, f := range opts {
				fk[f] |= flagOpt
			}
			for _, f := range vals {
				fk[f] |= flagVal
			}
			for _, f := range inps {
				fk[f] |= flagInput
			}
			cmd.flagKinds = fk
		}
		gitCommands[name] = cmd
	}
	allowedEnvSet = make(map[string]struct{}, len(allowedEnv))
	for _, e := range allowedEnv {
		allowedEnvSet[e] = struct{}{}
	}
	hostingAllowed = make(map[string]map[string]map[string]map[string]struct{}, len(hostingCommands))
	for prog, cmds := range hostingCommands {
		m := make(map[string]map[string]map[string]struct{}, len(cmds))
		for cmd, opts := range cmds {
			sub, act, _ := strings.Cut(cmd, " ")
			if m[sub] == nil {
				m[sub] = make(map[string]map[string]struct{}, 4)
			}
			set := make(map[string]struct{}, len(opts))
			for _, o := range opts {
				set[o] = struct{}{}
			}
			m[sub][act] = set
		}
		hostingAllowed[prog] = m
	}
}

func isOutsideRelPath(arg string) bool {
	if filepath.IsAbs(arg) {
		return true
	}
	if !strings.Contains(arg, "..") {
		return false
	}
	return strings.HasPrefix(filepath.ToSlash(filepath.Clean(arg)), "../")
}

// pathCheck reports why a path is outside what a command may use.
type pathCheck func(path string) error

// checkGit refuses a git command line outside the policy. dir checks a directory the command would work in, newWorktree one it would create. change names a command that changes something, such as "git rebase", and is empty for one that only reads.
func checkGit(args []string, dir, newWorktree pathCheck) (change string, err error) {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "--no-optional-locks", "--literal-pathspecs", "--no-pager":
			args = args[1:]
		case "-C":
			if len(args) < 2 {
				return "", errors.New("git -C needs a directory")
			}
			if err := dir(args[1]); err != nil {
				return "", err
			}
			args = args[2:]
		default:
			return "", fmt.Errorf("git option %s is not allowed", args[0])
		}
	}
	if len(args) == 0 {
		return "", errors.New("no git command")
	}
	name, args := args[0], args[1:]
	if name == "config" {
		reads, err := checkConfig(args, dir)
		if reads {
			return "", err
		}
		return "git config", err
	}
	command, ok := gitCommands[name]
	if !ok {
		return "", fmt.Errorf("git %s is not allowed", name)
	}
	first := ""
	if len(args) > 0 {
		first = args[0]
	}
	if len(command.actionSet) > 0 {
		if _, ok := command.actionSet[first]; !ok {
			return "", fmt.Errorf("this git %s command is not allowed", name)
		}
	}
	var opBuf [8]string
	operands, paths, err := command.split(name, args, opBuf[:0])
	if err != nil {
		return "", err
	}
	switch name {
	case "diff":
		// Outside paths turn git diff into a plain diff of any two files.
		for _, arg := range operands {
			if isOutsideRelPath(arg) {
				return "", fmt.Errorf("git diff %s is outside the repository", arg)
			}
		}
		for _, arg := range paths {
			if isOutsideRelPath(arg) {
				return "", fmt.Errorf("git diff %s is outside the repository", arg)
			}
		}
	case "hash-object", "apply":
		if len(operands) > 0 || len(paths) > 0 || name == "hash-object" && !slices.Contains(args, "--stdin") {
			return "", fmt.Errorf("git %s reads standard input only", name)
		}
	case "format-patch":
		if !slices.Contains(args, "--stdout") {
			return "", errors.New("git format-patch writes standard output only")
		}
	case "worktree":
		if first == "add" {
			if len(operands) < 2 {
				return "", errors.New("git worktree add needs a directory")
			}
			if err := newWorktree(operands[1]); err != nil {
				return "", err
			}
		}
	}
	_, isReadAction := command.readActionSet[first]
	if command.reads || isReadAction || name == "remote" && len(operands) == 0 || name == "symbolic-ref" && len(operands) == 1 {
		return "", nil
	}
	return command.changeName, nil
}

// split takes the options of git name from args and returns what is left, and the paths after "--". It refuses options outside the command's lists, also shortened ones, which git would take for the option they begin.
func (c *gitCommand) split(name string, args, operands []string) (_, paths []string, err error) {
	fk := c.flagKinds
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return operands, args[i+1:], nil
		}
		if len(arg) < 2 || arg[0] != '-' {
			operands = append(operands, arg)
			continue
		}
		option, value, attached := strings.Cut(arg, "=")
		if arg[1] != '-' {
			option, value, attached = arg[:2], arg[2:], len(arg) > 2
		}
		kind := fk[option]
		switch {
		case kind&flagOpt != 0 && (arg[1] == '-' || !attached):
			continue
		case kind&(flagVal|flagInput) == 0:
			return nil, nil, fmt.Errorf("git %s %s is not allowed", name, option)
		}
		if !attached {
			if i++; i >= len(args) {
				return nil, nil, fmt.Errorf("git %s %s needs a value", name, option)
			}
			value = args[i]
		}
		if kind&flagInput != 0 && value != "-" {
			return nil, nil, fmt.Errorf("git %s %s reads standard input only", name, option)
		}
	}
	return operands, nil, nil
}

// checkConfig allows reading settings, also those of a .gitmodules file, and changing those of writableConfig in the repository.
func checkConfig(options []string, dir pathCheck) (reads bool, err error) {
	file := false
	firstArg := ""
	hasArg := false
	for i := 0; i < len(options); i++ {
		switch options[i] {
		case "--get", "--get-regexp", "--get-all":
			reads = true
		case "--file":
			file = true
			if i++; i >= len(options) || filepath.Base(options[i]) != ".gitmodules" || dir(filepath.Dir(options[i])) != nil {
				return false, errors.New("git config reads no other file than .gitmodules")
			}
		case "--local", "--path", "--unset":
		default:
			if strings.HasPrefix(options[i], "-") {
				return false, fmt.Errorf("git config %s is not allowed", options[i])
			}
			if !hasArg {
				firstArg = options[i]
				hasArg = true
			}
		}
	}
	if !reads && (file || !hasArg || !isWritableConfigKey(firstArg)) {
		return false, errors.New("this git setting cannot be changed here")
	}
	return reads, nil
}

// checkHosting refuses a gh or glab command line outside the policy, and names one that creates something.
func checkHosting(program string, args []string, dir pathCheck) (change string, err error) {
	if len(args) < 2 {
		return "", fmt.Errorf("this %s command is not allowed", program)
	}
	allowed, ok := hostingAllowed[program][args[0]][args[1]]
	if !ok {
		return "", fmt.Errorf("%s %s %s is not allowed", program, args[0], args[1])
	}
	for i := 2; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			continue
		}
		if _, ok := allowed[args[i]]; !ok {
			return "", fmt.Errorf("%s %s %s %s is not allowed", program, args[0], args[1], args[i])
		}
		switch args[i] {
		case "--draft", "--closed", "--merged", "--all", "--yes", "--public", "--private":
			continue
		}
		// The value may begin with a dash, as a title can, and is not an option.
		i++
		if args[i-1] == "--source" {
			if i >= len(args) {
				return "", errors.New("--source needs a directory")
			}
			if err := dir(args[i]); err != nil {
				return "", err
			}
		}
	}
	if args[1] == "create" {
		change = program + " " + args[0] + " " + args[1]
	}
	return change, nil
}

// checkEnv refuses variables outside allowedEnv; script reports whether a path is in one of the client's temporary directories.
func checkEnv(env []string, script func(path string) bool) error {
	for _, entry := range env {
		if _, ok := allowedEnvSet[entry]; ok {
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
