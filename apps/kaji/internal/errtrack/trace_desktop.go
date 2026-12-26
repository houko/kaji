//go:build !js && !ios && !android

package errtrack

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/getsentry/sentry-go"
)

// maxFrames bounds a report's stack.
const maxFrames = 60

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

func nextTraceLine(s string) (line, rest string, ok bool) {
	if s == "" {
		return "", "", false
	}
	nl := strings.IndexByte(s, '\n')
	if nl < 0 {
		return strings.TrimSuffix(s, "\r"), "", true
	}
	line = s[:nl]
	if len(line) > 0 && line[len(line)-1] == '\r' {
		line = line[:len(line)-1]
	}
	return line, s[nl+1:], true
}

// parseCrash is what a report says of the trace NSGo kept of a crash of kind (core.CrashReport), and false for a trace it cannot read.
func parseCrash(kind, trace string) (sentry.Exception, bool) {
	switch kind {
	case "go":
		return parseGo(trace)
	case "objective-c":
		return parseObjC(trace), true
	case "seh":
		first, _, _ := nextTraceLine(trace)
		if code, ok := matchSEHCode(first); ok {
			return sentry.Exception{Type: "unhandled exception", Value: code}, true
		}
	}
	return sentry.Exception{}, false
}

// matchSEHCode matches `^Unhandled exception (0x[0-9A-F]{8}) at `.
func matchSEHCode(line string) (string, bool) {
	const prefix = "Unhandled exception 0x"
	const suffix = " at "
	if !strings.HasPrefix(line, prefix) || len(line) < len(prefix)+8+len(suffix) {
		return "", false
	}
	hexPart := line[len(prefix) : len(prefix)+8]
	for i := 0; i < 8; i++ {
		c := hexPart[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'F')) {
			return "", false
		}
	}
	if !strings.HasPrefix(line[len(prefix)+8:], suffix) {
		return "", false
	}
	return line[len("Unhandled exception ") : len(prefix)+8], true
}

// matchGoFile matches `^\t(.+):(\d+)(?: \+0x[0-9a-f]+)?$`.
func matchGoFile(line string) (file, lineNo string, ok bool) {
	if len(line) < 4 || line[0] != '\t' {
		return "", "", false
	}
	s := line[1:]
	if plus := strings.LastIndexByte(s, '+'); plus > 1 && s[plus-1] == ' ' && plus+3 <= len(s) && s[plus+1] == '0' && s[plus+2] == 'x' {
		hexPart := s[plus+3:]
		if len(hexPart) > 0 {
			allHex := true
			for i := 0; i < len(hexPart); i++ {
				c := hexPart[i]
				if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
					allHex = false
					break
				}
			}
			if allHex {
				s = s[:plus-1]
			}
		}
	}
	colon := strings.LastIndexByte(s, ':')
	if colon <= 0 || colon == len(s)-1 {
		return "", "", false
	}
	num := s[colon+1:]
	for i := 0; i < len(num); i++ {
		if num[i] < '0' || num[i] > '9' {
			return "", "", false
		}
	}
	return s[:colon], num, true
}

