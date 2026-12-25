//go:build !js

package agent

import (
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

// maxDoingShell bounds the scripts that are parsed; a longer one is just a command.
const maxDoingShell = 64 << 10

// doingRank orders what the commands of one script do: the script does the highest. A command missing here, such as cd or echo, says nothing about it.
var doingRank = map[protocol.AgentDoingKind]int{protocol.DoingReading: 1, protocol.DoingCommand: 2, protocol.DoingCoding: 3, protocol.DoingCompiling: 4, protocol.DoingTesting: 5}

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for w := range strings.FieldsSeq(words) {
		set[w] = true
	}
	return set
}

var (
	neutralCommands = wordSet("cd pushd popd echo printf true false : set export unset source . test [ pwd tee wait")
	readCommands    = wordSet("cat head tail less more bat ls find fd tree grep egrep fgrep rg ag ack wc stat file jq yq awk sed sort uniq cut diff cmp nl which du df")
	readGitCommands = wordSet("status log diff show blame grep ls-files ls-tree rev-parse rev-list")
	testCommands    = wordSet("pytest py.test jest vitest mocha ava rspec phpunit ctest tox nox gotestsum ginkgo karma bats unittest cargo-nextest")
	buildCommands   = wordSet("gcc g++ cc c++ clang clang++ emcc rustc javac kotlinc swiftc tsc vue-tsc cmake ninja webpack rollup esbuild tsup msbuild")
	shells          = wordSet("bash sh zsh dash ash ksh powershell pwsh")
	// wrappers run the command that follows their options.
	wrappers = wordSet("env sudo doas time command builtin exec nice nohup timeout stdbuf xvfb-run xargs npx bunx pnpx uvx")
	// runners run the command that follows this subcommand.
	runners = map[string]map[string]bool{"npm": wordSet("exec x"), "pnpm": wordSet("exec dlx"), "yarn": wordSet("exec dlx"), "bun": wordSet("x"), "uv": wordSet("run"), "poetry": wordSet("run"), "pipenv": wordSet("run"), "bundle": wordSet("exec")}
	// scriptTools take the names of tasks the project chose; buildsAlone are those that build when given none.
	scriptTools = wordSet("make gmake just task rake gradle gradlew mvn mvnw sbt ant nx turbo vite next nuxt astro vp nsgo tauri composer")
	buildsAlone = wordSet("make gmake mvn mvnw xcodebuild")
	jvmTools    = wordSet("gradle gradlew mvn mvnw sbt")
	// wrapperValues and valueOptions are the options of wrappers and of the other programs that take the next word as their value.
	wrapperValues = wordSet("-n -u -s -k -I -P --signal")
	valueOptions  = wordSet("-C -f --filter --prefix --cwd --directory --workspace --package --manifest-path")
)

// toolchains map the subcommands of a program to what they do.
var toolchains = map[string]struct{ test, build map[string]bool }{
	"go":         {wordSet("test"), wordSet("build install vet")},
	"cargo":      {wordSet("test t nextest"), wordSet("build b check c clippy rustc install")},
	"dotnet":     {wordSet("test"), wordSet("build publish pack msbuild")},
	"swift":      {wordSet("test"), wordSet("build")},
	"zig":        {wordSet("test"), wordSet("build build-exe build-lib")},
	"bazel":      {wordSet("test coverage"), wordSet("build")},
	"mix":        {wordSet("test"), wordSet("compile")},
	"flutter":    {wordSet("test"), wordSet("build")},
	"dart":       {wordSet("test"), wordSet("compile")},
	"deno":       {wordSet("test"), wordSet("compile check")},
	"meson":      {wordSet("test"), wordSet("compile")},
	"rails":      {wordSet("test"), nil},
	"playwright": {wordSet("test"), nil},
	"cypress":    {wordSet("run"), nil},
	"docker":     {nil, wordSet("build")},
}

// shellReader finds what the commands of a script do.
type shellReader struct {
	src    string
	depth  int
	kind   protocol.AgentDoingKind
	detail string
}

