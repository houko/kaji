//go:build !js && !ios && !android

package errtrack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// private is what the tests plant in panics, errors and paths, none of which a report may hold.
var private = []string{"mika", "secret-project", "build.example.com", "sk-live-1234", "rm -rf", "refactor the login"}

const planted = "open /Users/mika/secret-project/main.go on build.example.com: token sk-live-1234, ran rm -rf, prompt: refactor the login"

// fakeSentry takes reports in Sentry's place.
type fakeSentry struct {
	dsn string
	// hold, when not nil, is waited for before each answer.
	hold chan struct{}

	mu     sync.Mutex
	status int
	sent   []string
}

func newFakeSentry(t *testing.T) *fakeSentry {
	t.Helper()
	f := &fakeSentry{status: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.sent = append(f.sent, string(body))
		status := f.status
		f.mu.Unlock()
		if f.hold != nil {
			<-f.hold
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	f.dsn = strings.Replace(srv.URL, "http://", "http://public@", 1) + "/1"
	return f
}

func (f *fakeSentry) reports() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...)
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// started is a reporter that sends to f.
func started(t *testing.T, f *fakeSentry) *reporter {
	t.Helper()
	r := &reporter{}
	r.start(f.dsn, "0.1.0.12", 1, nil)
	if r.session == nil {
		t.Fatal("not started")
	}
	t.Cleanup(r.stop)
	return r
}

func crashEvent(t *testing.T, kind, trace string) *sentry.Event {
	t.Helper()
	e, ok := parseCrash(kind, trace)
	if !ok {
		t.Fatalf("cannot read %q", trace)
	}
	return newEvent(sentry.LevelFatal, "0.1.0.12", e)
}

func checkPrivate(t *testing.T, report string) {
	t.Helper()
	host, _ := os.Hostname()
	home, _ := os.UserHomeDir()
	for _, p := range append([]string{host, home, "/Users/", `C:\\`, `"contexts"`, `"modules"`, `"breadcrumbs"`, `"request":`, `"ip_address"`, `"abs_path"`, `"vars"`}, private...) {
		if p != "" && strings.Contains(report, p) {
			t.Errorf("the report holds %q: %s", p, report)
		}
	}
}

// TestCrash is no test of its own: TestARealCrash runs it in a process that it ends.
func TestCrash(t *testing.T) {
	switch os.Getenv("ERRTRACK_TEST_CRASH") {
	case "panic":
		// The value holds a stack like the runtime's, as a session's terminal output may.
		panic(fmt.Errorf("%s\n\ngoroutine 1 [running]:\nmika.secret(0x1)\n\t/Users/mika/secret-project/main.go:7 +0x1d", planted))
	case "runtime":
		var m map[string]int
		m[planted] = 1
	}
}

func TestARealCrash(t *testing.T) {
	for crash, want := range map[string][]string{
		"panic":   {`"type":"panic"`},
		"runtime": {`"type":"panic"`, `"value":"assignment to entry in nil map"`},
	} {
		t.Run(crash, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestCrash$")
			cmd.Env = append(os.Environ(), "ERRTRACK_TEST_CRASH="+crash)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatal("the process did not crash")
			}
			f := newFakeSentry(t)
			r := started(t, f)
			if !r.send(r.session, crashEvent(t, "go", string(out))) {
				t.Fatal("not sent")
			}
			report := f.reports()[0]
			for _, s := range append(want, `"level":"fatal"`, `"handled":false`, `"release":"kaji@0.1.0.12"`, `"server_name":"kaji-desktop"`, `"function":"TestCrash"`, `"module":"github.com/yldm-ai/kaji/apps/kaji/internal/errtrack"`, `"filename":"errtrack_test.go"`, `"in_app":true`) {
				if !strings.Contains(report, s) {
					t.Errorf("the report lacks %s: %s", s, report)
				}
			}
			checkPrivate(t, report)
		})
	}
}

