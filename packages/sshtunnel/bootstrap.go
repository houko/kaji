package sshtunnel

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// bootstrapScript installs, verifies and starts kaji on a remote host; it is streamed to `bash -s` over the SSH channel, so it needs no temp file and works through ProxyJump (Cindy bootstrap-script.ts).
//
//go:embed bootstrap.sh
var bootstrapScript string

// BootstrapErrorCode classifies why a remote host could not be set up, so the UI can explain it (Orca ssh-host-server-setup-failure.ts).
type BootstrapErrorCode string

const (
	ErrUnsupportedPlatform  BootstrapErrorCode = "unsupported_platform"
	ErrNoBinaryForPlatform  BootstrapErrorCode = "no_binary_for_platform"
	ErrReleaseUnavailable   BootstrapErrorCode = "release_unavailable"
	ErrNoDownloader         BootstrapErrorCode = "no_downloader"
	ErrDownloadFailed       BootstrapErrorCode = "download_failed"
	ErrChecksumMismatch     BootstrapErrorCode = "checksum_mismatch"
	ErrInstallFailed        BootstrapErrorCode = "install_failed"
	ErrStopFailed           BootstrapErrorCode = "stop_failed"
	ErrStartFailed          BootstrapErrorCode = "start_failed"
	ErrNotManaged           BootstrapErrorCode = "not_managed"
	ErrHostKeyChanged       BootstrapErrorCode = "host_key_changed"
	ErrHostKeyUnverified    BootstrapErrorCode = "host_key_unverified"
	ErrAuthFailed           BootstrapErrorCode = "auth_failed"
	ErrUnreachable          BootstrapErrorCode = "unreachable"
	ErrForwardingDisabled   BootstrapErrorCode = "forwarding_disabled"
	ErrDaemonNotRunning     BootstrapErrorCode = "daemon_not_running"
	ErrSSHFailed            BootstrapErrorCode = "ssh_failed"
	ErrSessionsBlockUpdate  BootstrapErrorCode = "sessions_block_update"
	ErrDaemonNewer          BootstrapErrorCode = "daemon_newer"
	ErrBootstrapUnsupported BootstrapErrorCode = "unsupported_client"
)

// BootstrapError is a typed SSH setup failure.
type BootstrapError struct {
	Code   BootstrapErrorCode
	Detail string
}

func (e *BootstrapError) Error() string {
	msg := bootstrapErrorText[e.Code]
	if msg == "" {
		msg = string(e.Code)
	}
	if e.Detail != "" {
		return msg + ": " + e.Detail
	}
	return msg
}

var bootstrapErrorText = map[BootstrapErrorCode]string{
	ErrUnsupportedPlatform:  "the host's OS or CPU is not supported",
	ErrNoBinaryForPlatform:  "no kaji binary for the host's platform (set remote_install.url_template in config.yaml, or run setup from a machine of the same OS and CPU)",
	ErrReleaseUnavailable:   "could not get the official kaji release for the host (check this machine's connection, or set remote_install.url_template in config.yaml)",
	ErrNoDownloader:         "the host cannot download kaji",
	ErrDownloadFailed:       "downloading kaji on the host failed",
	ErrChecksumMismatch:     "the kaji binary failed its checksum",
	ErrInstallFailed:        "installing kaji on the host failed",
	ErrStopFailed:           "the daemon running on the host did not stop",
	ErrStartFailed:          "the daemon did not start on the host",
	ErrNotManaged:           "the daemon on the host was not installed over SSH, or its version changed meanwhile",
	ErrHostKeyChanged:       "the host key changed; remove the old key from known_hosts if the change is expected",
	ErrHostKeyUnverified:    "ssh could not verify the key of the host, or of a jump host on the way; connect once with ssh in a terminal to see why",
	ErrAuthFailed:           "SSH authentication failed; add the key to ssh-agent or your SSH config",
	ErrUnreachable:          "the host is unreachable",
	ErrForwardingDisabled:   "the host's sshd forbids TCP forwarding (AllowTcpForwarding)",
	ErrDaemonNotRunning:     "Kaji is not running on the host",
	ErrSSHFailed:            "ssh failed",
	ErrSessionsBlockUpdate:  "the host runs work an update would interrupt, so its daemon was not updated",
	ErrDaemonNewer:          "the host has a newer kaji than this machine; update kaji on this machine first, or go back to the older version with `host install --downgrade`",
	ErrBootstrapUnsupported: "SSH host setup needs the desktop app",
}

