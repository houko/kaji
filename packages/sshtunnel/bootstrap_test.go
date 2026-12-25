package sshtunnel

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestPlatformFromUname(t *testing.T) {
	cases := map[string]Platform{
		"Linux x86_64":  {OS: "linux", Arch: "amd64"},
		"Linux aarch64": {OS: "linux", Arch: "arm64"},
		"Darwin arm64":  {OS: "darwin", Arch: "arm64"},
		"Darwin x86_64": {OS: "darwin", Arch: "amd64"},
	}
	for in, want := range cases {
		got, err := PlatformFromUname(in)
		if err != nil || got != want {
			t.Fatalf("%q: %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"Linux armv7l", "FreeBSD amd64", "MINGW64_NT-10.0 x86_64", ""} {
		_, err := PlatformFromUname(in)
		var be *BootstrapError
		if !errors.As(err, &be) || be.Code != ErrUnsupportedPlatform {
			t.Fatalf("%q: want unsupported_platform, got %v", in, err)
		}
	}
}

func TestParseBootstrapLine(t *testing.T) {
	cases := map[string]BootstrapEvent{
		"PROGRESS Downloading kaji 0.1.0 (linux/amd64)": {Kind: "progress", Message: "Downloading kaji 0.1.0 (linux/amd64)"},
		"READY 0.1.0\r": {Kind: "ready", Message: "0.1.0"},
		"ERROR unsupported_platform Linux armv7l": {Kind: "error", Code: ErrUnsupportedPlatform, Message: "Linux armv7l"},
		"curl: (6) Could not resolve host":        {Kind: "log", Message: "curl: (6) Could not resolve host"},
	}
	for in, want := range cases {
		if got := ParseBootstrapLine(in); got != want {
			t.Fatalf("%q: got %+v want %+v", in, got, want)
		}
	}
}

func TestParseProbeOutputIgnoresBannersAndReadsStatus(t *testing.T) {
	out := strings.Join([]string{
		"Welcome to build-box!",
		probeUname, "Linux x86_64",
		probeVersion, `{"version":"0.1.0","os":"linux","arch":"amd64"}`, "",
		probeSHA, "ABCDEF",
		probeStatus, `{"process":{"running":true,"healthy":true,"serviceManaged":true},"rpc":{"version":"0.1.0","runningSessions":2,"terminals":1}}`, "",
		probeEnd,
	}, "\n")
	got, err := ParseProbeOutput(out)
	if err != nil {
		t.Fatal(err)
	}
	want := ProbeResult{Uname: "Linux x86_64", Platform: Platform{"linux", "amd64"}, Installed: true, Version: "0.1.0", SHA256: "abcdef", DaemonRunning: true, DaemonHealthy: true, ServiceManaged: true, DaemonVersion: "0.1.0", RunningSessions: 2, Terminals: 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if got.BlockingWork() == "" {
		t.Fatal("a daemon without a busy report keeps nothing alive")
	}
	for report, want := range map[string]string{
		`{"busy":false,"detachedTurns":2,"terminals":1}`:              "",
		`{"busy":true,"runningTurns":1,"reasons":["1 session move"]}`: "1 session move",
	} {
		got, err := ParseProbeOutput(strings.Replace(out, probeEnd, probeBusy+"\n"+report+"\n\n"+probeEnd, 1))
		if err != nil || got.RunningSessions != 2 || got.BlockingWork() != want {
			t.Fatalf("%s: %+v, %v", report, got, err)
		}
	}

	bare, err := ParseProbeOutput(strings.Join([]string{probeUname, "Darwin arm64", probeVersion, "", probeSHA, probeStatus, "", probeEnd}, "\n"))
	if err != nil || bare.Installed || bare.DaemonRunning || bare.Platform != (Platform{"darwin", "arm64"}) {
		t.Fatalf("fresh host: %+v, %v", bare, err)
	}
	if _, err := ParseProbeOutput("Permission denied"); err == nil {
		t.Fatal("output without markers must fail")
	}
}

func TestPlanInstallOrdersSources(t *testing.T) {
	linux := Platform{"linux", "amd64"}
	local := &LocalBinary{Path: "/opt/kaji", Platform: linux, Version: "0.2.0", SHA256: "aa", Size: 10}
	fresh := ProbeResult{Platform: linux}
	opts := BootstrapOptions{Version: "0.2.0", Local: local, URLTemplate: "https://dl.example.com/{version}/kaji-{os}-{arch}", ChecksumURLTemplate: "https://dl.example.com/{version}/kaji-{os}-{arch}.sha256"}

	if p, err := PlanInstall(fresh, opts); err != nil || p.Source != SourceStdin || p.Restart {
		t.Fatalf("same platform streams the local binary: %+v, %v", p, err)
	}
	arm := ProbeResult{Platform: Platform{"linux", "arm64"}}
	p, err := PlanInstall(arm, opts)
	if err != nil || p.Source != SourceURL || p.URL != "https://dl.example.com/0.2.0/kaji-linux-arm64" || p.ChecksumURL != "https://dl.example.com/0.2.0/kaji-linux-arm64.sha256" {
		t.Fatalf("other platform downloads: %+v, %v", p, err)
	}
	opts.Release = func(context.Context, Platform) (*LocalBinary, error) { return nil, nil }
	if p, err := PlanInstall(arm, opts); err != nil || p.Source != SourceURL {
		t.Fatalf("a configured URL comes before the release: %+v, %v", p, err)
	}
	opts.URLTemplate = ""
	if p, err := PlanInstall(arm, opts); err != nil || p.Source != SourceRelease {
		t.Fatalf("other platform uses the release: %+v, %v", p, err)
	}
	opts.Release = nil
	_, err = PlanInstall(arm, opts)
	var be *BootstrapError
	if !errors.As(err, &be) || be.Code != ErrNoBinaryForPlatform || be.Detail != "linux/arm64" {
		t.Fatalf("no source: %v", err)
	}
}

func TestPlanInstallUpdatesAndProtectsLiveSessions(t *testing.T) {
	linux := Platform{"linux", "amd64"}
	local := &LocalBinary{Path: "/opt/kaji", Platform: linux, Version: "0.2.0", SHA256: "aa", Size: 10}
	opts := BootstrapOptions{Version: "0.2.0", Local: local}

	current := ProbeResult{Platform: linux, Installed: true, Version: "0.2.0", SHA256: "aa", DaemonRunning: true, DaemonHealthy: true, DaemonVersion: "0.2.0"}
	if p, err := PlanInstall(current, opts); err != nil || !p.UpToDate {
		t.Fatalf("current host: %+v, %v", p, err)
	}
	stopped := current
	stopped.DaemonRunning, stopped.DaemonHealthy, stopped.DaemonVersion = false, false, ""
	if p, err := PlanInstall(stopped, opts); err != nil || p.Source != SourceNone || p.Restart || p.UpToDate {
		t.Fatalf("stopped daemon only starts: %+v, %v", p, err)
	}
	rebuilt := current
	rebuilt.SHA256 = "bb"
	if p, err := PlanInstall(rebuilt, opts); err != nil || p.Source != SourceStdin || !p.Restart {
		t.Fatalf("same version, other build is replaced: %+v, %v", p, err)
	}
	old := current
	old.Version, old.DaemonVersion, old.RunningSessions = "0.1.0", "0.1.0", 1
	_, err := PlanInstall(old, opts)
	var be *BootstrapError
	if !errors.As(err, &be) || be.Code != ErrSessionsBlockUpdate {
		t.Fatalf("busy daemon must not be replaced: %v", err)
	}
	detached := old
	detached.Terminals, detached.Busy = 3, &BusyReport{}
	if p, err := PlanInstall(detached, opts); err != nil || !p.Restart || p.Force || p.RollBackTo != "0.1.0" {
		t.Fatalf("work that goes on without the daemon must not hold up the update: %+v, %v", p, err)
	}
	opts.Force = true
	if p, err := PlanInstall(old, opts); err != nil || !p.Restart || !p.Force || p.Source != SourceStdin {
		t.Fatalf("forced update: %+v, %v", p, err)
	}
	opts.Force, opts.Service = false, true
	if p, err := PlanInstall(current, opts); err != nil || p.UpToDate || !p.Restart || p.Source != SourceNone || !p.Service {
		t.Fatalf("switching to a service restarts under it: %+v, %v", p, err)
	}
	opts.Service = false
	managed := current
	managed.ServiceManaged = true
	if p, err := PlanInstall(managed, opts); err != nil || !p.UpToDate || !p.Service {
		t.Fatalf("a service-managed host stays a service: %+v, %v", p, err)
	}
}

func TestPlanInstallUpdatesOnlyItsOwnDaemon(t *testing.T) {
	linux := Platform{"linux", "amd64"}
	opts := BootstrapOptions{Version: "0.2.0", UpdateFrom: "0.1.0", Local: &LocalBinary{Path: "/opt/kaji", Platform: linux, SHA256: "aa"}}
	host := ProbeResult{Platform: linux, Installed: true, Version: "0.1.0", DaemonRunning: true, DaemonHealthy: true, DaemonVersion: "0.1.0", Busy: &BusyReport{}}
	if p, err := PlanInstall(host, opts); err != nil || !p.Restart {
		t.Fatalf("plan %+v, %v", p, err)
	}
	for name, change := range map[string]func(*ProbeResult){
		"not installed over SSH": func(r *ProbeResult) { r.Installed = false },
		"run by a desktop app":   func(r *ProbeResult) { r.DesktopManaged = true },
		"stopped":                func(r *ProbeResult) { r.DaemonRunning, r.DaemonHealthy = false, false },
		"updated by someone":     func(r *ProbeResult) { r.DaemonVersion = "0.3.0" },
	} {
		other := host
		change(&other)
		_, err := PlanInstall(other, opts)
		var be *BootstrapError
		if !errors.As(err, &be) || be.Code != ErrNotManaged {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestPlanInstallKeepsANewerHost(t *testing.T) {
	linux := Platform{"linux", "amd64"}
	opts := BootstrapOptions{Version: "0.2.0", Local: &LocalBinary{Path: "/opt/kaji", Platform: linux, SHA256: "aa"}, Downgrade: func(from, to string) bool { return from > to }}
	newer := ProbeResult{Platform: linux, Installed: true, Version: "0.3.0", DaemonRunning: true, DaemonHealthy: true, DaemonVersion: "0.3.0"}
	stopped := newer
	stopped.DaemonRunning, stopped.DaemonHealthy, stopped.DaemonVersion = false, false, ""
	// A desktop app on the host may run a newer daemon than the CLI installed over SSH.
	desktop := newer
	desktop.Version, desktop.DesktopManaged = "0.2.0", true
	busy := newer
	busy.Busy = &BusyReport{Busy: true, Reasons: []string{"1 running session"}}
	for name, host := range map[string]ProbeResult{"running": newer, "stopped": stopped, "desktop": desktop, "busy": busy} {
		for _, force := range []bool{false, true} {
			opts.Force = force
			_, err := PlanInstall(host, opts)
			var be *BootstrapError
			if !errors.As(err, &be) || be.Code != ErrDaemonNewer || be.Detail != "0.3.0 > 0.2.0" {
				t.Errorf("%s host, force %v: %v", name, force, err)
			}
		}
	}

	opts.Downgrade, opts.Force = nil, false
	if p, err := PlanInstall(newer, opts); err != nil || p.Source != SourceStdin || !p.Restart || p.Force || p.RollBackTo != "0.3.0" {
		t.Errorf("asked for the older version: %+v, %v", p, err)
	}
	_, err := PlanInstall(busy, opts)
	var be *BootstrapError
	if !errors.As(err, &be) || be.Code != ErrSessionsBlockUpdate {
		t.Errorf("going back must not interrupt work: %v", err)
	}
	opts.Force = true
	if p, err := PlanInstall(busy, opts); err != nil || !p.Restart || !p.Force {
		t.Errorf("forced: %+v, %v", p, err)
	}
}

func TestInstallCommandQuotesArguments(t *testing.T) {
	plan := InstallPlan{Source: SourceURL, URL: "https://dl.example.com/it's/kaji", Restart: true, Service: true}
	got, err := installCommand(installArgs(plan, BootstrapOptions{Version: "0.1.0"}, 7000))
	if err != nil {
		t.Fatal(err)
	}
	want := `bash -s -- 0.1.0 7000 url "https://dl.example.com/it's/kaji" '' 1 1 ''`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if _, err := installCommand([]string{"bad\x01arg"}); err == nil {
		t.Fatal("a control character must not reach the remote shell")
	}
}

func TestBootstrapSSHArgsTrustOnFirstUse(t *testing.T) {
	args, err := Target{Host: "dev@box", SSHPort: 2222}.sshArgs("sh -s")
	if err != nil {
		t.Fatal(err)
	}
	want := "-T -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=accept-new -o ClearAllForwardings=yes -p 2222 dev@box sh -s"
	if got := strings.Join(args, " "); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if _, err := (Target{Host: "-oProxyCommand=x"}).sshArgs("sh -s"); err == nil {
		t.Fatal("option injection must be rejected")
	}
}

// changedHostKey is all ssh says of a host whose key is not the one it recorded.
const changedHostKey = `@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @
@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
IT IS POSSIBLE THAT SOMEONE IS DOING SOMETHING NASTY!
Someone could be eavesdropping on you right now (man-in-the-middle attack)!
It is also possible that a host key has just been changed.
The fingerprint for the ED25519 key sent by the remote host is
SHA256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU.
Please contact your system administrator.
Add correct host key in /home/dev/.ssh/known_hosts to get rid of this message.
Offending ED25519 key in /home/dev/.ssh/known_hosts:3
Host key for box has changed and you have requested strict checking.
Host key verification failed.`

func TestClassifySSHFailure(t *testing.T) {
	cases := map[string]BootstrapErrorCode{
		"@@@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @@@": ErrHostKeyChanged,
		changedHostKey:                  ErrHostKeyChanged,
		"Host key verification failed.": ErrHostKeyUnverified,
		"No ED25519 host key is known for jump and you have requested strict checking.\r\nHost key verification failed.\r\n":                                                                                                ErrHostKeyUnverified,
		"Could not create directory '/home/dev/.ssh' (Permission denied).\r\nFailed to add the host to the list of known hosts (/home/dev/.ssh/known_hosts).\r\nchannel 0: open failed: connect failed: Connection refused": ErrDaemonNotRunning,
		"dev@box: Permission denied (publickey).":                                 ErrAuthFailed,
		"channel 0: open failed: administratively prohibited: open failed":        ErrForwardingDisabled,
		"channel 0: open failed: connect failed: Connection refused":              ErrDaemonNotRunning,
		"ssh: connect to host box port 22: Connection refused":                    ErrUnreachable,
		"ssh: Could not resolve hostname nowhere: nodename nor servname provided": ErrUnreachable,
	}
	for in, want := range cases {
		if got, ok := ClassifySSHFailure(in); !ok || got != want {
			t.Fatalf("%q: got %q", in, got)
		}
	}
	for _, unknown := range []string{
		"kex_exchange_identification: read: Connection reset",
		"Warning: Permanently added 'box' (ED25519) to the list of known hosts.",
		"Could not create directory '/home/dev/.ssh' (Permission denied).\r\nFailed to add the host to the list of known hosts (/home/dev/.ssh/known_hosts).",
	} {
		if code, ok := ClassifySSHFailure(unknown); ok {
			t.Fatalf("%q is classified as %q", unknown, code)
		}
	}
}
