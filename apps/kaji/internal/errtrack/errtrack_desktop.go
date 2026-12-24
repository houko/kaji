//go:build !js && !ios && !android

// Package errtrack reports to Sentry, from release builds of the desktop app and once the user turned it on, the crashes of earlier runs and the failures inside Kaji that no known reason explains.
//
// A report says what the code says and nothing of the user's: the kind of crash, in words of this package, or the failed step and the Go types of its error; the functions, source files and lines of the stack, the files without their folders; and the app's version, system and processor type. A panic's value, an error's text and everything else a trace holds, which may quote code, prompts, terminal output, paths or hosts, stay on the computer.
package errtrack

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/getsentry/sentry-go"
	"github.com/nsgo-dev/nsgo/core"
)

// DSN is the Sentry project reports go to, set as a release is built (-ldflags -X, from the SENTRY_DSN secret of backend-release.yml). Empty, as in every other build, reports nothing.
var DSN string

// Supported reports whether this platform's app sends reports.
const Supported = true

const (
	// maxReports bounds how many reports one run sends.
	maxReports = 20
	// maxTrace bounds how much of a crash's trace is read. The goroutine that crashed comes first.
	maxTrace = 1 << 20
)

// errOff is what a report is refused with once the user turned them off.
var errOff = errors.New("crash reports are off")

// app is the reporter of this process.
var app reporter

// Start reports, while the setting is on, the crashes of earlier runs and what Failure hears. cx is the app's own scope, which outlives its windows.
func Start(cx *core.Scope) {
	if DSN == "" {
		return
	}
	setting := NewSetting(cx)
	apply := func(since int64) {
		if since == 0 {
			app.stop()
			return
		}
		crashes, err := cx.CrashReports()
		if err != nil {
			slog.Warn("Listing crash reports", "error", err)
		}
		app.start(DSN, core.App().Version, since, crashes)
	}
	// The effect first runs after the window is built, which a failure to start the daemon may come before.
	cx.Untrack(func() { apply(setting.Since()) })
	cx.Effect(func() {
		since := setting.Since()
		cx.Untrack(func() { apply(since) })
	})
}

// Failure reports that step, a constant of the code, failed with err for no reason the user could settle. It returns at once.
func Failure(step string, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.ENOSPC) {
		return
	}
	app.failure(step, err)
}

func stop() { app.stop() }

// reporter is what one run reports. The zero reporter reports nothing until start.
type reporter struct {
	mu      sync.Mutex
	session *session
	// seen are the kinds of report this run sent or tried to.
	seen map[string]bool
}

// session is the time between the user turning the reports on and off. Once it is off, no report made in it is sent, even if the user turns them on again.
type session struct {
	since   int64
	version string
	off     atomic.Bool

	// mu has one report sent at a time, so that accepted is the answer to it.
	mu       sync.Mutex
	client   *sentry.Client
	accepted bool
}

func (r *reporter) start(dsn, version string, since int64, crashes []core.CrashReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.session != nil {
		if r.session.since == since {
			return
		}
		r.session.off.Store(true)
		r.session = nil
	}
	s, err := newSession(dsn, version, since)
	if err != nil {
		// The SDK's error quotes the DSN.
		slog.Error("Crash reports are off: the build's Sentry DSN is not valid")
		return
	}
	r.session = s
	go r.sendCrashes(s, crashes)
}

func (r *reporter) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.session != nil {
		r.session.off.Store(true)
		r.session = nil
	}
}

// sendCrashes reports the crashes since the user turned the reports on and removes those Sentry has. Any other stays for the next run, or for the user to look at.
func (r *reporter) sendCrashes(s *session, crashes []core.CrashReport) {
	for _, crash := range crashes {
		if crash.Time.UnixMilli() < s.since {
			continue
		}
		trace, err := readTrace(crash)
		if err != nil {
			continue
		}
		exception, ok := parseCrash(crash.Kind, trace)
		if ok && r.send(s, newEvent(sentry.LevelFatal, crash.Version, exception)) {
			_ = crash.Acknowledge()
		}
	}
}

func readTrace(crash core.CrashReport) (string, error) {
	f, err := crash.Open()
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTrace))
	return string(b), err
}

