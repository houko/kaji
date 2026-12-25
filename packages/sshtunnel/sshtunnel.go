// Package sshtunnel reaches an already running remote Kaji daemon over SSH, as Paseo's desktop app does (packages/desktop/src/daemon/ssh-proxy.ts and packages/protocol ssh-transport): a loopback listener accepts each WebSocket connection and pipes it through `ssh -W 127.0.0.1:<daemonPort> <host>`, so no remote port is opened and the system ssh client's keys, session and config apply.
package sshtunnel

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// DefaultDaemonPort is the remote daemon port when none is given.
const DefaultDaemonPort = 6767

// Target identifies a remote daemon reachable over SSH.
type Target struct {
	Host       string // [user@]host as passed to ssh
	SSHPort    int    // 0 uses ssh's default or config
	DaemonPort int    // 0 uses DefaultDaemonPort
}

// ValidateHost rejects empty hosts, whitespace and leading dashes (which ssh would read as options).
func ValidateHost(host string) (string, error) {
	h := strings.TrimSpace(host)
	if h == "" {
		return "", errors.New("SSH host is required")
	}
	if strings.HasPrefix(h, "-") || strings.IndexFunc(h, unicode.IsSpace) >= 0 {
		return "", errors.New("SSH host is invalid")
	}
	return h, nil
}

// ValidatePort checks a TCP port.
func ValidatePort(port int, label string) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("%s must be between 1 and 65535", label)
	}
	return nil
}

// Normalize validates a target and fills in the default daemon port.
func (t Target) Normalize() (Target, error) {
	h, err := ValidateHost(t.Host)
	if err != nil {
		return t, err
	}
	t.Host = h
	if t.SSHPort != 0 {
		if err := ValidatePort(t.SSHPort, "SSH port"); err != nil {
			return t, err
		}
	}
	if t.DaemonPort == 0 {
		t.DaemonPort = DefaultDaemonPort
	}
	if err := ValidatePort(t.DaemonPort, "Daemon port"); err != nil {
		return t, err
	}
	return t, nil
}

// connectOptions are the ssh options every connection to a host shares: non-interactive, trust-on-first-use host keys (a changed key still fails hard), no forwardings of the user's own. As nobody can answer ssh's question about an unknown key, ssh would refuse a new host without accept-new.
func connectOptions(timeoutSeconds string) []string {
	return []string{
		"-T",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=" + timeoutSeconds,
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "ClearAllForwardings=yes",
	}
}

// Args builds the ssh arguments for one stdio-forwarded connection to the daemon.
func (t Target) Args() ([]string, error) {
	t, err := t.Normalize()
	if err != nil {
		return nil, err
	}
	args := append(connectOptions("10"), "-o", "ExitOnForwardFailure=yes")
	if t.SSHPort != 0 {
		args = append(args, "-p", strconv.Itoa(t.SSHPort))
	}
	return append(args, "-W", "127.0.0.1:"+strconv.Itoa(t.DaemonPort), t.Host), nil
}

// ParseURI reads an `ssh://[user@]host[:port][?daemonPort=N]` target; a bare `[user@]host` is accepted too.
func ParseURI(raw string) (Target, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "ssh://") {
		h, err := ValidateHost(raw)
		if err != nil {
			return Target{}, err
		}
		return Target{Host: h, DaemonPort: DefaultDaemonPort}, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Target{}, fmt.Errorf("invalid SSH host URI: %w", err)
	}
	if _, hasPass := u.User.Password(); hasPass || (u.Path != "" && u.Path != "/") || u.Fragment != "" {
		return Target{}, errors.New("invalid SSH host URI")
	}
	for k := range u.Query() {
		if k != "daemonPort" {
			return Target{}, fmt.Errorf("unsupported SSH host option: %s", k)
		}
	}
	host, err := ValidateHost(u.Hostname())
	if err != nil {
		return Target{}, err
	}
	if name := u.User.Username(); name != "" {
		host = name + "@" + host
	}
	t := Target{Host: host, DaemonPort: DefaultDaemonPort}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || ValidatePort(n, "SSH port") != nil {
			return Target{}, errors.New("SSH port must be between 1 and 65535")
		}
		t.SSHPort = n
	}
	if dp := u.Query()["daemonPort"]; len(dp) > 0 {
		if len(dp) > 1 {
			return Target{}, errors.New("daemonPort may only be specified once")
		}
		n, err := strconv.Atoi(dp[0])
		if err != nil || ValidatePort(n, "Daemon port") != nil {
			return Target{}, errors.New("Daemon port must be between 1 and 65535")
		}
		t.DaemonPort = n
	}
	return t, nil
}

// URI serializes a target back to the form ParseURI reads.
func (t Target) URI() string {
	host := t.Host
	user := ""
	if at := strings.LastIndexByte(host, '@'); at >= 0 {
		user, host = host[:at], host[at+1:]
	}
	bracket := strings.IndexByte(host, ':') >= 0
	if bracket {
		host = strings.Trim(host, "[]")
	}
	var b strings.Builder
	b.Grow(len(t.Host) + 32)
	b.WriteString("ssh://")
	if user != "" {
		b.WriteString(url.PathEscape(user))
		b.WriteByte('@')
	}
	if bracket {
		b.WriteByte('[')
		b.WriteString(host)
		b.WriteByte(']')
	} else {
		b.WriteString(host)
	}
	var numBuf [16]byte
	if t.SSHPort != 0 {
		b.WriteByte(':')
		b.Write(strconv.AppendInt(numBuf[:0], int64(t.SSHPort), 10))
	}
	if t.DaemonPort != 0 && t.DaemonPort != DefaultDaemonPort {
		b.WriteString("?daemonPort=")
		b.Write(strconv.AppendInt(numBuf[:0], int64(t.DaemonPort), 10))
	}
	return b.String()
}