// doingOfShell says what a shell command does and which part of it does that: "cd app && go test ./..." is testing, with "go test ./..." as the detail.
func doingOfShell(command string) (protocol.AgentDoingKind, string) {
	r := &shellReader{}
	r.read(command)
	if r.kind == "" {
		return protocol.DoingCommand, protocol.PreviewText(command)
	}
	return r.kind, protocol.PreviewText(r.detail)
}

func (r *shellReader) note(kind protocol.AgentDoingKind, detail string) {
	if doingRank[kind] > doingRank[r.kind] {
		r.kind, r.detail = kind, detail
	}
}

func (r *shellReader) read(script string) {
	if len(script) > maxDoingShell || r.depth > 3 {
		return
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		return
	}
	outer := r.src
	r.src = script
	r.depth++
	syntax.Walk(f, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst, *syntax.FuncDecl:
			// What a command is made of is not what the script is about.
			return false
		case *syntax.Stmt:
			if call, ok := n.Cmd.(*syntax.CallExpr); ok {
				r.call(call, n.Redirs)
			}
		}
		return true
	})
	r.depth--
	r.src = outer
}

// word is the value of w, or its source where it holds an expansion.
func (r *shellReader) word(w *syntax.Word) string {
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
			default:
				b.WriteString(r.src[p.Pos().Offset():p.End().Offset()])
			}
		}
	}
	add(w.Parts)
	return b.String()
}

func (r *shellReader) call(call *syntax.CallExpr, redirs []*syntax.Redirect) {
	args := make([]string, len(call.Args))
	for i, w := range call.Args {
		args[i] = r.word(w)
	}
	args = unwrapCommand(args)
	if len(args) == 0 {
		return
	}
	name := programName(args[0])
	if shells[name] {
		for i, a := range args[1:] {
			if a = strings.ToLower(a); i+2 < len(args) && strings.HasPrefix(a, "-") && (strings.HasSuffix(a, "c") || a == "-command") {
				r.read(args[i+2])
				return
			}
		}
	}
	if file := r.writtenFile(name, args, redirs); file != "" {
		r.note(protocol.DoingCoding, fileNames(file))
		return
	}
	if !neutralCommands[name] {
		r.note(doingOfCommand(name, args[1:]), strings.Join(args, " "))
	}
}

// writtenFile is the file a command writes text into that stands in the script itself, as in "cat > main.go <<EOF". The log another command's output goes to does not count.
func (r *shellReader) writtenFile(name string, args []string, redirs []*syntax.Redirect) string {
	file, text := "", name == "echo" || name == "printf"
	for _, rd := range redirs {
		switch rd.Op {
		case syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
			text = true
		case syntax.RdrOut, syntax.AppOut, syntax.RdrClob:
			// "2> file" keeps errors, and "> /dev/null" keeps nothing.
			if target := r.word(rd.Word); rd.N == nil && !strings.HasPrefix(target, "/dev/") {
				file = target
			}
		}
	}
	if name == "tee" {
		if rest := operands(args[1:]); len(rest) > 0 {
			file = rest[0]
		}
	}
	if !text || !(name == "cat" || name == "tee" || name == "echo" || name == "printf") {
		return ""
	}
	return file
}

