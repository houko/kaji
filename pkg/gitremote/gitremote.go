// Package gitremote parses git remote URLs (https, ssh://, git://, scp-like and local paths) into one shape, so every caller agrees on a remote's host, port and repository path.
package gitremote

import (
	"net/url"
	"path"
	"path/filepath"
	"strings"

	giturls "github.com/chainguard-dev/git-urls"
	"github.com/yldm/kaji/pkg/protocol"
)

// Remote is a parsed git remote location.
type Remote struct {
	// Scheme is the transport: "https", "http", "ssh" (scp-like addresses included), "git", "file" for local repositories, etc.
	Scheme string
	User   string
	// Host is the lowercased host name without port or trailing dot; empty for local repositories.
	Host string
	// Port is the explicit port, or "" when the URL has none.
	Port string
	// Path is the repository path without leading/trailing slashes or the ".git" suffix: "owner/name", "group/sub/name"; for local repositories it is the cleaned filesystem path.
	Path string
	// SCP reports an scp-like address (git@host:owner/name), which carries no port.
	SCP bool
}

// Parse parses raw as a git remote URL. It accepts every transport URL git understands, scp-like addresses with or without a user, file:// URLs and local paths; ok is false for an empty or unparseable remote and for a network URL without a host.
func Parse(raw string) (Remote, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Remote{}, false
	}
	u, err := giturls.Parse(raw)
	if err != nil {
		return Remote{}, false
	}
	scp := !strings.Contains(raw, "://") && u.Scheme == "ssh"
	// A Windows drive path such as C:/src/repo matches the scp syntax with a one-letter host; git itself treats it as a local path.
	if scp && u.User == nil && len(u.Hostname()) == 1 {
		u = &url.URL{Scheme: "file", Path: raw}
		scp = false
	}
	if u.Scheme == "file" {
		// giturls falls back to a local path for anything else, including URLs with a scheme git does not speak.
		if strings.Contains(raw, "://") && !strings.HasPrefix(raw, "file://") {
			return Remote{}, false
		}
		p := strings.TrimSuffix(strings.TrimRight(filepath.Clean(filepath.FromSlash(u.Path)), `/\`), ".git")
		if p == "" || p == "." {
			return Remote{}, false
		}
		return Remote{Scheme: "file", Path: p}, true
	}
	r := Remote{Scheme: u.Scheme, Host: protocol.NormalizeForgeHost(u.Hostname()), Port: u.Port(), SCP: scp}
	if u.User != nil {
		r.User = u.User.Username()
	}
	if r.Host == "" {
		return Remote{}, false
	}
	r.Path = strings.Trim(strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git"), "/")
	return r, true
}

// IsURL reports whether s is unambiguously a git remote rather than a local path or shorthand: a URL with a git transport scheme, or an scp-like address with an explicit user (git@host:owner/name).
func IsURL(s string) bool {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") {
		u, err := giturls.ParseTransport(s)
		return err == nil && (u.Host != "" || u.Scheme == "file")
	}
	u, err := giturls.ParseScp(s)
	return err == nil && u.User != nil
}

// Local reports whether r is a repository on the local filesystem.
func (r Remote) Local() bool { return r.Scheme == "file" }

// SSH reports whether r is reached over ssh (ssh://, git+ssh:// or scp-like).
func (r Remote) SSH() bool {
	switch r.Scheme {
	case "ssh", "git+ssh":
		return true
	}
	return false
}

// HostPort returns the host with its explicit port, e.g. "git.example.com:2222".
func (r Remote) HostPort() string {
	if r.Port == "" {
		return r.Host
	}
	return r.Host + ":" + r.Port
}

// Owner returns the namespace part of the repository path: "owner" for "owner/name", "group/sub" for GitLab subgroups; "" when the path has a single segment.
func (r Remote) Owner() string {
	if r.Local() {
		return ""
	}
	if i := strings.LastIndex(r.Path, "/"); i >= 0 {
		return r.Path[:i]
	}
	return ""
}

// Repo returns the last segment of the repository path, the repository name.
func (r Remote) Repo() string {
	if r.Local() {
		return filepath.Base(r.Path)
	}
	return path.Base(r.Path)
}

// Same reports whether a and b name the same repository. Scheme, user, a trailing slash or ".git" and host case do not matter, so an scp-like address equals its ssh:// and https forms; a non-default port is compared between two remotes of the same transport (an ssh port says nothing about the https one).
func Same(a, b string) bool {
	ra, okA := Parse(a)
	rb, okB := Parse(b)
	if !okA || !okB || ra.Local() != rb.Local() {
		return false
	}
	if ra.Local() {
		return ra.Path == rb.Path
	}
	if ra.Host != rb.Host || ra.Path != rb.Path {
		return false
	}
	if family(ra.Scheme) == family(rb.Scheme) {
		return ra.effectivePort() == rb.effectivePort()
	}
	return true
}

func family(scheme string) string {
	switch scheme {
	case "http", "https":
		return "http"
	case "ssh", "git+ssh":
		return "ssh"
	}
	return scheme
}

var defaultPorts = map[string]string{"ssh": "22", "git+ssh": "22", "http": "80", "https": "443", "git": "9418"}

// effectivePort returns the port with the scheme's default folded to "", so ssh://host:22/x equals host:x.
func (r Remote) effectivePort() string {
	if r.Port == defaultPorts[r.Scheme] {
		return ""
	}
	return r.Port
}