func TestParseGo(t *testing.T) {
	e, ok := parseCrash("go", "fatal error: concurrent map writes\r\n\r\ngoroutine 7 [running, locked to thread]:\r\ngithub.com/yldm-ai/kaji/apps/kaji/internal/state.(*AppState).run[go.shape.struct { example.com/x.Y }](0x140, {0x1, 0x2})\r\n\tC:/Users/mika/secret-project/state.go:12 +0x1d\r\nmain.main.func1()\r\n\tC:\\Users\\mika\\main.go:3 +0x1\r\ncreated by gopkg.in/yaml%2ev3.Run in goroutine 1\r\n\t/Users/mika/go/pkg/mod/yaml.go:9 +0x1\r\n\r\ngoroutine 1 [select]:\r\nother.other()\r\n\t/x/other.go:1\r\n")
	if !ok || e.Type != "fatal error" || e.Value != "concurrent map writes" || len(e.Stacktrace.Frames) != 3 {
		t.Fatalf("%+v", e)
	}
	for i, want := range []sentry.Frame{
		{Module: "gopkg.in/yaml%2ev3", Function: "Run", Filename: "yaml.go", Lineno: 9},
		{Module: "main", Function: "main.func1", Filename: "main.go", Lineno: 3, InApp: true},
		{Module: "github.com/yldm-ai/kaji/apps/kaji/internal/state", Function: "(*AppState).run[go.shape.struct { example.com/x.Y }]", Filename: "state.go", Lineno: 12, InApp: true},
	} {
		got := e.Stacktrace.Frames[i]
		if got.Module != want.Module || got.Function != want.Function || got.Filename != want.Filename || got.Lineno != want.Lineno || got.InApp != want.InApp || got.AbsPath != "" {
			t.Errorf("frame %d is %+v, want %+v", i, got, want)
		}
	}
	for _, trace := range []string{"", planted, "panic: " + planted} {
		if e, ok := parseCrash("go", trace); ok {
			t.Errorf("read %q as %+v", trace, e)
		}
	}
}

func TestParseNative(t *testing.T) {
	f := newFakeSentry(t)
	r := started(t, f)
	stack := "0   CoreFoundation   0x00000001891c4 __exceptionPreprocess + 176\n1   AppKit View   0x0000000189 -[NSView setFrame:] + 42\n"
	for i, c := range []struct{ kind, trace, want string }{
		{"objective-c", "NSInvalidArgumentException: " + planted + "\n0   mika   0x01 secret-project + 1\n" + stack, `"type":"NSInvalidArgumentException"`},
		{"objective-c", planted + "\n" + stack, `"type":"NSException"`},
		{"seh", "Unhandled exception 0xC0000005 at 0x7FF6\n", `"value":"0xC0000005"`},
	} {
		if !r.send(r.session, crashEvent(t, c.kind, c.trace)) {
			t.Fatalf("not sent: %q", c.trace)
		}
		report := f.reports()[i]
		if !strings.Contains(report, c.want) {
			t.Errorf("the report lacks %s: %s", c.want, report)
		}
		if c.kind == "objective-c" && (!strings.Contains(report, "-[NSView setFrame:]") || strings.Index(report, "__exceptionPreprocess") < strings.Index(report, "setFrame:")) {
			t.Errorf("the stack is missing or the wrong way round: %s", report)
		}
		checkPrivate(t, report)
	}
	if _, ok := parseCrash("seh", planted); ok {
		t.Error("read a trace that is none")
	}
}

