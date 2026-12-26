//go:build !js && !ios && !android

// Package service runs the Kaji daemon as a per-user launchd LaunchAgent (macOS) or systemd user unit (Linux), so it starts at login or boot and restarts after a crash without the desktop app (Cindy apps/host app.cindy.host.plist and cindy-host.service).
package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Label is the launchd label, the app bundle id (nsgo.yaml) with a .daemon suffix.
const Label = "dev.yldm.kaji.daemon"

// UnitName is the systemd user unit.
const UnitName = "kaji.service"

// ErrUnsupported is returned on systems without launchd or systemd user services.
var ErrUnsupported = errors.New("running the daemon as a service needs macOS (launchd) or Linux (systemd)")

// Spec describes the service to install.
type Spec struct {
	// Binary is the kaji CLI the service runs as `<Binary> daemon run`.
	Binary string
	// Home is the Kaji home directory passed with --home.
	Home string
	// Listen is an optional --listen address.
	Listen string
	// LogPath receives the daemon's stdout and stderr; `kaji daemon logs` reads it.
	LogPath string
	// PathEnv is the explicit PATH the daemon (and the sessions it spawns) runs with.
	PathEnv string
}

// Args is the daemon command line.
func (s Spec) Args() []string {
	if s.Listen != "" {
		return []string{s.Binary, "daemon", "run", "--home", s.Home, "--listen", s.Listen, "--service-managed"}
	}
	return []string{s.Binary, "daemon", "run", "--home", s.Home, "--service-managed"}
}

// Status describes the installed service.
type Status struct {
	// Manager is "launchd" or "systemd"; empty when unsupported.
	Manager   string `json:"manager,omitempty"`
	Supported bool   `json:"supported"`
	Installed bool   `json:"installed"`
	// Loaded means launchd or systemd knows the service; Running that its process is up.
	Loaded  bool   `json:"loaded"`
	Running bool   `json:"running"`
	Path    string `json:"path,omitempty"`
}

// Manager names the service manager of goos.
func Manager(goos string) string {
	switch goos {
	case "darwin":
		return "launchd"
	case "linux":
		return "systemd"
	}
	return ""
}

// Supported reports whether this system can run the daemon as a user service.
func Supported() bool { return Manager(runtime.GOOS) != "" }

// FilePath is where the service definition lives for goos under the user's home.
func FilePath(goos, userHome string) string {
	switch goos {
	case "darwin":
		return filepath.Join(userHome, "Library", "LaunchAgents", Label+".plist")
	case "linux":
		return filepath.Join(userHome, ".config", "systemd", "user", UnitName)
	}
	return ""
}

func writeXMLText(b *strings.Builder, s string) {
	// Fast path for ASCII: escape XML metacharacters directly into b without intermediate allocations,
	// matching encoding/xml.EscapeText byte-for-byte.
	last := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x7f || (c < 0x20 && c != '\t' && c != '\n' && c != '\r') {
			// Fallback to xml.EscapeText for non-ASCII / control characters.
			if last > 0 {
				b.WriteString(s[last:i])
			} else if i > 0 {
				b.WriteString(s[:i])
			}
			var buf bytes.Buffer
			buf.Grow(len(s) - i + 8)
			_ = xml.EscapeText(&buf, []byte(s[i:]))
			b.Write(buf.Bytes())
			return
		}
		var esc string
		switch c {
		case '"':
			esc = "&#34;"
		case '\'':
			esc = "&#39;"
		case '&':
			esc = "&amp;"
		case '<':
			esc = "&lt;"
		case '>':
			esc = "&gt;"
		case '\t':
			esc = "&#x9;"
		case '\n':
			esc = "&#xA;"
		case '\r':
			esc = "&#xD;"
		default:
			continue
		}
		if i > last {
			b.WriteString(s[last:i])
		}
		b.WriteString(esc)
		last = i + 1
	}
	if last < len(s) {
		b.WriteString(s[last:])
	}
}

