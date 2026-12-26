// Package sshtunnel reaches an already running remote Kaji daemon over SSH, as Paseo's desktop app does (packages/desktop/src/daemon/ssh-proxy.ts and packages/protocol ssh-transport): a loopback listener accepts each WebSocket connection and pipes it through `ssh -W 127.0.0.1:<daemonPort> <host>`, so no remote port is opened and the system ssh client's keys, session and config apply.
package sshtunnel

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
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
	// IdentityFile and KnownHostsFile are absolute paths on the machine that runs ssh. A host with both, such as a cloud node, is reached with exactly that key and must present a host key listed there; the user's own keys and known hosts play no part.
	IdentityFile   string
	KnownHostsFile string
}

// validateKeyPath accepts a path that ssh reads back unchanged from a quoted option: ssh expands % and $ in it, and a quote ends it.
func validateKeyPath(path, label string) error {
	if path == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%s must be an absolute path", label)
	}
	if strings.ContainsAny(path, "\"%$") || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s contains a character that ssh would interpret", label)
	}
	return nil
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
	if (t.IdentityFile == "") != (t.KnownHostsFile == "") {
		return t, errors.New("identityFile and knownHostsFile must be given together")
	}
	if err := validateKeyPath(t.IdentityFile, "identityFile"); err != nil {
		return t, err
	}
	if err := validateKeyPath(t.KnownHostsFile, "knownHostsFile"); err != nil {
		return t, err
	}
	if t.DaemonPort == 0 {
		t.DaemonPort = DefaultDaemonPort
	}
	if err := ValidatePort(t.DaemonPort, "Daemon port"); err != nil {
		return t, err
	}
	return t, nil
}

// connectOptions are the ssh options every connection to a host shares: non-interactive, trust-on-first-use host keys (a changed key still fails hard), no forwardings of the user's own. As nobody can answer ssh's question about an unknown key, ssh would refuse a new host without accept-new. A target with its own known hosts file is never trusted on first use.
func (t Target) connectOptions(timeoutSeconds string) []string {
	hostKeys := "accept-new"
	if t.KnownHostsFile != "" {
		hostKeys = "yes"
	}
	opts := []string{
		"-T",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=" + timeoutSeconds,
		"-o", "StrictHostKeyChecking=" + hostKeys,
		"-o", "ClearAllForwardings=yes",
	}
	if t.KnownHostsFile != "" {
		opts = append(opts,
			"-o", "UserKnownHostsFile="+quoteKeyPath(t.KnownHostsFile),
			"-o", "GlobalKnownHostsFile=/dev/null",
			"-o", "UpdateHostKeys=no",
			"-o", "IdentityFile="+quoteKeyPath(t.IdentityFile),
			"-o", "IdentitiesOnly=yes",
			"-o", "IdentityAgent=none",
			"-o", "ForwardAgent=no",
		)
	}
	return opts
}

// quoteKeyPath quotes a validated path for ssh's option parser, which splits at spaces and treats a backslash as an escape.
func quoteKeyPath(path string) string { return `"` + filepath.ToSlash(path) + `"` }

// Args builds the ssh arguments for one stdio-forwarded connection to the daemon.
func (t Target) Args() ([]string, error) {
	t, err := t.Normalize()
	if err != nil {
		return nil, err
	}
	args := append(t.connectOptions("10"), "-o", "ExitOnForwardFailure=yes")
	if t.SSHPort != 0 {
		args = append(args, "-p", strconv.Itoa(t.SSHPort))
	}
	return append(args, "-W", "127.0.0.1:"+strconv.Itoa(t.DaemonPort), t.Host), nil
}

// ParseURI reads an `ssh://[user@]host[:port][?daemonPort=N&identityFile=P&knownHostsFile=P]` target; a bare `[user@]host` is accepted too.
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
	var (
		daemonPortStr  string
		identityFile   string
		knownHostsFile string
		hasDaemonPort  bool
	)
	if rawQuery := u.RawQuery; rawQuery != "" {
		if !strings.ContainsAny(rawQuery, "%;+") {
			var hasIdentity, hasKnownHosts bool
			for q := rawQuery; q != ""; {
				var part string
				part, q, _ = strings.Cut(q, "&")
				if part == "" {
					continue
				}
				k, v, _ := strings.Cut(part, "=")
				switch k {
				case "daemonPort":
					if hasDaemonPort {
						return Target{}, fmt.Errorf("%s may only be specified once", k)
					}
					hasDaemonPort = true
					daemonPortStr = v
				case "identityFile":
					if hasIdentity {
						return Target{}, fmt.Errorf("%s may only be specified once", k)
					}
					hasIdentity = true
					identityFile = v
				case "knownHostsFile":
					if hasKnownHosts {
						return Target{}, fmt.Errorf("%s may only be specified once", k)
					}
					hasKnownHosts = true
					knownHostsFile = v
				default:
					return Target{}, fmt.Errorf("unsupported SSH host option: %s", k)
				}
			}
		} else {
			query := u.Query()
			for k, v := range query {
				switch k {
				case "daemonPort", "identityFile", "knownHostsFile":
				default:
					return Target{}, fmt.Errorf("unsupported SSH host option: %s", k)
				}
				if len(v) > 1 {
					return Target{}, fmt.Errorf("%s may only be specified once", k)
				}
			}
			identityFile = query.Get("identityFile")
			knownHostsFile = query.Get("knownHostsFile")
			if dp := query["daemonPort"]; len(dp) > 0 {
				hasDaemonPort = true
				daemonPortStr = dp[0]
			}
		}
	}
	host, err := ValidateHost(u.Hostname())
	if err != nil {
		return Target{}, err
	}
	if name := u.User.Username(); name != "" {
		host = name + "@" + host
	}
	t := Target{Host: host, DaemonPort: DefaultDaemonPort, IdentityFile: identityFile, KnownHostsFile: knownHostsFile}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || ValidatePort(n, "SSH port") != nil {
			return Target{}, errors.New("SSH port must be between 1 and 65535")
		}
		t.SSHPort = n
	}
	if hasDaemonPort {
		n, err := strconv.Atoi(daemonPortStr)
		if err != nil || ValidatePort(n, "Daemon port") != nil {
			return Target{}, errors.New("Daemon port must be between 1 and 65535")
		}
		t.DaemonPort = n
	}
	if _, err := t.Normalize(); err != nil {
		return Target{}, err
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
	sep := byte('?')
	if t.DaemonPort != 0 && t.DaemonPort != DefaultDaemonPort {
		b.WriteString("?daemonPort=")
		b.Write(strconv.AppendInt(numBuf[:0], int64(t.DaemonPort), 10))
		sep = '&'
	}
	if t.IdentityFile != "" {
		b.WriteByte(sep)
		b.WriteString("identityFile=")
		b.WriteString(url.QueryEscape(t.IdentityFile))
		b.WriteString("&knownHostsFile=")
		b.WriteString(url.QueryEscape(t.KnownHostsFile))
	}
	return b.String()
}