func (r *reporter) failure(step string, err error) {
	r.mu.Lock()
	s := r.session
	r.mu.Unlock()
	if s != nil {
		go r.send(s, newEvent(sentry.LevelError, s.version, sentry.Exception{Type: step, Value: errorTypes(err)}))
	}
}

// send sends event unless its kind was reported in this run, and reports whether Sentry has that kind.
func (r *reporter) send(s *session, event *sentry.Event) bool {
	key := kindOf(event.Exception[0])
	r.mu.Lock()
	seen := r.seen[key]
	if s.off.Load() || seen || len(r.seen) >= maxReports {
		r.mu.Unlock()
		return seen
	}
	if r.seen == nil {
		r.seen = map[string]bool{}
	}
	r.seen[key] = true
	r.mu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.accepted = false
	s.client.CaptureEvent(event, nil, nil)
	return s.accepted
}

// kindOf tells reports apart: what went wrong, and the innermost function of Kaji's it went wrong in.
func kindOf(e sentry.Exception) string {
	key := e.Type + "|" + e.Value
	if e.Stacktrace == nil {
		return key
	}
	// Sentry takes the innermost frame last.
	for _, f := range slices.Backward(e.Stacktrace.Frames) {
		if f.InApp {
			return key + "|" + f.Module + "." + f.Function
		}
	}
	return key
}

func newEvent(level sentry.Level, version string, exception sentry.Exception) *sentry.Event {
	handled := level != sentry.LevelFatal
	exception.Mechanism = &sentry.Mechanism{Type: "generic", Handled: &handled}
	event := sentry.NewEvent()
	event.Level = level
	event.Release = release(version)
	event.Tags = map[string]string{"os": runtime.GOOS, "arch": runtime.GOARCH}
	event.Exception = []sentry.Exception{exception}
	return event
}

func release(version string) string { return "kaji@" + version }

func newSession(dsn, version string, since int64) (*session, error) {
	s := &session{since: since, version: version}
	client, err := sentry.NewClient(sentry.ClientOptions{
		Dsn:         dsn,
		Environment: "production",
		// Without one the SDK reads the environment and runs git.
		Release: release(version),
		// The SDK would otherwise send the computer's name.
		ServerName: "kaji-desktop",
		// Every report is sent; no trace, profile, log or breadcrumb is.
		SampleRate:           1,
		EnableTracing:        false,
		TracesSampleRate:     0,
		MaxBreadcrumbs:       -1,
		DisableClientReports: true,
		DataCollection:       nothing(),
		// The default integrations add the computer, the module list and the SENTRY_TAGS_* environment.
		Integrations: func([]sentry.Integration) []sentry.Integration { return nil },
		BeforeSend:   scrub,
		// Reports go out one by one from this package's goroutines, so none waits in a queue of the SDK's.
		Transport:     sentry.NewHTTPSyncTransport(),
		HTTPTransport: gate{session: s, next: http.DefaultTransport},
	})
	if err != nil {
		return nil, err
	}
	s.client = client
	return s, nil
}

// gate sends a session's requests only while it is on, and notes whether Sentry took the last one.
type gate struct {
	session *session
	next    http.RoundTripper
}

func (g gate) RoundTrip(r *http.Request) (*http.Response, error) {
	if g.session.off.Load() {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, errOff
	}
	res, err := g.next.RoundTrip(r)
	if err == nil {
		// A report Sentry refuses for what it is would be refused again.
		g.session.accepted = res.StatusCode < 500 && res.StatusCode != http.StatusTooManyRequests
	}
	return res, err
}

// nothing has the SDK collect no personal data by itself.
func nothing() *sentry.DataCollection {
	off := &sentry.KeyValueCollectionBehavior{Mode: sentry.CollectionOff}
	return &sentry.DataCollection{
		UserInfo:    sentry.Set(false),
		Cookies:     off,
		HTTPHeaders: &sentry.HeaderCollectionConfig{Request: off, Response: off},
		HTTPBodies:  []sentry.BodyType{},
		QueryParams: off,
	}
}

// scrub is the last look at a report before it is sent. This package puts none of this in one; should a later change or a new version of the SDK, it still does not leave the computer.
func scrub(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
	event.User = sentry.User{}
	event.Request = nil
	event.Breadcrumbs = nil
	event.Contexts = nil
	event.Modules = nil
	event.Attachments = nil
	event.Message = ""
	return event
}