func TestParseObjCTruncatesToInnermostMaxFrames(t *testing.T) {
	var b strings.Builder
	b.WriteString("NSRangeException: out of bounds\n")
	total := maxFrames + 25
	for i := range total {
		fmt.Fprintf(&b, "%-3d AppKit   0x00000001891c4%03x -[NSView step%d] + %d\n", i, i, i, 10+i)
	}
	e, ok := parseCrash("objective-c", b.String())
	if !ok || e.Stacktrace == nil {
		t.Fatal("parseCrash failed")
	}
	if len(e.Stacktrace.Frames) != maxFrames {
		t.Fatalf("got %d frames, want %d", len(e.Stacktrace.Frames), maxFrames)
	}
	// Outermost kept frame is frame (maxFrames-1), innermost is frame 0.
	if got := e.Stacktrace.Frames[0].Function; got != fmt.Sprintf("-[NSView step%d]", maxFrames-1) {
		t.Fatalf("first frame = %q, want step%d", got, maxFrames-1)
	}
	if got := e.Stacktrace.Frames[maxFrames-1].Function; got != "-[NSView step0]" {
		t.Fatalf("last frame = %q, want step0", got)
	}
}

func TestFailure(t *testing.T) {
	f := newFakeSentry(t)
	app.start(f.dsn, "0.1.0.12", 1, nil)
	defer func() { app.stop(); app.seen = nil }()
	for _, err := range []error{context.Canceled, fmt.Errorf("start: %w", &fs.PathError{Err: syscall.ENOSPC}), &fs.PathError{Err: fs.ErrPermission}} {
		Failure("ignored", err)
	}
	err := fmt.Errorf("%s: %w", planted, &fs.PathError{Op: "open", Path: planted, Err: syscall.ENOENT})
	Failure("local daemon did not start", err)
	Failure("local daemon did not start", err)
	Failure("last", errors.New(planted))
	waitFor(t, "two reports", func() bool { return len(f.reports()) >= 2 })
	time.Sleep(50 * time.Millisecond)
	all := strings.Join(f.reports(), "\n")
	if len(f.reports()) != 2 || strings.Contains(all, "ignored") {
		t.Fatalf("want each kind once and none ignored: %s", all)
	}
	for _, want := range []string{`"type":"local daemon did not start","value":"*fmt.wrapError: *fs.PathError: syscall.Errno(`, `"level":"error"`, `"handled":true`} {
		if !strings.Contains(all, want) {
			t.Errorf("the reports lack %s: %s", want, all)
		}
	}
	checkPrivate(t, all)
}

func TestAtMostTwentyReportsARun(t *testing.T) {
	f := newFakeSentry(t)
	r := started(t, f)
	for i := range maxReports + 5 {
		sent := r.send(r.session, newEvent(sentry.LevelError, "1", sentry.Exception{Type: fmt.Sprint("step ", i)}))
		if sent != (i < maxReports) {
			t.Errorf("report %d sent: %v", i, sent)
		}
	}
	// Turning the reports off and on is no new run.
	r.stop()
	r.start(f.dsn, "1", 2, nil)
	r.send(r.session, newEvent(sentry.LevelError, "1", sentry.Exception{Type: "after"}))
	if n := len(f.reports()); n != maxReports {
		t.Errorf("sent %d", n)
	}
}

func TestStopDropsWhatWaits(t *testing.T) {
	f := newFakeSentry(t)
	f.hold = make(chan struct{})
	r := started(t, f)
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			r.send(r.session, newEvent(sentry.LevelError, "1", sentry.Exception{Type: fmt.Sprint("step ", i)}))
		})
	}
	waitFor(t, "the first report", func() bool { return len(f.reports()) == 1 })
	waitFor(t, "the rest to wait", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.seen) == 5 })
	old := r.session
	r.stop()
	// On again, what waited is still not sent.
	r.start(f.dsn, "1", 2, nil)
	close(f.hold)
	wg.Wait()
	if n := len(f.reports()); n != 1 {
		t.Errorf("sent %d reports, want only the one under way", n)
	}
	if r.send(old, newEvent(sentry.LevelError, "1", sentry.Exception{Type: "late"})) {
		t.Error("a session that is over sent a report")
	}
}

