//go:build !js

package session

import (
	"path"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

const (
	// maxActivityCommand bounds the script that is parsed to name an activity; a longer one is just a command.
	maxActivityCommand = 32 << 10
	// maxActivityNesting bounds scripts inside scripts, as in bash -c.
	maxActivityNesting = 3
)

// callActivity is what a tool call does, "" when it is nothing an activity names.
func callActivity(tool string, d *protocol.ToolCallDetail) protocol.ActivityKind {
	if strings.HasSuffix(tool, "wait_for_session") || strings.HasSuffix(tool, "acquire_lock") {
		return protocol.ActivityWaiting
	}
	if d == nil {
		return ""
	}
	switch d.Type {
	case protocol.ToolDetailShell:
		return commandActivity(d.Command)
	case protocol.ToolDetailEdit, protocol.ToolDetailWrite:
		return protocol.ActivityWriting
	case protocol.ToolDetailRead, protocol.ToolDetailSearch, protocol.ToolDetailFetch:
		return protocol.ActivityReading
	case protocol.ToolDetailSubAgent:
		return protocol.ActivityWaiting
	}
	return ""
}

func isSimpleShellReserved(w string) bool {
	switch w {
	case "if", "then", "else", "elif", "fi", "for", "while", "until", "do", "done",
		"case", "esac", "select", "in", "function", "coproc", "{", "}", "[[", "]]", "!":
		return true
	}
	return false
}

// splitSimpleShellArgs splits a plain single-command shell line into words without allocating
// when it contains no shell syntax metacharacters, quotes, redirects, or leading assignments.
func splitSimpleShellArgs(script string, buf *[16]string) ([]string, bool) {
	n := 0
	i := 0
	for i < len(script) {
		for i < len(script) && (script[i] == ' ' || script[i] == '\t') {
			i++
		}
		if i >= len(script) {
			break
		}
		if n >= len(buf) {
			return nil, false
		}
		start := i
		hasEq := false
		for i < len(script) {
			c := script[i]
			if c == ' ' || c == '\t' {
				break
			}
			switch c {
			case '|', '&', ';', '<', '>', '(', ')', '$', '`', '\\', '"', '\'', '\n', '\r', '#', '~', '{', '}', '!':
				return nil, false
			case '=':
				hasEq = true
			}
			i++
		}
		w := script[start:i]
		if n == 0 && (hasEq || isSimpleShellReserved(w)) {
			return nil, false
		}
		buf[n] = w
		n++
	}
	return buf[:n], true
}

// commandActivity is what a shell script does: the most telling of its commands, ActivityCommand when none says more.
func commandActivity(script string) protocol.ActivityKind {
	if kind := scriptActivity(script, 0); kind != "" {
		return kind
	}
	return protocol.ActivityCommand
}

// scriptActivity is commandActivity with "" for a script that only does what surrounds real work, such as cd and echo.
func scriptActivity(script string, depth int) protocol.ActivityKind {
	if len(script) > maxActivityCommand || depth > maxActivityNesting {
		return protocol.ActivityCommand
	}
	var fastBuf [16]string
	if args, ok := splitSimpleShellArgs(script, &fastBuf); ok {
		if len(args) == 0 {
			return ""
		}
		return argvActivity(args, depth)
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		return protocol.ActivityCommand
	}
	var kind protocol.ActivityKind
	syntax.Walk(f, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.Stmt:
			if writesHeredoc(n) {
				kind = protocol.MoreTelling(kind, protocol.ActivityWriting)
			}
		case *syntax.CallExpr:
			var argBuf [16]string
			var args []string
			if len(n.Args) <= len(argBuf) {
				args = argBuf[:len(n.Args)]
			} else {
				args = make([]string, len(n.Args))
			}
			for i, w := range n.Args {
				args[i] = literalWord(w)
			}
			kind = protocol.MoreTelling(kind, argvActivity(args, depth))
		}
		return true
	})
	return kind
}