// ClassifySSHFailure maps the ssh client's stderr to a typed failure; ok is false when it names no known cause.
func ClassifySSHFailure(stderr string) (BootstrapErrorCode, bool) {
	s := strings.ToLower(withoutKnownHostsNotices(stderr))
	switch {
	case strings.Contains(s, "remote host identification has changed"):
		return ErrHostKeyChanged, true
	case strings.Contains(s, "host key verification failed"):
		return ErrHostKeyUnverified, true
	case strings.Contains(s, "permission denied"):
		return ErrAuthFailed, true
	case strings.Contains(s, "administratively prohibited"):
		return ErrForwardingDisabled, true
	case strings.Contains(s, "open failed") && (strings.Contains(s, "connection refused") || strings.Contains(s, "connect failed")):
		return ErrDaemonNotRunning, true
	case strings.Contains(s, "could not resolve hostname") || strings.Contains(s, "connection timed out") || strings.Contains(s, "no route to host") || strings.Contains(s, "connection refused") || strings.Contains(s, "operation timed out"):
		return ErrUnreachable, true
	}
	return "", false
}

// withoutKnownHostsNotices drops what ssh says about recording a new host's key, whether it could or not: it connects all the same, so none of it is why a connection failed.
func withoutKnownHostsNotices(stderr string) string {
	var kept strings.Builder
	for line := range strings.Lines(stderr) {
		s := strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(s, "warning: permanently added ") || strings.HasPrefix(s, "failed to add the host to the list of known hosts") || strings.HasPrefix(s, "could not create directory ") {
			continue
		}
		kept.WriteString(line)
	}
	return strings.TrimSpace(kept.String())
}

// Platform is a host's OS and CPU in Go's GOOS/GOARCH names.
type Platform struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

func (p Platform) String() string { return p.OS + "/" + p.Arch }

// PlatformFromUname maps `uname -sm` output to a Platform kaji is built for (Orca ssh-remote-platform-detection.ts).
func PlatformFromUname(uname string) (Platform, error) {
	f := strings.Fields(uname)
	if len(f) < 2 {
		return Platform{}, &BootstrapError{Code: ErrUnsupportedPlatform, Detail: strings.TrimSpace(uname)}
	}
	var p Platform
	switch f[0] {
	case "Linux":
		p.OS = "linux"
	case "Darwin":
		p.OS = "darwin"
	}
	switch f[len(f)-1] {
	case "x86_64", "amd64":
		p.Arch = "amd64"
	case "aarch64", "arm64":
		p.Arch = "arm64"
	}
	if p.OS == "" || p.Arch == "" {
		return Platform{}, &BootstrapError{Code: ErrUnsupportedPlatform, Detail: strings.TrimSpace(uname)}
	}
	return p, nil
}

// ExpandInstallTemplate fills {version}, {os} and {arch} in a remote_install URL template.
func ExpandInstallTemplate(tmpl, version string, p Platform) string {
	return strings.NewReplacer("{version}", version, "{os}", p.OS, "{arch}", p.Arch).Replace(tmpl)
}

// Probe markers delimit the sections of the probe output, so login banners and shell noise around them are ignored.
const (
	probeUname   = "__KAJI_PROBE_UNAME__"
	probeVersion = "__KAJI_PROBE_VERSION__"
	probeSHA     = "__KAJI_PROBE_SHA256__"
	probeStatus  = "__KAJI_PROBE_STATUS__"
	probeBusy    = "__KAJI_PROBE_BUSY__"
	probeHome    = "__KAJI_PROBE_HOME__"
	probeEnd     = "__KAJI_PROBE_END__"
)

