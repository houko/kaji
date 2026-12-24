//go:build !js && !ios && !android

package errtrack

import (
	"errors"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/getsentry/sentry-go"
)

// maxFrames bounds a report's stack.
const maxFrames = 60

var (
	// goFile is the line of a Go stack that says where the function named on the line before is.
	goFile = regexp.MustCompile(`^\t(.+):(\d+)(?: \+0x[0-9a-f]+)?$`)
	// objcFrame is a line of an Objective-C exception's callStackSymbols: its number, the binary, the address and the symbol.
	objcFrame = regexp.MustCompile(`^(\d+) +(\S.*?) +0x[0-9a-f]+ (.+) \+ \d+$`)
	objcName  = regexp.MustCompile(`^NS[A-Za-z]+Exception$`)
	sehCode   = regexp.MustCompile(`^Unhandled exception (0x[0-9A-F]{8}) at `)
)

// problems are what the Go runtime calls the errors it finds itself. A report names a crash with one of these and never with the trace's own words, as an app's panic may start like the runtime's.
var problems = []string{
	"invalid memory address or nil pointer dereference",
	"slice bounds out of range",
	"index out of range",
	"integer divide by zero",
	"makeslice: len out of range",
	"makeslice: cap out of range",
	"assignment to entry in nil map",
	"interface conversion",
	"hash of unhashable type",
	"comparing uncomparable type",
	"send on closed channel",
	"close of closed channel",
	"close of nil channel",
	"negative WaitGroup counter",
	"concurrent map writes",
	"concurrent map read and map write",
	"concurrent map iteration and map write",
	"unlock of unlocked mutex",
	"Unlock of unlocked RWMutex",
	"all goroutines are asleep - deadlock!",
	"stack overflow",
	"out of memory",
	"cannot allocate memory",
	"unexpected signal during runtime execution",
}

// parseCrash is what a report says of the trace NSGo kept of a crash of kind (core.CrashReport), and false for a trace it cannot read.
func parseCrash(kind, trace string) (sentry.Exception, bool) {
	lines := strings.Split(strings.ReplaceAll(trace, "\r\n", "\n"), "\n")
	switch kind {
	case "go":
		return parseGo(lines)
	case "objective-c":
		return parseObjC(lines), true
	case "seh":
		if m := sehCode.FindStringSubmatch(lines[0]); m != nil {
			return sentry.Exception{Type: "unhandled exception", Value: m[1]}, true
		}
	}
	return sentry.Exception{}, false
}

func parseGo(lines []string) (sentry.Exception, bool) {
	// The runtime indents every further line of a panic's value, so only its own lines start like this.
	start := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "goroutine ") })
	if start < 0 {
		return sentry.Exception{}, false
	}
	e := sentry.Exception{Type: "crash"}
	for _, line := range lines[:start] {
		kind, said, ok := strings.Cut(line, ": ")
		if ok && (kind == "panic" || kind == "fatal error") {
			e.Type = kind
			if i := slices.IndexFunc(problems, func(p string) bool { return strings.Contains(said, p) }); i >= 0 {
				e.Value = problems[i]
			}
			break
		}
		if strings.HasPrefix(line, "SIG") {
			e.Type = "signal"
			break
		}
	}
	var frames []sentry.Frame
	for i := start + 1; i+1 < len(lines) && len(frames) < maxFrames && lines[i] != ""; i++ {
		if m := goFile.FindStringSubmatch(lines[i+1]); m != nil {
			frames = append(frames, goFrame(lines[i], m[1], m[2]))
			i++
		}
	}
	e.Stacktrace = stacktrace(frames)
	return e, true
}

// goFrame is the frame of a line such as github.com/a/b.(*T).run(0x1400), without its arguments, and of its file, without its folder.
func goFrame(call, file, line string) sentry.Frame {
	name, _, _ := strings.Cut(strings.TrimPrefix(call, "created by "), " in goroutine ")
	if i := strings.LastIndexByte(name, '('); i > 0 && strings.HasSuffix(name, ")") {
		name = name[:i]
	}
	// The package ends at the first dot after the last slash; a generic function's type arguments may hold both.
	pkg, _, _ := strings.Cut(name, "[")
	module, slash := "", strings.LastIndexByte(pkg, '/')+1
	if dot := strings.IndexByte(pkg[slash:], '.'); dot >= 0 {
		module, name = name[:slash+dot], name[slash+dot+1:]
	}
	n, _ := strconv.Atoi(line)
	return sentry.Frame{
		Function: name,
		Module:   module,
		Filename: path.Base(strings.ReplaceAll(file, `\`, "/")),
		Lineno:   n,
		InApp:    module == "main" || strings.HasPrefix(module, "github.com/yldm-ai/kaji/"),
	}
}

// parseObjC reads "name: reason" and the stack after it. The reason may span lines and quote anything, so the stack is read from its end, back to its frame 0.
func parseObjC(lines []string) sentry.Exception {
	e := sentry.Exception{Type: "NSException"}
	if name, _, _ := strings.Cut(lines[0], ":"); objcName.MatchString(name) {
		e.Type = name
	}
	lines = lines[1:]
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	var frames []sentry.Frame
	for _, line := range slices.Backward(lines) {
		m := objcFrame.FindStringSubmatch(line)
		if m == nil {
			break
		}
		frames = append(frames, sentry.Frame{Function: m[3], Module: m[2]})
		if m[1] == "0" {
			break
		}
	}
	slices.Reverse(frames)
	e.Stacktrace = stacktrace(frames[:min(len(frames), maxFrames)])
	return e
}

// stacktrace is the stack of frames, given the innermost first, as Sentry takes them: the outermost first.
func stacktrace(frames []sentry.Frame) *sentry.Stacktrace {
	if len(frames) == 0 {
		return nil
	}
	slices.Reverse(frames)
	return &sentry.Stacktrace{Frames: frames}
}

// errorTypes are the Go types of err and of what it wraps, with a system call's error number, and none of their text.
func errorTypes(err error) string {
	var types []string
	for ; err != nil && len(types) < 10; err = errors.Unwrap(err) {
		name := reflect.TypeOf(err).String()
		if errno, ok := err.(syscall.Errno); ok {
			name += "(" + strconv.Itoa(int(errno)) + ")"
		}
		types = append(types, name)
	}
	return strings.Join(types, ": ")
}