// writesHeredoc reports a statement that writes a here-document to a file, as in cat > main.go <<EOF.
func writesHeredoc(s *syntax.Stmt) bool {
	doc, file := false, false
	for _, r := range s.Redirs {
		switch r.Op {
		case syntax.Hdoc, syntax.DashHdoc:
			doc = true
		case syntax.RdrOut, syntax.AppOut, syntax.RdrClob:
			file = !strings.HasPrefix(literalWord(r.Word), "/dev/")
		}
	}
	return doc && file
}

// literalWord is the text of a word, without the parts only the shell knows, such as variables.
func literalWord(w *syntax.Word) string {
	if w == nil || len(w.Parts) == 0 {
		return ""
	}
	if len(w.Parts) == 1 {
		switch p := w.Parts[0].(type) {
		case *syntax.Lit:
			return p.Value
		case *syntax.SglQuoted:
			return p.Value
		}
	}
	var b strings.Builder
	var add func(parts []syntax.WordPart)
	add = func(parts []syntax.WordPart) {
		for _, p := range parts {
			switch p := p.(type) {
			case *syntax.Lit:
				b.WriteString(p.Value)
			case *syntax.SglQuoted:
				b.WriteString(p.Value)
			case *syntax.DblQuoted:
				add(p.Parts)
			}
		}
	}
	add(w.Parts)
	return b.String()
}

func set(names string) map[string]bool {
	out := map[string]bool{}
	for _, n := range strings.Fields(names) {
		out[n] = true
	}
	return out
}

var (
	// quietCommands surround the work of a script and say nothing about it.
	quietCommands = set("cd pushd popd echo printf true false : export set unset source . test [ exit wait mkdir")
	readCommands  = set("ls cat head tail wc stat file which tree du df pwd grep egrep fgrep rg ag find fd diff sort uniq cut jq yq nl sed awk less")
	testCommands  = set("pytest py.test jest vitest mocha ava rspec phpunit ctest gotestsum tox nox bats karma cypress playwright cargo-nextest")
	buildCommands = set("tsc gcc g++ cc c++ clang clang++ rustc javac kotlinc swiftc cmake ninja webpack rollup esbuild msbuild wasm-pack")

	// wrapperCommands only run the command that follows their options.
	wrapperCommands = set("time command builtin exec nice nohup env sudo timeout gtimeout caffeinate stdbuf xvfb-run npx bunx uvx rbuild ubuild xcrun")
	shellCommands   = set("bash sh zsh dash")

	readGitCommands = set("status log diff show blame grep ls-files rev-parse branch describe shortlog")

	// runnerCommands run named targets, so a target's name says what they do.
	runnerCommands = set("make gmake just task rake gradle gradlew mvn mvnw ant xcodebuild meson nx turbo")
	// scriptRunners run a package's scripts by name, or tools with the subcommands in execCommands.
	scriptRunners = set("npm pnpm yarn bun")
	execCommands  = set("exec dlx x")

	// valueOptions take the next word as their value, which is not a subcommand.
	valueOptions = set("-C --dir --cwd --filter -F --prefix --manifest-path --config --project-dir --package-path")
)