const (
	plistHeader = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + Label + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>`
	plistAfterBinary = `</string>
		<string>daemon</string>
		<string>run</string>
		<string>--home</string>
		<string>`
	plistListenPrefix = `</string>
		<string>--listen</string>
		<string>`
	plistMid1 = `</string>
		<string>--service-managed</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ThrottleInterval</key>
	<integer>30</integer>
	<key>ExitTimeOut</key>
	<integer>30</integer>
	<key>StandardOutPath</key>
	<string>`
	plistMid2 = `</string>
	<key>StandardErrorPath</key>
	<string>`
	plistMid3 = `</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>`
	plistFooter = `</string>
	</dict>
</dict>
</plist>
`
)

// RenderPlist renders the launchd LaunchAgent: start at login, restart only after a failed exit, at most every 30 seconds, with an explicit PATH and the daemon log as stdout and stderr. Stopping it leaves the detached terminal and agent workers running, which the next start takes up again.
func RenderPlist(s Spec) string {
	var b strings.Builder
	size := len(plistHeader) + len(plistAfterBinary) + len(plistMid1) + len(plistMid2) + len(plistMid3) + len(plistFooter) +
		len(s.Binary) + len(s.Home) + 2*len(s.LogPath) + len(s.PathEnv) + 32
	if s.Listen != "" {
		size += len(plistListenPrefix) + len(s.Listen)
	}
	b.Grow(size)
	b.WriteString(plistHeader)
	writeXMLText(&b, s.Binary)
	b.WriteString(plistAfterBinary)
	writeXMLText(&b, s.Home)
	if s.Listen != "" {
		b.WriteString(plistListenPrefix)
		writeXMLText(&b, s.Listen)
	}
	b.WriteString(plistMid1)
	writeXMLText(&b, s.LogPath)
	b.WriteString(plistMid2)
	writeXMLText(&b, s.LogPath)
	b.WriteString(plistMid3)
	writeXMLText(&b, s.PathEnv)
	b.WriteString(plistFooter)
	return b.String()
}

func firstSystemdSpecial(a string) int {
	for i := 0; i < len(a); i++ {
		switch a[i] {
		case ' ', '\t', '"', '\'', '\\', '$', '%', ';':
			return i
		}
	}
	return -1
}

// writeSystemdEscapedFrom escapes a for a quoted systemd word. command is set for ExecStart, the only place where systemd expands $ and reads $$ as one.
func writeSystemdEscapedFrom(b *strings.Builder, a string, first int, command bool) {
	last := 0
	for i := first; i < len(a); i++ {
		var esc string
		switch a[i] {
		case '\\':
			esc = `\\`
		case '"':
			esc = `\"`
		case '$':
			if !command {
				continue
			}
			esc = `$$`
		case '%':
			esc = `%%`
		default:
			continue
		}
		if i > last {
			b.WriteString(a[last:i])
		}
		b.WriteString(esc)
		last = i + 1
	}
	if last < len(a) {
		b.WriteString(a[last:])
	}
}

func writeSystemdQuoted(b *strings.Builder, a string) {
	if a == "" {
		b.WriteString(`""`)
		return
	}
	first := firstSystemdSpecial(a)
	if first < 0 {
		b.WriteString(a)
		return
	}
	b.WriteByte('"')
	writeSystemdEscapedFrom(b, a, first, true)
	b.WriteByte('"')
}

// systemdQuote quotes one ExecStart argument when it holds characters systemd would split or expand.
func systemdQuote(a string) string {
	if a == "" {
		return `""`
	}
	first := firstSystemdSpecial(a)
	if first < 0 {
		return a
	}
	var b strings.Builder
	b.Grow(len(a) + 4)
	b.WriteByte('"')
	writeSystemdEscapedFrom(&b, a, first, true)
	b.WriteByte('"')
	return b.String()
}

const (
	unitHeader = `[Unit]
Description=Kaji daemon
After=network-online.target
StartLimitIntervalSec=0

[Service]
Type=simple
ExecStart=`
	unitEnvPrefix = "\nEnvironment="
	unitMid       = `
Restart=on-failure
RestartSec=30
TimeoutStopSec=30
KillMode=process
StandardOutput=append:`
	unitErrPrefix = "\nStandardError=append:"
	unitFooter    = `

[Install]
WantedBy=default.target
`
)