func parseGo(trace string) (sentry.Exception, bool) {
	// Scan line-by-line without copying or splitting the rest of the trace after the crashing goroutine.
	rest := trace
	e := sentry.Exception{Type: "crash"}
	headerDone := false
	foundGoroutine := false

	for {
		line, next, ok := nextTraceLine(rest)
		if !ok {
			break
		}
		rest = next
		if strings.HasPrefix(line, "goroutine ") {
			foundGoroutine = true
			break
		}
		if !headerDone {
			kind, said, hasColon := strings.Cut(line, ": ")
			if hasColon && (kind == "panic" || kind == "fatal error") {
				e.Type = kind
				if i := slices.IndexFunc(problems, func(p string) bool { return strings.Contains(said, p) }); i >= 0 {
					e.Value = problems[i]
				}
				headerDone = true
			} else if strings.HasPrefix(line, "SIG") {
				e.Type = "signal"
				headerDone = true
			}
		}
	}
	if !foundGoroutine {
		return sentry.Exception{}, false
	}

	var frameBuf [maxFrames]sentry.Frame
	nFrames := 0
	for nFrames < maxFrames {
		callLine, afterCall, ok := nextTraceLine(rest)
		if !ok || callLine == "" {
			break
		}
		fileLine, afterFile, ok2 := nextTraceLine(afterCall)
		if !ok2 {
			break
		}
		if file, lineNo, matched := matchGoFile(fileLine); matched {
			frameBuf[nFrames] = goFrame(callLine, file, lineNo)
			nFrames++
			rest = afterFile
		} else {
			rest = afterCall
		}
	}
	if nFrames > 0 {
		// Sentry takes frames outermost first, so copy reversed directly into one exact-sized slice.
		out := make([]sentry.Frame, nFrames)
		for i := range nFrames {
			out[i] = frameBuf[nFrames-1-i]
		}
		e.Stacktrace = &sentry.Stacktrace{Frames: out}
	}
	return e, true
}

func parsePositiveInt(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n = n*10 + int(s[i]-'0')
	}
	return n
}

// baseFilename extracts the final path component across both '/' and '\' separators without allocating.
func baseFilename(p string) string {
	end := len(p)
	for end > 0 && (p[end-1] == '/' || p[end-1] == '\\') {
		end--
	}
	if end == 0 {
		if len(p) == 0 {
			return "."
		}
		return "/"
	}
	i := end - 1
	for i >= 0 && p[i] != '/' && p[i] != '\\' {
		i--
	}
	return p[i+1 : end]
}

// goFrame is the frame of a line such as github.com/a/b.(*T).run(0x1400), without its arguments, and of its file, without its folder.
func goFrame(call, file, line string) sentry.Frame {
	name := call
	if rest, ok := strings.CutPrefix(call, "created by "); ok {
		name, _, _ = strings.Cut(rest, " in goroutine ")
	}
	if len(name) > 0 && name[len(name)-1] == ')' {
		if i := strings.LastIndexByte(name, '('); i > 0 {
			name = name[:i]
		}
	}
	// The package ends at the first dot after the last slash; a generic function's type arguments may hold both.
	pkg := name
	if br := strings.IndexByte(name, '['); br >= 0 {
		pkg = name[:br]
	}
	module, slash := "", strings.LastIndexByte(pkg, '/')+1
	if dot := strings.IndexByte(pkg[slash:], '.'); dot >= 0 {
		module, name = name[:slash+dot], name[slash+dot+1:]
	}
	return sentry.Frame{
		Function: name,
		Module:   module,
		Filename: baseFilename(file),
		Lineno:   parsePositiveInt(line),
		InApp:    module == "main" || strings.HasPrefix(module, "github.com/yldm-ai/kaji/"),
	}
}

// matchObjCName matches `^NS[A-Za-z]+Exception$`.
func matchObjCName(s string) bool {
	if len(s) <= len("NSException") || !strings.HasPrefix(s, "NS") || !strings.HasSuffix(s, "Exception") {
		return false
	}
	mid := s[2 : len(s)-len("Exception")]
	for i := 0; i < len(mid); i++ {
		c := mid[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
			return false
		}
	}
	return true
}