func TestStartNeedsADSN(t *testing.T) {
	// The SDK would read the variable itself for an empty DSN.
	f := newFakeSentry(t)
	t.Setenv("SENTRY_DSN", f.dsn)
	if DSN != "" {
		t.Fatal("a build that is no release has a DSN")
	}
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		_ = NewSetting(cx).Set(true)
		Start(cx)
		return core.Group{}
	})
	r := &reporter{}
	r.start("nonsense", "1", 1, nil)
	for _, r := range []*reporter{&app, r} {
		if r.session != nil {
			t.Error("reporting without a DSN")
		}
		r.failure("step", errors.New("x"))
	}
	if n := len(f.reports()); n != 0 {
		t.Errorf("sent %d", n)
	}
}

// TestStartSendsCrashesSinceTurnedOn runs the whole way from NSGo's crash files: nothing is sent while the setting is off, a crash from before it was turned on never is, one Sentry did not take is kept, and one it took is removed.
func TestStartSendsCrashesSinceTurnedOn(t *testing.T) {
	f := newFakeSentry(t)
	f.status = http.StatusServiceUnavailable
	DSN = f.dsn
	defer func() { DSN = ""; app.stop(); app.seen = nil }()
	var setting Setting
	var dir string
	write := func(name, function string, at time.Time) string {
		t.Helper()
		file := filepath.Join(dir, "report-"+name+".log")
		trace := `{"platform":"darwin","version":"0.1.0.9","build":"9","kind":"go"}` + "\npanic: " + planted + "\n\ngoroutine 1 [running]:\nmain." + function + "(0x1)\n\t/Users/mika/main.go:3 +0x1\n"
		if err := errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(file, []byte(trace), 0o600), os.Chtimes(file, at, at)); err != nil {
			t.Fatal(err)
		}
		return file
	}
	exists := func(file string) bool { _, err := os.Stat(file); return err == nil }
	var before, after string
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		dir = filepath.Join(cx.LogsDir(), "crashes")
		before = write("before", "before", time.Now().Add(-time.Hour))
		after = write("after", "after", time.Now().Add(time.Hour))
		setting = NewSetting(cx)
		Start(cx)
		return core.Group{}
	})
	ui.Settle()
	time.Sleep(50 * time.Millisecond)
	if n := len(f.reports()); n != 0 {
		t.Fatalf("sent %d reports before the setting was on", n)
	}
	set := func(on bool) {
		ui.Post(func() {
			if err := setting.Set(on); err != nil {
				t.Error(err)
			}
		})
		ui.Settle()
	}

	set(true)
	waitFor(t, "the crash", func() bool { return len(f.reports()) == 1 })
	report := f.reports()[0]
	if !strings.Contains(report, `"release":"kaji@0.1.0.9"`) || !strings.Contains(report, `"function":"after"`) {
		t.Errorf("not the crash since: %s", report)
	}
	checkPrivate(t, report)
	set(false)
	if app.session != nil {
		t.Fatal("still reporting after the setting went off")
	}
	if !exists(before) || !exists(after) {
		t.Fatal("removed a crash log Sentry does not have")
	}

	// The next run, with Sentry reachable.
	app.mu.Lock()
	app.seen = nil
	app.mu.Unlock()
	f.mu.Lock()
	f.status = http.StatusOK
	f.mu.Unlock()
	set(true)
	waitFor(t, "the crash log to go", func() bool { return !exists(after) })
	if !exists(before) || len(f.reports()) != 2 {
		t.Errorf("sent %d reports; the older log is kept: %v", len(f.reports()), exists(before))
	}
	set(false)

	t.Setenv(EnvVar, "off")
	write("env", "env", time.Now().Add(time.Hour))
	set(true)
	time.Sleep(50 * time.Millisecond)
	if n := len(f.reports()); n != 2 || app.session != nil {
		t.Errorf("%s=off did not stop reports: %d", EnvVar, n)
	}
}