// probeScript reports the platform, the installed kaji and its daemon without changing anything; it runs in `sh -s` so the login shell's syntax does not matter.
const probeScript = `bin="$HOME/.kaji/bin/kaji"
echo ` + probeUname + `
uname -sm
echo ` + probeVersion + `
[ -x "$bin" ] && KAJI_NO_FORWARD=1 "$bin" version --json 2>/dev/null
echo
echo ` + probeSHA + `
if [ -x "$bin" ]; then
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$bin" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$bin" | awk '{print $1}'
  fi
fi
echo ` + probeStatus + `
[ -x "$bin" ] && "$bin" daemon status --json 2>/dev/null
echo
echo ` + probeBusy + `
[ -x "$bin" ] && "$bin" daemon busy --json 2>/dev/null
echo
echo ` + probeEnd + `
`

// ProbeResult describes a remote host before setup.
type ProbeResult struct {
	Uname     string   `json:"uname"`
	Platform  Platform `json:"platform"`
	Installed bool     `json:"installed"`
	Version   string   `json:"version,omitempty"`
	SHA256    string   `json:"sha256,omitempty"`
	// Home is the Kaji home of the kaji that ProbeDaemon found. Probe leaves it empty.
	Home string `json:"home,omitempty"`
	// Daemon state from `kaji daemon status --json` on the host.
	DaemonRunning   bool   `json:"daemonRunning"`
	DaemonHealthy   bool   `json:"daemonHealthy"`
	ServiceManaged  bool   `json:"serviceManaged"`
	DesktopManaged  bool   `json:"desktopManaged"`
	DaemonVersion   string `json:"daemonVersion,omitempty"`
	RunningSessions int    `json:"runningSessions"`
	Terminals       int    `json:"terminals"`
	// Busy is the daemon's own report of the work a restart would cut short, from `kaji daemon busy --json`; nil when it gave none.
	Busy *BusyReport `json:"busy,omitempty"`
}

// BusyReport is the part of protocol.DaemonBusy that setup reads.
type BusyReport struct {
	Busy    bool     `json:"busy"`
	Reasons []string `json:"reasons,omitempty"`
}

// BlockingWork names the work a restart of the remote daemon would cut short, "" for none. Turns in worker processes and terminals go on without the daemon and do not count; a daemon that reports no busy state is taken to keep nothing alive.
func (r ProbeResult) BlockingWork() string {
	switch {
	case r.Busy != nil && !r.Busy.Busy:
		return ""
	case r.Busy != nil:
		return strings.Join(r.Busy.Reasons, ", ")
	case r.RunningSessions > 0 || r.Terminals > 0:
		return fmt.Sprintf("%d running sessions, %d terminals", r.RunningSessions, r.Terminals)
	}
	return ""
}