func programName(s string) string {
	s = strings.ToLower(path.Base(strings.ReplaceAll(s, `\`, "/")))
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		s = strings.TrimSuffix(s, ext)
	}
	return s
}

// operands are the words of args that are neither options nor their values, such as the 8 of "make -j 8".
func operands(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case valueOptions[a]:
			i++
		case strings.HasPrefix(a, "-"), strings.HasPrefix(a, "+"), strings.Trim(a, "0123456789") == "":
		default:
			out = append(out, a)
		}
	}
	return out
}

// unwrapCommand drops what only starts the command that matters: "env A=1 timeout 60 npx jest" is jest.
func unwrapCommand(args []string) []string {
	for len(args) > 0 {
		name := programName(args[0])
		rest := args[1:]
		switch {
		case wrappers[name]:
			for len(rest) > 0 && (strings.HasPrefix(rest[0], "-") || name == "env" && strings.Contains(rest[0], "=")) {
				if wrapperValues[rest[0]] && len(rest) > 1 {
					rest = rest[1:]
				}
				rest = rest[1:]
			}
			if name == "timeout" && len(rest) > 0 {
				rest = rest[1:]
			}
		case strings.HasPrefix(name, "python") && len(rest) > 1 && rest[0] == "-m":
			rest = rest[1:]
		case len(rest) > 1 && runners[name][rest[0]]:
			rest = rest[1:]
			for len(rest) > 1 && strings.HasPrefix(rest[0], "-") {
				rest = rest[1:]
			}
		default:
			return args
		}
		args = rest
	}
	return args
}

// doingOfCommand says what program name does with args.
func doingOfCommand(name string, args []string) protocol.AgentDoingKind {
	ops := operands(args)
	first := ""
	if len(ops) > 0 {
		first = ops[0]
	}
	hasOption := func(prefixes ...string) bool {
		return slices.ContainsFunc(args, func(a string) bool {
			return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(a, p) })
		})
	}
	if t, ok := toolchains[name]; ok {
		switch {
		case t.test[first], name == "zig" && slices.Contains(ops, "test"):
			return protocol.DoingTesting
		case t.build[first]:
			return protocol.DoingCompiling
		}
		return protocol.DoingCommand
	}
	switch {
	case testCommands[name], name == "node" && slices.Contains(args, "--test"):
		return protocol.DoingTesting
	case buildCommands[name]:
		return protocol.DoingCompiling
	case name == "apply_patch", name == "patch", name == "git" && first == "apply", name == "sed" && hasOption("-i", "--in-place"), name == "perl" && hasOption("-i", "-pi"):
		return protocol.DoingCoding
	case readCommands[name], name == "git" && readGitCommands[first]:
		return protocol.DoingReading
	case name == "git":
		return protocol.DoingCommand
	case name == "npm", name == "pnpm", name == "yarn", name == "bun":
		switch {
		case first == "t":
			return protocol.DoingTesting
		case (first == "run" || first == "run-script") && len(ops) > 1:
			return doingOfTask(ops[1], false)
		}
		return doingOfTask(first, false)
	case name == "xcodebuild":
		switch {
		case slices.Contains(ops, "test"):
			return protocol.DoingTesting
		case slices.Contains(ops, "clean") && !slices.Contains(ops, "build"):
			return protocol.DoingCommand
		}
		return protocol.DoingCompiling
	case scriptTools[name]:
		kind := protocol.DoingCommand
		if len(ops) == 0 && buildsAlone[name] {
			kind = protocol.DoingCompiling
		}
		for _, op := range ops {
			if k := doingOfTask(op, jvmTools[name]); doingRank[k] > doingRank[kind] {
				kind = k
			}
		}
		return kind
	case name == "node", name == "ruby", name == "php", strings.HasPrefix(name, "python"), shells[name]:
		if path.Base(first) == "manage.py" && len(ops) > 1 {
			return doingOfTask(ops[1], false)
		}
		return doingOfTask(path.Base(first), false)
	}
	return doingOfTask(name, false)
}

// doingOfTask reads what a task or script does from its name, such as test:unit, build-web, run_tests.sh or connectedAndroidTest. A JVM build tool has more names for building and testing.
func doingOfTask(name string, jvm bool) protocol.AgentDoingKind {
	var words []string
	start := 0
	runes := []rune(name)
	for i, c := range runes {
		switch {
		case !unicode.IsLetter(c) && !unicode.IsDigit(c):
			words = append(words, string(runes[start:i]))
			start = i + 1
		case i > start && unicode.IsUpper(c) && unicode.IsLower(runes[i-1]):
			words = append(words, string(runes[start:i]))
			start = i
		}
	}
	words = append(words, string(runes[start:]))
	kind := protocol.DoingCommand
	for _, w := range words {
		switch w = strings.ToLower(w); {
		case w == "test", w == "tests", w == "spec", w == "e2e", jvm && (w == "verify" || w == "check"):
			return protocol.DoingTesting
		case w == "build", w == "compile", w == "typecheck", w == "tsc", jvm && (w == "assemble" || w == "package" || w == "install" || w == "classes"):
			kind = protocol.DoingCompiling
		}
	}
	return kind
}
