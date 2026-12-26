//go:build !js

package autoreview

import (
	"os"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

// readOnlyBins only read files or print information (Cindy's SAFE_READONLY_BINS). env and printenv are left out on purpose: they dump the process environment, provider API keys included. Options that make some of them write files or run programs are checked in unsafeOption.
var readOnlyBins = map[string]bool{
	"ls": true, "pwd": true, "echo": true, "printf": true, "cat": true, "head": true, "tail": true, "wc": true, "stat": true, "file": true, "which": true,
	"type": true, "date": true, "whoami": true, "uname": true, "basename": true, "dirname": true,
	"realpath": true, "readlink": true, "true": true, "false": true, "test": true, "id": true,
	"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true, "find": true, "fd": true, "tree": true, "du": true, "df": true,
	"diff": true, "cmp": true, "sort": true, "uniq": true, "cut": true, "tr": true, "column": true, "nl": true, "tac": true,
	"jq": true, "yq": true, "base64": true, "md5": true, "md5sum": true, "sha1sum": true, "sha256sum": true, "shasum": true, "cksum": true,
}

// patternFirstBins take a search pattern as their first operand, which is never a path.
var patternFirstBins = map[string]bool{"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true}

// workspaceWriteBins create, copy, move or delete files; they are approved only when every operand stays inside the workspace.
var workspaceWriteBins = map[string]bool{"mkdir": true, "touch": true, "cp": true, "mv": true, "rm": true, "rmdir": true}

// privilegeBins run their command as another user.
var privilegeBins = map[string]bool{"sudo": true, "doas": true, "su": true, "pkexec": true, "run0": true}

// safeGitSubcommands only read the repository (Cindy's SAFE_GIT_SUBCOMMANDS without ls-remote, which contacts a remote).
var safeGitSubcommands = map[string]bool{
	"status": true, "log": true, "diff": true, "show": true, "rev-parse": true, "describe": true, "blame": true, "shortlog": true,
	"ls-files": true, "ls-tree": true, "grep": true, "rev-list": true, "merge-base": true, "show-ref": true, "whatchanged": true,
}

// gitListingSubcommands are read-only only with listing flags and no operands.
var gitListingSubcommands = map[string]map[string]bool{
	"branch": {"-a": true, "--all": true, "-r": true, "--remotes": true, "-v": true, "-vv": true, "--verbose": true, "--list": true, "--show-current": true, "--merged": true, "--no-merged": true},
	"tag":    {"-l": true, "--list": true},
	"remote": {"-v": true, "--verbose": true},
	"stash":  {"list": true},
}

// safeGitGlobalFlags may precede a read-only git subcommand.
var safeGitGlobalFlags = map[string]bool{"--no-pager": true, "--no-optional-locks": true, "--literal-pathspecs": true, "--no-replace-objects": true, "-P": true}

// gitExternalOptions let git run external programs, write files, or reconfigure itself; they escalate any git command (Cindy's classifyGit).
var gitExternalOptions = []string{"--ext-diff", "--textconv", "--upload-pack", "--receive-pack", "--exec", "--output", "--open-files-in-pager", "--config-env", "-O"}

// toolchainCommands are build, test and lint commands whose subcommand runs only the workspace's own code.
var toolchainCommands = map[string]map[string]bool{
	"go":     {"test": true, "vet": true, "build": true, "list": true, "version": true, "env": true, "doc": true, "fmt": true},
	"cargo":  {"test": true, "check": true, "build": true, "clippy": true, "fmt": true, "metadata": true, "tree": true},
	"npm":    {"test": true},
	"pnpm":   {"test": true},
	"yarn":   {"test": true},
	"bun":    {"test": true},
	"pytest": nil,
}

// npmRunScripts are package scripts approved through `npm run` and its equivalents.
var npmRunScripts = map[string]bool{"test": true, "lint": true, "typecheck": true, "build": true, "check": true}

// shellCheck accumulates the most restrictive verdict over every command of a script.
type shellCheck struct {
	cwd         string
	cwdResolved string
	roots       []string
	// nested counts the subshells (parentheses and pipeline stages) being walked; a cd there does not carry over to later commands, so it is not followed.
	nested int
	// cwdUnsure is set when a cd was followed that runs only if an earlier command of its list succeeded.
	cwdUnsure bool
	verdict   Verdict
	// readsOnly leaves out the commands that write in the workspace or run its code (see Reads).
	readsOnly bool
	// naming collects what the commands do in names and reads instead of judging the programs (see CommandRules); everything around them is judged all the same.
	naming       bool
	names, reads []string
}

func (c *shellCheck) note(v Verdict) { c.verdict = worse(c.verdict, v) }

func (c *shellCheck) review(reason string) { c.note(Verdict{Outcome: Review, Reason: reason}) }

// classifyShell parses a command with a real shell parser and approves it only when every command is allow-listed, every word is a plain literal, and every redirect stays inside the workspace.
func classifyShell(command, cwd string, roots []string) Verdict {
	resolvedRoots := resolveRoots(roots)
	cleanCwd := cleanPathFast(cwd)
	c := &shellCheck{cwd: cleanCwd, cwdResolved: resolvePath(cleanCwd), roots: resolvedRoots, verdict: Verdict{Outcome: Allow, Reason: reasonSafeCommand}}
	c.script(command)
	return c.verdict
}

func isShellReservedWord(w string) bool {
	switch w {
	case "if", "then", "else", "elif", "fi", "for", "while", "until", "do", "done",
		"case", "esac", "select", "in", "function", "coproc", "{", "}", "[[", "]]", "!":
		return true
	}
	return false
}

// splitSimpleCommand splits a plain single-command shell string without shell syntax, quotes,
// globs, expansions, redirects, comments, or leading env assignments into buf.
func splitSimpleCommand(command string, buf *[16]string) ([]string, bool) {
	n := 0
	i := 0
	for i < len(command) {
		for i < len(command) && (command[i] == ' ' || command[i] == '\t') {
			i++
		}
		if i >= len(command) {
			break
		}
		if n >= len(buf) {
			return nil, false
		}
		start := i
		hasEq := false
		for i < len(command) {
			c := command[i]
			if c == ' ' || c == '\t' {
				break
			}
			switch c {
			case '|', '&', ';', '<', '>', '(', ')', '$', '`', '\\', '"', '\'', '\n', '\r', '#', '~', '*', '?', '[', '{', '}', '!':
				return nil, false
			case '=':
				hasEq = true
			}
			i++
		}
		w := command[start:i]
		if n == 0 && (hasEq || isShellReservedWord(w)) {
			return nil, false
		}
		buf[n] = w
		n++
	}
	if n == 0 {
		return nil, false
	}
	return buf[:n], true
}

func (c *shellCheck) script(command string) {
	if len(command) > maxShellChars {
		c.review(reasonTooLong)
		return
	}
	var fastBuf [16]string
	if args, ok := splitSimpleCommand(command, &fastBuf); ok {
		c.callArgs(args)
		return
	}
	if strings.TrimSpace(command) == "" {
		c.review(reasonUnparsed)
		return
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		c.review(reasonUnparsed)
		return
	}
	if hasExpansion(f) {
		c.review(reasonExpansion)
	}
	c.stmts(f.Stmts)
}

// hasExpansion reports parameter, arithmetic, command or process substitutions and extended globs anywhere, here-document bodies included.
func hasExpansion(f *syntax.File) bool {
	found := false
	syntax.Walk(f, func(n syntax.Node) bool {
		switch n.(type) {
		case *syntax.ParamExp, *syntax.CmdSubst, *syntax.ProcSubst, *syntax.ArithmExp, *syntax.ExtGlob:
			found = true
		}
		return !found
	})
	return found
}

func (c *shellCheck) stmts(list []*syntax.Stmt) {
	for _, s := range list {
		c.knowsCwd()
		c.stmt(s)
	}
}

// knowsCwd asks for a review of a command that may run in another directory than the one followed here.
func (c *shellCheck) knowsCwd() {
	if c.cwdUnsure {
		c.review(reasonOutsideWorkspace)
	}
}

func (c *shellCheck) stmt(s *syntax.Stmt) {
	if s == nil {
		return
	}
	if s.Background || s.Coprocess || s.Disown {
		c.review(reasonBackground)
	}
	for _, r := range s.Redirs {
		c.redirect(r)
	}
	switch cmd := s.Cmd.(type) {
	case nil:
	case *syntax.CallExpr:
		c.call(cmd)
	case *syntax.BinaryCmd:
		pipe := cmd.Op == syntax.Pipe || cmd.Op == syntax.PipeAll
		if pipe {
			c.nested++
		}
		c.stmt(cmd.X)
		if cmd.Op == syntax.OrStmt {
			c.knowsCwd()
		}
		before := c.cwd
		c.stmt(cmd.Y)
		if c.cwd != before {
			c.cwdUnsure = true
			if cmd.Op == syntax.OrStmt {
				c.knowsCwd()
			}
		}
		if pipe {
			c.nested--
		}
	case *syntax.Subshell:
		c.nested++
		c.stmts(cmd.Stmts)
		c.nested--
	case *syntax.Block:
		c.stmts(cmd.Stmts)
	case *syntax.TimeClause:
		c.stmt(cmd.Stmt)
	default:
		c.review(reasonControlFlow)
	}
}

func (c *shellCheck) redirect(r *syntax.Redirect) {
	switch r.Op {
	case syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
		// Here-document bodies are stdin data; expansions inside them were already caught by hasExpansion.
		return
	}
	target, ok := wordValue(r.Word)
	if !ok {
		c.review(reasonExpansion)
		return
	}
	switch r.Op {
	case syntax.RdrIn, syntax.DplIn:
		if r.Op == syntax.DplIn && isFD(target) {
			return
		}
		if isCredentialPath(absPath(target, c.cwd)) {
			c.note(askVerdict(reasonCredential, protocol.AutoReviewCodeCredentialPath))
		}
		return
	case syntax.DplOut:
		if isFD(target) {
			return
		}
	}
	p := absPath(target, c.cwd)
	if safeDevices[p] {
		return
	}
	c.note(classifyWrite(p, c.roots, reasonRedirectOutside))
}

func (c *shellCheck) call(ce *syntax.CallExpr) {
	if len(ce.Assigns) > 0 {
		c.review(reasonEnvAssign)
	}
	var argBuf [16]string
	var args []string
	if len(ce.Args) <= len(argBuf) {
		args = argBuf[:0]
	} else {
		args = make([]string, 0, len(ce.Args))
	}
	for _, w := range ce.Args {
		v, ok := wordValue(w)
		if !ok {
			c.review(reasonExpansion)
			return
		}
		args = append(args, v)
	}
	c.callArgs(args)
}

func (c *shellCheck) callArgs(args []string) {
	args = stripWrappers(args)
	if len(args) == 0 {
		return
	}
	name := args[0]
	if privilegeBins[name] {
		c.note(askVerdict(reasonPrivilege, protocol.AutoReviewCodePrivilege))
		return
	}
	c.credentialOperands(name, args[1:])
	if strings.Contains(name, "/") {
		c.review(reasonExplicitPath)
		return
	}
	if c.naming {
		c.name(name, args[1:])
		return
	}
	switch {
	case readOnlyBins[name]:
		if unsafeOption(name, args[1:]) {
			c.review(reasonUnsafeOption)
		}
	case name == "cd":
		c.cd(args[1:])
	case name == "git":
		c.git(args[1:])
	case c.readsOnly:
		c.review(reasonNotAllowlisted)
	case workspaceWriteBins[name]:
		c.workspaceWrite(name, args[1:])
	case name == "gofmt":
		for _, op := range operands(args[1:]) {
			c.note(classifyWriteResolved(absPath(op, c.cwd), resolvePath(absPath(op, c.cwd)), c.roots, reasonOutsideWorkspace))
		}
	default:
		c.toolchain(name, args[1:])
	}
}

func (c *shellCheck) isCredentialOperand(p string) bool {
	if matchesCredentialPath(p) {
		return true
	}
	if c.cwd != "" {
		if realP, _, ok := resolvePathWithinRoot(p, c.cwd); ok {
			return realP != p && matchesCredentialPath(realP)
		}
	}
	realP := resolvePath(p)
	return realP != p && matchesCredentialPath(realP)
}

// credentialOperands asks the user when any operand names a credential file, whatever the command does with it.
func (c *shellCheck) credentialOperands(name string, args []string) {
	skipPattern := patternFirstBins[name] && !hasAnyFlag(args, "-e", "--regexp", "-f", "--file")
	for _, a := range args {
		v := a
		if strings.HasPrefix(a, "-") {
			// --file=path style options carry a path after the equals sign.
			_, after, ok := strings.Cut(a, "=")
			if !ok {
				continue
			}
			v = after
		} else if skipPattern {
			skipPattern = false
			continue
		}
		if v != "" && c.isCredentialOperand(absPath(v, c.cwd)) {
			c.note(askVerdict(reasonCredential, protocol.AutoReviewCodeCredentialPath))
			return
		}
	}
}

func (c *shellCheck) git(args []string) {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if !safeGitGlobalFlags[args[i]] {
			// -c, -C, --git-dir, --work-tree, --exec-path and similar point git at other configuration or programs.
			c.review(reasonGitExternal)
			return
		}
		i++
	}
	if i == len(args) {
		return
	}
	sub, rest := args[i], args[i+1:]
	for _, a := range rest {
		for _, opt := range gitExternalOptions {
			// Prefix matching also covers values attached to the option (-Ovim, --output=x).
			if strings.HasPrefix(a, opt) || abbreviates(a, opt) {
				c.review(reasonGitExternal)
				return
			}
		}
	}
	if safeGitSubcommands[sub] {
		return
	}
	if allowed, ok := gitListingSubcommands[sub]; ok {
		for _, a := range rest {
			if !allowed[a] {
				c.review(reasonGitWrite)
				return
			}
		}
		if sub == "stash" && len(rest) == 0 {
			// A bare `git stash` stashes the working tree.
			c.review(reasonGitWrite)
		}
		return
	}
	c.review(reasonGitWrite)
}

func (c *shellCheck) workspaceWrite(name string, args []string) {
	ops := operands(args)
	if len(ops) == 0 {
		c.review(reasonNotAllowlisted)
		return
	}
	if (name == "cp" || name == "mv") && hasAnyFlag(args, "-t", "--target-directory") {
		// The target is the value of an option there, not an operand.
		c.review(reasonUnsafeOption)
	}
	recursive := name == "rm" && hasRecursiveFlag(args)
	for _, op := range ops {
		p := absPath(op, c.cwd)
		outside := reasonOutsideWorkspace
		if name == "rm" || name == "rmdir" {
			outside = reasonDeleteOutside
			if isRoot(p, c.roots) {
				c.review(reasonDeleteWorkspace)
				continue
			}
		}
		v := classifyWrite(p, c.roots, outside)
		if recursive && v.Outcome == Allow && inGitDir(p) {
			v = Verdict{Outcome: Review, Reason: reasonGitInternals}
		}
		c.note(v)
	}
}

func (c *shellCheck) toolchain(name string, args []string) {
	subs, known := toolchainCommands[name]
	if !known {
		c.review(reasonNotAllowlisted)
		return
	}
	if name == "pytest" {
		if hasAnyFlag(args, pytestUnsafeFlags...) {
			c.review(reasonUnsafeOption)
		}
		return
	}
	if len(args) == 0 {
		c.review(reasonNotAllowlisted)
		return
	}
	sub := args[0]
	if name == "npm" || name == "pnpm" || name == "yarn" || name == "bun" {
		script := args[1:]
		if sub == "run" {
			if len(args) < 2 || !npmRunScripts[args[1]] {
				c.review(reasonNotAllowlisted)
				return
			}
			script = args[2:]
		} else if !subs[sub] {
			c.review(reasonNotAllowlisted)
			return
		}
		c.options(name, sub, script)
		return
	}
	if !subs[sub] {
		c.review(reasonNotAllowlisted)
		return
	}
	c.options(name, sub, args[1:])
}

// options reviews the arguments after a toolchain's subcommand that make it run other programs, build another project or write outside the workspace.
func (c *shellCheck) options(name, sub string, args []string) {
	switch name {
	case "npm", "pnpm", "yarn", "bun":
		// Options before "--" configure the package manager itself (--prefix, --script-shell, --node-options) rather than the script, and can point it at other code or programs.
		for _, a := range args {
			if a == "--" {
				break
			}
			if strings.HasPrefix(a, "-") {
				c.review(reasonUnsafeOption)
				return
			}
		}
	case "go":
		if sub == "env" && hasAnyFlag(args, "-w", "-u") {
			c.review(reasonUnsafeOption)
			return
		}
		for i, a := range args {
			if a == "--" || !strings.HasPrefix(a, "-") {
				continue
			}
			// The go command accepts every flag with one or two dashes.
			dashed, _, _ := strings.Cut(a, "=")
			flag := strings.TrimLeft(dashed, "-")
			if goUnsafeFlags[flag] || strings.Contains(a, "-extld") {
				c.review(reasonUnsafeOption)
				return
			}
			if goOutputFlags[flag] {
				if out, ok := flagValue(args, i, dashed); ok {
					c.note(classifyWrite(absPath(out, c.cwd), c.roots, reasonOutsideWriteBuild))
				}
			}
		}
	case "cargo":
		if hasAnyFlag(args, "--config", "-Z", "--target-dir", "--manifest-path", "--artifact-dir", "--out-dir") {
			c.review(reasonUnsafeOption)
		}
	}
}

// goUnsafeFlags run other programs, build another module or rewrite the build's inputs; goOutputFlags write a file, which must stay in the workspace. Names are without their leading dash.
var (
	goUnsafeFlags = map[string]bool{"exec": true, "toolexec": true, "vettool": true, "overlay": true, "C": true, "modfile": true, "pkgdir": true}
	goOutputFlags = map[string]bool{"o": true, "coverprofile": true, "cpuprofile": true, "memprofile": true, "blockprofile": true, "mutexprofile": true, "trace": true, "outputdir": true}
)

// pytestUnsafeFlags delete or write paths of the caller's choosing (--basetemp is emptied before the run), upload the session output (--pastebin), or load other code and configuration.
var pytestUnsafeFlags = []string{"--basetemp", "--pastebin", "--junitxml", "--junit-xml", "--resultlog", "--result-log", "--report-log", "--debug", "--confcutdir", "--rootdir", "--override-ini", "--config-file", "-p", "-c", "-o"}

// unsafeOption reports read-only tools invoked with an option that writes a file or runs a program.
func unsafeOption(name string, args []string) bool {
	switch name {
	case "find":
		return hasAnyFlag(args, "-exec", "-execdir", "-ok", "-okdir", "-delete", "-fprint", "-fprint0", "-fprintf", "-fls")
	case "fd":
		return hasAnyFlag(args, "-x", "--exec", "-X", "--exec-batch")
	case "rg":
		return hasAnyFlag(args, "--pre", "--hostname-bin")
	case "ag":
		return hasAnyFlag(args, "--pager")
	case "sort":
		return hasAnyFlag(args, "-o", "--output", "--compress-program")
	case "tree":
		return hasAnyFlag(args, "-o")
	case "date":
		return hasAnyFlag(args, "-s", "--set")
	case "yq":
		return hasAnyFlag(args, "-i", "--inplace")
	case "base64":
		return hasAnyFlag(args, "-o", "--output")
	case "uniq":
		// A second operand is the output file.
		return len(operands(args)) > 1
	}
	return false
}

// stripWrappers removes leading commands that only run the rest of the line (time, command, nice, timeout), so the wrapped command is what gets classified.
func stripWrappers(args []string) []string {
	for len(args) > 0 {
		switch args[0] {
		case "time", "command", "builtin":
			args = args[1:]
		case "nice":
			args = args[1:]
			if len(args) > 1 && args[0] == "-n" {
				args = args[2:]
			} else if len(args) > 0 && strings.HasPrefix(args[0], "-") {
				args = args[1:]
			}
		case "timeout":
			args = args[1:]
			for len(args) > 0 && strings.HasPrefix(args[0], "-") {
				args = args[1:]
			}
			if len(args) > 0 {
				args = args[1:]
			}
		default:
			return args
		}
	}
	return args
}

// wordValue returns a word's value when it is a plain literal: unquoted text without escapes, globs or brace expansion, or single- and double-quoted text without expansions.
func wordValue(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	if len(w.Parts) == 1 {
		switch p := w.Parts[0].(type) {
		case *syntax.Lit:
			if strings.ContainsAny(p.Value, `\*?[`) || hasBraceExpansion(p.Value) || (strings.HasPrefix(p.Value, "~") && !strings.HasPrefix(p.Value, "~/") && p.Value != "~") {
				return "", false
			}
			return p.Value, true
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false
			}
			return p.Value, true
		case *syntax.DblQuoted:
			if p.Dollar {
				return "", false
			}
			if len(p.Parts) == 0 {
				return "", true
			}
			if len(p.Parts) == 1 {
				lit, ok := p.Parts[0].(*syntax.Lit)
				if !ok || strings.IndexByte(lit.Value, '\\') >= 0 {
					return "", false
				}
				return lit.Value, true
			}
		}
	}
	var b strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(p.Value, `\*?[`) || hasBraceExpansion(p.Value) || (strings.HasPrefix(p.Value, "~") && !strings.HasPrefix(p.Value, "~/") && p.Value != "~") {
				return "", false
			}
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			if p.Dollar {
				return "", false
			}
			for _, inner := range p.Parts {
				lit, ok := inner.(*syntax.Lit)
				if !ok || strings.Contains(lit.Value, `\`) {
					return "", false
				}
				b.WriteString(lit.Value)
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

func hasBraceExpansion(s string) bool {
	open := strings.Index(s, "{")
	if open < 0 {
		return false
	}
	inner := s[open:]
	return strings.Contains(inner, "}") && (strings.Contains(inner, ",") || strings.Contains(inner, ".."))
}

func isFD(s string) bool {
	if s == "-" {
		return true
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// operands are the arguments that are not options; everything after "--" is an operand.
func operands(args []string) []string {
	var out []string
	for i, a := range args {
		if a == "--" {
			return append(out, args[i+1:]...)
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			out = append(out, a)
		}
	}
	return out
}

// fullOptions are options of git and pytest that are complete although a longer, unsafe one starts the same.
var fullOptions = map[string]bool{"--text": true, "--co": true}

// abbreviates reports whether arg is a shortened spelling of the long option opt, with or without a value. Git, Python's argparse and the GNU tools accept any that is unambiguous.
func abbreviates(arg, opt string) bool {
	typed, _, _ := strings.Cut(arg, "=")
	return len(typed) > 2 && strings.HasPrefix(typed, "--") && strings.HasPrefix(opt, typed) && !fullOptions[typed]
}

// hasAnyFlag reports whether args contain one of flags, alone, shortened or as --flag=value, or a short flag combined with others (-xo).
func hasAnyFlag(args []string, flags ...string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if len(a) == 0 || a[0] != '-' {
			continue
		}
		for _, f := range flags {
			if a == f || (len(a) > len(f) && a[len(f)] == '=' && strings.HasPrefix(a, f)) || abbreviates(a, f) {
				return true
			}
			if len(f) == 2 && f[0] == '-' && f[1] != '-' && len(a) > 2 && a[1] != '-' && strings.IndexByte(a[1:], f[1]) >= 0 {
				return true
			}
		}
	}
	return false
}

func hasRecursiveFlag(args []string) bool {
	return hasAnyFlag(args, "-r", "-R", "--recursive")
}

// flagValue returns the value of flag at args[i], given as "-o value" or "-o=value".
func flagValue(args []string, i int, flag string) (string, bool) {
	a := args[i]
	if a == flag && i+1 < len(args) {
		return args[i+1], true
	}
	if v, ok := strings.CutPrefix(a, flag+"="); ok {
		return v, true
	}
	return "", false
}

// cd follows a change of directory inside the workspace, so later relative paths resolve where the shell really is; leaving the workspace, or changing directory where the change cannot be followed, needs review.
func (c *shellCheck) cd(args []string) {
	ops := operands(args)
	if len(ops) != 1 || c.nested > 0 || ops[0] == "-" {
		c.review(reasonOutsideWorkspace)
		return
	}
	p := absPath(ops[0], c.cwd)
	// A cd that could fail would leave later commands in the old directory, so only an existing directory is followed.
	realP := resolvePath(p)
	if info, err := os.Stat(p); err != nil || !info.IsDir() || !c.readsOnly && !insideResolvedRoots(realP, c.roots) {
		c.review(reasonOutsideWorkspace)
		return
	}
	c.cwd = p
	c.cwdResolved = realP
}