// ParseProbeOutput reads the marker-delimited probe output.
func ParseProbeOutput(out string) (ProbeResult, error) {
	const (
		secNone = iota
		secUname
		secVersion
		secSHA
		secStatus
		secBusy
		secHome
	)
	cur := secNone
	ended := false
	var (
		unameLine  string
		hasUname   bool
		shaLine    string
		hasSHA     bool
		homeLine   string
		hasHome    bool
		verSingle  string
		verBuf     strings.Builder
		statSingle string
		statBuf    strings.Builder
		busySingle string
		busyBuf    strings.Builder
	)
	appendSection := func(single *string, buf *strings.Builder, line string) {
		if buf.Len() > 0 {
			buf.WriteByte('\n')
			buf.WriteString(line)
			return
		}
		if *single == "" {
			*single = line
			return
		}
		buf.Grow(len(*single) + 1 + len(line))
		buf.WriteString(*single)
		buf.WriteByte('\n')
		buf.WriteString(line)
	}
	sectionString := func(single string, buf *strings.Builder) string {
		if buf.Len() > 0 {
			return buf.String()
		}
		return single
	}
	for rest := out; len(rest) > 0; {
		var line string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = ""
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if len(line) >= len(probeEnd) && line[0] == '_' {
			switch line {
			case probeUname:
				cur = secUname
				continue
			case probeVersion:
				cur = secVersion
				continue
			case probeSHA:
				cur = secSHA
				continue
			case probeStatus:
				cur = secStatus
				continue
			case probeBusy:
				cur = secBusy
				continue
			case probeHome:
				cur = secHome
				continue
			case probeEnd:
				ended = true
				cur = secNone
				continue
			}
		}
		if cur == secNone || strings.TrimSpace(line) == "" {
			continue
		}
		switch cur {
		case secUname:
			if !hasUname {
				unameLine = line
				hasUname = true
			}
		case secVersion:
			appendSection(&verSingle, &verBuf, line)
		case secSHA:
			if !hasSHA {
				shaLine = line
				hasSHA = true
			}
		case secStatus:
			appendSection(&statSingle, &statBuf, line)
		case secBusy:
			appendSection(&busySingle, &busyBuf, line)
		case secHome:
			if !hasHome {
				homeLine = line
				hasHome = true
			}
		}
	}
	if !ended || !hasUname {
		return ProbeResult{}, &BootstrapError{Code: ErrSSHFailed, Detail: "the host did not answer the probe"}
	}
	var r ProbeResult
	r.Uname = strings.TrimSpace(unameLine)
	p, err := PlatformFromUname(r.Uname)
	if err != nil {
		return ProbeResult{Uname: r.Uname}, err
	}
	r.Platform = p
	if v := sectionString(verSingle, &verBuf); v != "" {
		var info struct {
			Version string `json:"version"`
		}
		if json.Unmarshal([]byte(v), &info) == nil && info.Version != "" {
			r.Installed, r.Version = true, info.Version
		}
	}
	if hasHome {
		r.Home = homeLine
	}
	if hasSHA {
		r.SHA256 = strings.ToLower(strings.TrimSpace(shaLine))
	}
	if st := sectionString(statSingle, &statBuf); st != "" {
		var status struct {
			Process struct {
				Running        bool `json:"running"`
				Healthy        bool `json:"healthy"`
				ServiceManaged bool `json:"serviceManaged"`
				DesktopManaged bool `json:"desktopManaged"`
			} `json:"process"`
			RPC struct {
				Version         string `json:"version"`
				RunningSessions int    `json:"runningSessions"`
				Terminals       int    `json:"terminals"`
			} `json:"rpc"`
		}
		if json.Unmarshal([]byte(st), &status) == nil {
			r.DaemonRunning = status.Process.Running
			r.DaemonHealthy = status.Process.Healthy
			r.ServiceManaged = status.Process.ServiceManaged
			r.DesktopManaged = status.Process.DesktopManaged
			r.DaemonVersion = status.RPC.Version
			r.RunningSessions = status.RPC.RunningSessions
			r.Terminals = status.RPC.Terminals
		}
	}
	if b := sectionString(busySingle, &busyBuf); b != "" {
		var busy BusyReport
		if json.Unmarshal([]byte(b), &busy) == nil {
			r.Busy = &busy
		}
	}
	return r, nil
}

// BootstrapEvent is one line of installer output: a progress step, "installing" once setup starts to change the host, the final READY, a typed ERROR, or a relayed log line.
type BootstrapEvent struct {
	Kind    string             `json:"kind"` // "progress" | "installing" | "ready" | "error" | "log"
	Message string             `json:"message"`
	Code    BootstrapErrorCode `json:"code,omitempty"`
}

// ParseBootstrapLine reads one installer output line.
func ParseBootstrapLine(line string) BootstrapEvent {
	line = strings.TrimRight(line, "\r")
	head, rest, _ := strings.Cut(line, " ")
	switch head {
	case "PROGRESS":
		return BootstrapEvent{Kind: "progress", Message: rest}
	case "READY":
		return BootstrapEvent{Kind: "ready", Message: rest}
	case "ERROR":
		code, detail, _ := strings.Cut(rest, " ")
		return BootstrapEvent{Kind: "error", Code: BootstrapErrorCode(code), Message: detail}
	}
	return BootstrapEvent{Kind: "log", Message: line}
}