// matchObjCFrame matches `^(\d+) +(\S.*?) +0x[0-9a-f]+ (.+) \+ \d+$`.
func matchObjCFrame(line string) (num, mod, fn string, ok bool) {
	i := 0
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(line) || line[i] != ' ' {
		return "", "", "", false
	}
	num = line[:i]
	for i < len(line) && line[i] == ' ' {
		i++
	}
	if i >= len(line) || line[i] == '\t' || line[i] == '\n' || line[i] == '\r' || line[i] == '\f' {
		return "", "", "", false
	}
	modStart := i

	// Locate " + <digits>" at end of line via reverse byte scan for '+'.
	plus := -1
	for end := len(line); ; {
		p := strings.LastIndexByte(line[:end], '+')
		if p <= modStart+1 {
			return "", "", "", false
		}
		if p+1 < len(line) && line[p-1] == ' ' && line[p+1] == ' ' {
			plus = p - 1
			break
		}
		end = p
	}
	off := line[plus+3:]
	if len(off) == 0 {
		return "", "", "", false
	}
	for k := 0; k < len(off); k++ {
		if off[k] < '0' || off[k] > '9' {
			return "", "", "", false
		}
	}

	// Find first " 0x<hex> " after modStart (non-greedy module) via fast IndexByte on 'x'.
	search := modStart + 3
	for search < plus {
		idx := strings.IndexByte(line[search:plus], 'x')
		if idx < 0 {
			return "", "", "", false
		}
		xPos := search + idx
		if line[xPos-1] == '0' && line[xPos-2] == ' ' {
			addrStart := xPos + 1
			hexEnd := addrStart
			for hexEnd < plus {
				c := line[hexEnd]
				if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
					hexEnd++
				} else {
					break
				}
			}
			if hexEnd > addrStart && hexEnd < plus && line[hexEnd] == ' ' && hexEnd+1 < plus {
				modEnd := xPos - 2
				for modEnd > modStart && line[modEnd-1] == ' ' {
					modEnd--
				}
				if modEnd > modStart {
					return num, line[modStart:modEnd], line[hexEnd+1 : plus], true
				}
			}
		}
		search = xPos + 1
	}
	return "", "", "", false
}

// parseObjC reads "name: reason" and the stack after it. The reason may span lines and quote anything, so the stack is read from its end, back to its frame 0.
func parseObjC(trace string) sentry.Exception {
	e := sentry.Exception{Type: "NSException"}
	first, body, ok := nextTraceLine(trace)
	if !ok {
		return e
	}
	if name, _, _ := strings.Cut(first, ":"); matchObjCName(name) {
		e.Type = name
	}
	// Trim trailing empty lines without splitting the whole trace.
	end := len(body)
	for end > 0 && (body[end-1] == '\n' || body[end-1] == '\r') {
		end--
	}
	body = body[:end]

	// Bottom-up scanning yields frames outermost-first (highest index down to 0).
	// Keeping the last maxFrames pushed into a fixed ring buffer matches taking the innermost maxFrames and ordering outermost-first for Sentry, in a single exact-sized allocation.
	var ring [maxFrames]sentry.Frame
	total := 0
	for len(body) > 0 {
		nl := strings.LastIndexByte(body, '\n')
		var line string
		if nl < 0 {
			line = body
			body = ""
		} else {
			line = body[nl+1:]
			body = body[:nl]
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		num, mod, fn, matched := matchObjCFrame(line)
		if !matched {
			break
		}
		ring[total%maxFrames] = sentry.Frame{Function: fn, Module: mod}
		total++
		if num == "0" {
			break
		}
	}
	if total > 0 {
		count := min(total, maxFrames)
		out := make([]sentry.Frame, count)
		if total <= maxFrames {
			copy(out, ring[:count])
		} else {
			start := total % maxFrames
			first := copy(out, ring[start:])
			copy(out[first:], ring[:start])
		}
		e.Stacktrace = &sentry.Stacktrace{Frames: out}
	}
	return e
}

// errorTypes are the Go types of err and of what it wraps, with a system call's error number, and none of their text.
func errorTypes(err error) string {
	if err == nil {
		return ""
	}
	var b strings.Builder
	for count := 0; err != nil && count < 10; err, count = errors.Unwrap(err), count+1 {
		if count > 0 {
			b.WriteString(": ")
		}
		b.WriteString(reflect.TypeOf(err).String())
		if errno, ok := err.(syscall.Errno); ok {
			b.WriteByte('(')
			var numBuf [24]byte
			b.Write(strconv.AppendInt(numBuf[:0], int64(errno), 10))
			b.WriteByte(')')
		}
	}
	return b.String()
}