// toolSubcommands are the subcommands of tools that both build and test.
var toolSubcommands = map[string]map[string]protocol.ActivityKind{
	"go":      {"test": protocol.ActivityTesting, "build": protocol.ActivityBuilding, "install": protocol.ActivityBuilding, "vet": protocol.ActivityBuilding},
	"cargo":   {"test": protocol.ActivityTesting, "nextest": protocol.ActivityTesting, "t": protocol.ActivityTesting, "build": protocol.ActivityBuilding, "b": protocol.ActivityBuilding, "check": protocol.ActivityBuilding, "clippy": protocol.ActivityBuilding, "install": protocol.ActivityBuilding},
	"swift":   {"test": protocol.ActivityTesting, "build": protocol.ActivityBuilding},
	"dotnet":  {"test": protocol.ActivityTesting, "build": protocol.ActivityBuilding, "publish": protocol.ActivityBuilding},
	"mix":     {"test": protocol.ActivityTesting, "compile": protocol.ActivityBuilding},
	"zig":     {"test": protocol.ActivityTesting, "build": protocol.ActivityBuilding},
	"bazel":   {"test": protocol.ActivityTesting, "build": protocol.ActivityBuilding},
	"flutter": {"test": protocol.ActivityTesting, "build": protocol.ActivityBuilding},
	"deno":    {"test": protocol.ActivityTesting, "compile": protocol.ActivityBuilding},
	"nsgo":    {"test": protocol.ActivityTesting, "build": protocol.ActivityBuilding, "check": protocol.ActivityBuilding},
	"vp":      {"test": protocol.ActivityTesting, "build": protocol.ActivityBuilding},
	"vite":    {"build": protocol.ActivityBuilding},
	"next":    {"build": protocol.ActivityBuilding},
	"docker":  {"build": protocol.ActivityBuilding, "buildx": protocol.ActivityBuilding},
}

// inlineScript is the script a shell gets as an argument, as in bash -lc.
func inlineScript(args []string) (string, bool) {
	i := slices.IndexFunc(args, func(a string) bool {
		return strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.HasSuffix(a, "c")
	})
	if i < 0 || i+1 >= len(args) {
		return "", false
	}
	return args[i+1], true
}

// outsideCommands ask a service, another machine or the system's processes, whose answer can change while the agent does nothing.
var outsideCommands = set("gh glab hub curl wget http https xh nc ping dig ssh aws gcloud az kubectl helm argocd docker podman ps pgrep lsof jobs systemctl launchctl journalctl")

// asksOutside reports a script with a command from outsideCommands.
func asksOutside(script string, depth int) bool {
	if len(script) > maxActivityCommand || depth > maxActivityNesting {
		return false
	}
	var fastBuf [16]string
	if args, ok := splitSimpleShellArgs(script, &fastBuf); ok {
		args = unwrapCommand(args)
		if len(args) == 0 {
			return false
		}
		name := path.Base(args[0])
		if outsideCommands[name] {
			return true
		}
		if inner, ok := inlineScript(args[1:]); ok && shellCommands[name] {
			return asksOutside(inner, depth+1)
		}
		return false
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		return false
	}
	found := false
	syntax.Walk(f, func(n syntax.Node) bool {
		call, ok := n.(*syntax.CallExpr)
		if !ok || found {
			return !found
		}
		var argBuf [16]string
		var args []string
		if len(call.Args) <= len(argBuf) {
			args = argBuf[:len(call.Args)]
		} else {
			args = make([]string, len(call.Args))
		}
		for i, w := range call.Args {
			args[i] = literalWord(w)
		}
		if args = unwrapCommand(args); len(args) == 0 {
			return true
		}
		name := path.Base(args[0])
		found = outsideCommands[name]
		if inner, ok := inlineScript(args[1:]); ok && shellCommands[name] {
			found = asksOutside(inner, depth+1)
		}
		return !found
	})
	return found
}