// InstallSource says how the installer gets the kaji binary.
type InstallSource string

const (
	// SourceStdin streams this machine's kaji binary to the host after the script.
	SourceStdin InstallSource = "stdin"
	// SourceURL downloads it on the host from remote_install.url_template.
	SourceURL InstallSource = "url"
	// SourceRelease has this machine download and verify the official release for the host's platform; Bootstrap then streams it like SourceStdin.
	SourceRelease InstallSource = "release"
	// SourceNone keeps the binary already installed for the version.
	SourceNone InstallSource = "none"
)

// LocalBinary is a kaji CLI on this machine, streamable to hosts of its platform.
type LocalBinary struct {
	Path     string
	Platform Platform
	Version  string
	SHA256   string
	Size     int64
}

// BootstrapOptions configures one host setup.
type BootstrapOptions struct {
	Target Target
	// Version is the kaji version to run on the host.
	Version string
	// Local is this machine's CLI; nil or another platform falls back to the URL templates, then Release.
	Local *LocalBinary
	// URLTemplate and ChecksumURLTemplate are DaemonConfig.RemoteInstall.
	URLTemplate         string
	ChecksumURLTemplate string
	// Release downloads the official CLI of Version for a platform to this machine and verifies it; nil offers no release.
	Release func(context.Context, Platform) (*LocalBinary, error)
	// Service runs the remote daemon as a launchd/systemd user service.
	Service bool
	// Force updates a daemon even when that interrupts the work it runs.
	Force bool
	// Downgrade reports whether replacing kaji of version from with version to goes back to an older build, which setup refuses with ErrDaemonNewer (backendrelease.Downgrade; that package imports this one). Nil lets setup install an older build.
	Downgrade func(from, to string) bool
	// UpdateFrom limits setup to updating the daemon it installed earlier, as long as that daemon still runs this version; anything else fails with ErrNotManaged and leaves the host alone. Empty sets up any host.
	UpdateFrom string
}

// InstallPlan is what Bootstrap will do on a probed host.
type InstallPlan struct {
	Source InstallSource
	// URL and ChecksumURL are set for SourceURL.
	URL         string
	ChecksumURL string
	// Restart stops a running daemon of another version before starting the new one.
	Restart bool
	// Force stops it whatever it runs.
	Force bool
	// RollBackTo is the version to start again when the new one does not come up, "" for none.
	RollBackTo string
	// UpToDate means the host already runs this version healthily; nothing is installed.
	UpToDate bool
	// Service runs the daemon as a user service: when asked, or when the host already does, since setup never takes a service away.
	Service bool
}