// RenderUnit renders the systemd user unit: start after the network, restart on failure every 30 seconds without a start limit, with an explicit PATH and the daemon log as stdout and stderr. One unit per user keeps a single daemon per Kaji home, which the daemon's own instance lock also enforces.
func RenderUnit(s Spec) string {
	var b strings.Builder
	size := len(unitHeader) + len(" daemon run --home ") + len(" --service-managed") +
		len(unitEnvPrefix) + len("PATH=") + len(unitMid) + len(unitErrPrefix) + len(unitFooter) +
		len(s.Binary) + len(s.Home) + 2*len(s.LogPath) + len(s.PathEnv) + 16
	if s.Listen != "" {
		size += len(" --listen ") + len(s.Listen)
	}
	b.Grow(size)
	b.WriteString(unitHeader)
	writeSystemdQuoted(&b, s.Binary)
	b.WriteString(" daemon run --home ")
	writeSystemdQuoted(&b, s.Home)
	if s.Listen != "" {
		b.WriteString(" --listen ")
		writeSystemdQuoted(&b, s.Listen)
	}
	b.WriteString(" --service-managed")
	b.WriteString(unitEnvPrefix)
	if first := firstSystemdSpecial(s.PathEnv); first < 0 {
		b.WriteString("PATH=")
		b.WriteString(s.PathEnv)
	} else {
		b.WriteString(`"PATH=`)
		writeSystemdEscapedFrom(&b, s.PathEnv, first, false)
		b.WriteByte('"')
	}
	b.WriteString(unitMid)
	b.WriteString(s.LogPath)
	b.WriteString(unitErrPrefix)
	b.WriteString(s.LogPath)
	b.WriteString(unitFooter)
	return b.String()
}

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text == "" {
			text = err.Error()
		}
		return text, fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), text)
	}
	return text, nil
}

func launchdDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

// Install writes the service definition and (re)loads it, which starts the daemon.
func Install(s Spec) (Status, error) {
	goos := runtime.GOOS
	if Manager(goos) == "" {
		return Status{}, ErrUnsupported
	}
	if strings.TrimSpace(s.Binary) == "" {
		return Status{}, errors.New("no kaji executable to run as a service")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Status{}, err
	}
	path := FilePath(goos, home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Status{}, err
	}
	content := RenderUnit(s)
	if goos == "darwin" {
		content = RenderPlist(s)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return Status{}, err
	}
	if goos == "darwin" {
		// bootout first so a changed definition replaces the loaded one.
		_, _ = run("launchctl", "bootout", launchdDomain()+"/"+Label)
		if _, err := run("launchctl", "bootstrap", launchdDomain(), path); err != nil {
			return GetStatus(), err
		}
	} else {
		if _, err := run("systemctl", "--user", "daemon-reload"); err != nil {
			return GetStatus(), err
		}
		if _, err := run("systemctl", "--user", "enable", UnitName); err != nil {
			return GetStatus(), err
		}
		if _, err := run("systemctl", "--user", "restart", UnitName); err != nil {
			return GetStatus(), err
		}
	}
	return GetStatus(), nil
}

// Uninstall stops the service and removes its definition.
func Uninstall() (Status, error) {
	goos := runtime.GOOS
	if Manager(goos) == "" {
		return Status{}, ErrUnsupported
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Status{}, err
	}
	path := FilePath(goos, home)
	if goos == "darwin" {
		_, _ = run("launchctl", "bootout", launchdDomain()+"/"+Label)
	} else {
		_, _ = run("systemctl", "--user", "disable", "--now", UnitName)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return GetStatus(), err
	}
	if goos == "linux" {
		_, _ = run("systemctl", "--user", "daemon-reload")
	}
	return GetStatus(), nil
}

// GetStatus reads whether the service is installed, loaded and running.
func GetStatus() Status {
	goos := runtime.GOOS
	mgr := Manager(goos)
	st := Status{Manager: mgr, Supported: mgr != ""}
	if !st.Supported {
		return st
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return st
	}
	st.Path = FilePath(goos, home)
	if _, err := os.Stat(st.Path); err == nil {
		st.Installed = true
	}
	if goos == "darwin" {
		out, err := run("launchctl", "print", launchdDomain()+"/"+Label)
		st.Loaded = err == nil
		st.Running = st.Loaded && strings.Contains(out, "state = running")
	} else {
		out, _ := run("systemctl", "--user", "is-enabled", UnitName)
		st.Loaded = strings.TrimSpace(out) == "enabled"
		out, _ = run("systemctl", "--user", "is-active", UnitName)
		st.Running = strings.TrimSpace(out) == "active"
	}
	return st
}

// LingerHint is printed after a systemd install: without lingering, user services stop at logout and do not start at boot.
const LingerHint = "To keep the daemon running after logout and start it at boot, run: loginctl enable-linger $USER"