// argvActivity is what one command does, "" when it says nothing about the script it is in.
func argvActivity(args []string, depth int) protocol.ActivityKind {
	args = unwrapCommand(args)
	if len(args) == 0 {
		return ""
	}
	name := strings.TrimSuffix(path.Base(strings.ReplaceAll(args[0], `\`, "/")), ".exe")
	args = args[1:]
	first, rest := firstOperand(args)
	switch {
	case quietCommands[name]:
		return ""
	case name == "sleep", name == "tail" && (slices.Contains(args, "-f") || slices.Contains(args, "-F")):
		return protocol.ActivityWaiting
	case shellCommands[name]:
		if script, ok := inlineScript(args); ok {
			return scriptActivity(script, depth+1)
		}
	case name == "apply_patch", name == "patch", name == "git" && first == "apply", (name == "sed" || name == "perl") && editsInPlace(args):
		return protocol.ActivityWriting
	case name == "git" && readGitCommands[first], readCommands[name]:
		return protocol.ActivityReading
	case testCommands[name]:
		return protocol.ActivityTesting
	case buildCommands[name]:
		return protocol.ActivityBuilding
	case name == "go" && first == "tool" && len(rest) > 0:
		return argvActivity(rest, depth)
	case name == "gh" && slices.Contains(args, "--watch"), name == "gh" && first == "run" && slices.Contains(rest, "watch"):
		return protocol.ActivityWaiting
	case strings.HasPrefix(name, "python"):
		if i := slices.Index(args, "-m"); i >= 0 && i+1 < len(args) && (testCommands[args[i+1]] || args[i+1] == "unittest") {
			return protocol.ActivityTesting
		}
	case name == "node" && slices.Contains(args, "--test"):
		return protocol.ActivityTesting
	case (name == "uv" || name == "poetry" || name == "bundle") && (first == "run" || first == "exec"), scriptRunners[name] && execCommands[first]:
		return argvActivity(rest, depth)
	case scriptRunners[name]:
		if first == "run" || first == "run-script" {
			first, _ = firstOperand(rest)
		} else if first == "t" {
			return protocol.ActivityTesting
		}
		if kind := targetActivity(first); kind != "" {
			return kind
		}
	case runnerCommands[name]:
		var kind protocol.ActivityKind
		targets := false
		for _, a := range args {
			if a == "" || strings.HasPrefix(a, "-") || strings.Contains(a, "=") {
				continue
			}
			targets = true
			kind = protocol.MoreTelling(kind, targetActivity(a))
		}
		if !targets {
			return protocol.ActivityBuilding
		}
		if kind != "" {
			return kind
		}
	default:
		if kind := toolSubcommands[name][first]; kind != "" {
			return kind
		}
	}
	return protocol.ActivityCommand
}

// unwrapCommand drops the commands and options in front of the one that does the work, such as timeout 60 or mise exec go@1.27 --.
func unwrapCommand(args []string) []string {
	for len(args) > 0 {
		name := path.Base(args[0])
		if name == "mise" {
			i := slices.Index(args, "--")
			if i < 0 {
				return args
			}
			args = args[i+1:]
			continue
		}
		if !wrapperCommands[name] {
			return args
		}
		args = args[1:]
		for len(args) > 0 {
			a := args[0]
			// A bare number is the value of an option or the time of timeout.
			if !strings.HasPrefix(a, "-") && !isDuration(a) && !(name == "env" && strings.Contains(a, "=")) {
				break
			}
			args = args[1:]
		}
	}
	return args
}

func isDuration(s string) bool {
	return s != "" && s[0] >= '0' && s[0] <= '9' && strings.Trim(s, "0123456789.smhd") == ""
}

// firstOperand returns the first word that is neither an option nor an option's value, and the words after it.
func firstOperand(args []string) (string, []string) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case valueOptions[a]:
			i++
		case strings.HasPrefix(a, "-"), strings.HasPrefix(a, "+"):
		default:
			return a, args[i+1:]
		}
	}
	return "", nil
}

// targetActivity reads the name of a make target, a Gradle task or a package script, such as test:unit or assembleDebug.
func targetActivity(target string) protocol.ActivityKind {
	low := strings.ToLower(target)
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(low, w) })
	}
	switch {
	case has("test", "e2e"), low == "spec":
		return protocol.ActivityTesting
	case has("build", "compile", "assemble", "bundle", "typecheck"), low == "package", low == "all":
		return protocol.ActivityBuilding
	}
	return ""
}

// editsInPlace reports the option of sed and perl that writes the result back to the file.
func editsInPlace(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		return strings.HasPrefix(a, "--in-place") || strings.HasPrefix(a, "-i") || a == "-pi" || strings.HasPrefix(a, "-pi.")
	})
}