// PlanInstall decides how to bring a probed host to opts.Version, in the reviewer-ordered sources: the local binary when the platform matches, then the configured URL templates, then the official release, else a typed no_binary_for_platform error.
func PlanInstall(probe ProbeResult, opts BootstrapOptions) (InstallPlan, error) {
	if opts.UpdateFrom != "" && (!probe.Installed || !probe.DaemonRunning || !probe.DaemonHealthy || probe.DesktopManaged || probe.DaemonVersion != opts.UpdateFrom) {
		return InstallPlan{}, &BootstrapError{Code: ErrNotManaged}
	}
	// The running daemon may be another build than the installed one; without it, the installed one last used the host's data.
	if current := cmp.Or(probe.DaemonVersion, probe.Version); opts.Downgrade != nil && opts.Downgrade(current, opts.Version) {
		return InstallPlan{}, &BootstrapError{Code: ErrDaemonNewer, Detail: current + " > " + opts.Version}
	}
	sameBinary := probe.Installed && probe.Version == opts.Version
	if sameBinary && opts.Local != nil && opts.Local.Platform == probe.Platform && opts.Local.SHA256 != "" && probe.SHA256 != "" && probe.SHA256 != opts.Local.SHA256 {
		// Same version string, different build (development binaries): replace it like an update.
		sameBinary = false
	}
	service := opts.Service || probe.ServiceManaged
	running := probe.DaemonRunning && probe.DaemonHealthy
	if sameBinary && running && probe.DaemonVersion == opts.Version && probe.ServiceManaged == service {
		return InstallPlan{Source: SourceNone, UpToDate: true, Service: service}, nil
	}
	outdated := running && (!sameBinary || (probe.DaemonVersion != "" && probe.DaemonVersion != opts.Version))
	restart := outdated || (running && probe.ServiceManaged != service)
	if work := probe.BlockingWork(); restart && work != "" && !opts.Force {
		return InstallPlan{}, &BootstrapError{Code: ErrSessionsBlockUpdate, Detail: work}
	}
	plan := InstallPlan{Restart: restart, Force: opts.Force, Service: service}
	if restart && probe.DaemonVersion != opts.Version {
		plan.RollBackTo = probe.DaemonVersion
	}
	switch {
	case sameBinary:
		plan.Source = SourceNone
	case opts.Local != nil && opts.Local.Platform == probe.Platform && opts.Local.Path != "":
		plan.Source = SourceStdin
	case strings.TrimSpace(opts.URLTemplate) != "":
		plan.Source = SourceURL
		plan.URL = ExpandInstallTemplate(strings.TrimSpace(opts.URLTemplate), opts.Version, probe.Platform)
		if c := strings.TrimSpace(opts.ChecksumURLTemplate); c != "" {
			plan.ChecksumURL = ExpandInstallTemplate(c, opts.Version, probe.Platform)
		}
	case opts.Release != nil:
		plan.Source = SourceRelease
	default:
		return InstallPlan{}, &BootstrapError{Code: ErrNoBinaryForPlatform, Detail: probe.Platform.String()}
	}
	return plan, nil
}

// installArgs are the bootstrap script's positional arguments for a plan.
func installArgs(plan InstallPlan, opts BootstrapOptions, daemonPort int) []string {
	arg1, arg2 := "", ""
	switch plan.Source {
	case SourceStdin:
		arg1, arg2 = fmt.Sprint(opts.Local.Size), opts.Local.SHA256
	case SourceURL:
		arg1, arg2 = plan.URL, plan.ChecksumURL
	}
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	restart := flag(plan.Restart)
	if plan.Restart && plan.Force {
		restart = "force"
	}
	return []string{opts.Version, fmt.Sprint(daemonPort), string(plan.Source), arg1, arg2, flag(plan.Service), restart, plan.RollBackTo}
}

// isPlainPOSIXWord reports whether s is non-empty and consists only of characters that syntax.Quote(..., syntax.LangPOSIX) leaves unquoted.
func isPlainPOSIXWord(s string) bool {
	if len(s) == 0 {
		return false
	}
	// Leading '~' triggers tilde expansion in POSIX sh, so let syntax.Quote handle it.
	if s[0] == '~' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '-', '_', '.', '/', ':', '@', '+', ',', '%':
			continue
		default:
			return false
		}
	}
	return true
}

// installCommand is the remote command line that runs the streamed script with args, each quoted as one POSIX shell word because the remote login shell is unknown.
func installCommand(args []string) (string, error) {
	const prefix = "bash -s --"
	size := len(prefix)
	for _, a := range args {
		size += 1 + len(a)
	}
	var b strings.Builder
	b.Grow(size)
	b.WriteString(prefix)
	for _, a := range args {
		b.WriteByte(' ')
		if isPlainPOSIXWord(a) {
			b.WriteString(a)
			continue
		}
		q, err := syntax.Quote(a, syntax.LangPOSIX)
		if err != nil {
			return "", fmt.Errorf("install argument %q: %w", a, err)
		}
		b.WriteString(q)
	}
	return b.String(), nil
}

// sshArgs builds the ssh arguments for a bootstrap command.
func (t Target) sshArgs(remoteCommand string) ([]string, error) {
	t, err := t.Normalize()
	if err != nil {
		return nil, err
	}
	args := t.connectOptions("15")
	if t.SSHPort != 0 {
		args = append(args, "-p", fmt.Sprint(t.SSHPort))
	}
	return append(args, t.Host, remoteCommand), nil
}
