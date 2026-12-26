// Package gitremote parses git remote URLs (https, ssh://, git://, scp-like and local paths) into one shape, so every caller agrees on a remote's host, port and repository path.
package gitremote

import (
	"net/url"
	"path"
	"path/filepath"
	"strings"

	giturls "github.com/chainguard-dev/git-urls"
	"github.com/yldm-ai/kaji/packages/protocol"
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

const (
	scpUserChar = 1 << 0 // [a-zA-Z0-9-._~]
	scpHostChar = 1 << 1 // [a-zA-Z0-9._-]
	scpPathChar = 1 << 2 // [a-zA-Z0-9./._-]
)

var scpCharTable = func() [256]uint8 {
	var t [256]uint8
	for c := 'a'; c <= 'z'; c++ {
		t[c] = scpUserChar | scpHostChar | scpPathChar
	}
	for c := 'A'; c <= 'Z'; c++ {
		t[c] = scpUserChar | scpHostChar | scpPathChar
	}
	for c := '0'; c <= '9'; c++ {
		t[c] = scpUserChar | scpHostChar | scpPathChar
	}
	t['-'] = scpUserChar | scpHostChar | scpPathChar
	t['.'] = scpUserChar | scpHostChar | scpPathChar
	t['_'] = scpUserChar | scpHostChar | scpPathChar
	t['~'] = scpUserChar
	t['/'] = scpPathChar
	return t
}()

func isGitTransport(scheme string) bool {
	switch scheme {
	case "https", "http", "ssh", "git", "git+ssh", "file", "ftp", "ftps", "rsync":
		return true
	}
	return false
}

func isGitTransportFold(scheme string) bool {
	switch len(scheme) {
	case 3:
		return strings.EqualFold(scheme, "ssh") || strings.EqualFold(scheme, "git") || strings.EqualFold(scheme, "ftp")
	case 4:
		return strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "file") || strings.EqualFold(scheme, "ftps")
	case 5:
		return strings.EqualFold(scheme, "https") || strings.EqualFold(scheme, "rsync")
	case 7:
		return strings.EqualFold(scheme, "git+ssh")
	}
	return false
}

func trimASCIISpace(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	if start < end && (s[start] >= 0x80 || s[end-1] >= 0x80) {
		return strings.TrimSpace(s[start:end])
	}
	return s[start:end]
}

func normalizeHostFast(host string) string {
	host = trimASCIISpace(host)
	for len(host) > 0 && host[len(host)-1] == '.' {
		host = host[:len(host)-1]
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c >= 'A' && c <= 'Z' || c >= 0x80 {
			return protocol.NormalizeForgeHost(host)
		}
	}
	return host
}

func trimRepoPath(p string) string {
	start := 0
	for start < len(p) && p[start] == '/' {
		start++
	}
	end := len(p)
	for end > start && p[end-1] == '/' {
		end--
	}
	p = p[start:end]
	if len(p) >= 4 && p[len(p)-4:] == ".git" {
		p = p[:len(p)-4]
		end = len(p)
		for end > 0 && p[end-1] == '/' {
			end--
		}
		p = p[:end]
	}
	return p
}

// matchScpAt matches giturls.ParseScp without regexp allocations using a pre-located colon index:
// ^([a-zA-Z0-9-._~]+@)?([a-zA-Z0-9._-]+):([a-zA-Z0-9./._-]+)
func matchScpAt(raw string, colon int) (user, host, repoPath string, ok bool) {
	if len(raw) == 0 || len(raw) > 2048 || colon <= 0 || colon+1 >= len(raw) {
		return "", "", "", false
	}
	left := raw[:colon]
	if at := strings.IndexByte(left, '@'); at >= 0 {
		if at == 0 || at+1 >= len(left) {
			return "", "", "", false
		}
		user = left[:at]
		for i := 0; i < len(user); i++ {
			if scpCharTable[user[i]]&scpUserChar == 0 {
				return "", "", "", false
			}
		}
		host = left[at+1:]
	} else {
		host = left
	}
	for i := 0; i < len(host); i++ {
		if scpCharTable[host[i]]&scpHostChar == 0 {
			return "", "", "", false
		}
	}
	right := raw[colon+1:]
	pathEnd := 0
	for pathEnd < len(right) && scpCharTable[right[pathEnd]]&scpPathChar != 0 {
		pathEnd++
	}
	if pathEnd == 0 {
		return "", "", "", false
	}
	return user, host, right[:pathEnd], true
}

func parseFastTransport(raw string, sep int) (Remote, bool, bool) {
	scheme := raw[:sep]
	if !isGitTransport(scheme) {
		if !isGitTransportFold(scheme) {
			return Remote{}, false, true
		}
		return Remote{}, false, false
	}
	if scheme == "file" {
		return Remote{}, false, false
	}
	rest := raw[sep+3:]
	slashIdx := -1
	atIdx := -1
	hostColonIdx := -1
	hasUpperHost := false
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c <= 0x20 || c >= 0x7f || c == '%' || c == '[' || c == ']' || c == '?' || c == '#' || c == '\\' {
			return Remote{}, false, false
		}
		if slashIdx < 0 {
			if c == '/' {
				slashIdx = i
				continue
			}
			if c == '@' {
				atIdx = i
				hostColonIdx = -1
				hasUpperHost = false
				continue
			}
			if c == ':' && hostColonIdx < 0 {
				hostColonIdx = i
				continue
			}
			if hostColonIdx < 0 && c >= 'A' && c <= 'Z' {
				hasUpperHost = true
			}
		}
	}
	authEnd := len(rest)
	var urlPath string
	if slashIdx >= 0 {
		authEnd = slashIdx
		urlPath = rest[slashIdx+1:]
	}
	var user string
	hostStart := 0
	if atIdx >= 0 {
		userinfo := rest[:atIdx]
		user, _, _ = strings.Cut(userinfo, ":")
		hostStart = atIdx + 1
	}
	hostEnd := authEnd
	var port string
	if hostColonIdx >= 0 {
		hostEnd = hostColonIdx
		port = rest[hostColonIdx+1 : authEnd]
		for i := 0; i < len(port); i++ {
			if port[i] < '0' || port[i] > '9' {
				return Remote{}, false, false
			}
		}
	}
	host := rest[hostStart:hostEnd]
	for len(host) > 0 && host[len(host)-1] == '.' {
		host = host[:len(host)-1]
	}
	if hasUpperHost {
		host = protocol.NormalizeForgeHost(host)
	}
	if host == "" {
		return Remote{}, false, true
	}
	return Remote{
		Scheme: scheme,
		User:   user,
		Host:   host,
		Port:   port,
		Path:   trimRepoPath(urlPath),
	}, true, true
}

// Parse parses raw as a git remote URL. It accepts every transport URL git understands, scp-like addresses with or without a user, file:// URLs and local paths; ok is false for an empty or unparseable remote and for a network URL without a host.
func Parse(raw string) (Remote, bool) {
	raw = trimASCIISpace(raw)
	if raw == "" {
		return Remote{}, false
	}
	colon := strings.IndexByte(raw, ':')
	if colon >= 0 {
		if colon+2 < len(raw) && raw[colon+1] == '/' && raw[colon+2] == '/' {
			if r, ok, handled := parseFastTransport(raw, colon); handled {
				return r, ok
			}
			u, err := giturls.ParseTransport(raw)
			if err != nil {
				return Remote{}, false
			}
			return remoteFromURL(u, false)
		}
		// Could still have "://" later in the string (unlikely, e.g. user:pass in something strange).
		if sep := strings.Index(raw[colon+1:], "://"); sep >= 0 {
			sep += colon + 1
			if r, ok, handled := parseFastTransport(raw, sep); handled {
				return r, ok
			}
			u, err := giturls.ParseTransport(raw)
			if err != nil {
				return Remote{}, false
			}
			return remoteFromURL(u, false)
		}
		if colon > 0 && isGitTransportFold(raw[:colon]) {
			u, err := giturls.Parse(raw)
			if err != nil {
				return Remote{}, false
			}
			return remoteFromURL(u, u.Scheme == "ssh")
		}
		if user, host, repoPath, ok := matchScpAt(raw, colon); ok {
			// A Windows drive path such as C:/src/repo matches the scp syntax with a one-letter host; git itself treats it as a local path.
			if user == "" && len(host) == 1 {
				return parseLocalPath(raw)
			}
			normHost := normalizeHostFast(host)
			if normHost == "" {
				return Remote{}, false
			}
			return Remote{
				Scheme: "ssh",
				User:   user,
				Host:   normHost,
				Path:   trimRepoPath(repoPath),
				SCP:    true,
			}, true
		}
	}
	return parseLocalPath(raw)
}

func parseLocalPath(raw string) (Remote, bool) {
	p := strings.TrimSuffix(strings.TrimRight(filepath.Clean(filepath.FromSlash(raw)), `/\`), ".git")
	if p == "" || p == "." {
		return Remote{}, false
	}
	return Remote{Scheme: "file", Path: p}, true
}

func remoteFromURL(u *url.URL, scp bool) (Remote, bool) {
	if u.Scheme == "file" {
		return parseLocalPath(u.Path)
	}
	r := Remote{Scheme: u.Scheme, Host: normalizeHostFast(u.Hostname()), Port: u.Port(), SCP: scp}
	if u.User != nil {
		r.User = u.User.Username()
	}
	if r.Host == "" {
		return Remote{}, false
	}
	r.Path = trimRepoPath(u.Path)
	return r, true
}

// IsURL reports whether s is unambiguously a git remote rather than a local path or shorthand: a URL with a git transport scheme, or an scp-like address with an explicit user (git@host:owner/name).
func IsURL(s string) bool {
	s = trimASCIISpace(s)
	colon := strings.IndexByte(s, ':')
	if colon < 0 {
		return false
	}
	if colon+2 < len(s) && s[colon+1] == '/' && s[colon+2] == '/' {
		if r, ok, handled := parseFastTransport(s, colon); handled {
			return ok && r.Host != ""
		}
		u, err := giturls.ParseTransport(s)
		return err == nil && (u.Host != "" || u.Scheme == "file")
	}
	if sep := strings.Index(s[colon+1:], "://"); sep >= 0 {
		sep += colon + 1
		if r, ok, handled := parseFastTransport(s, sep); handled {
			return ok && r.Host != ""
		}
		u, err := giturls.ParseTransport(s)
		return err == nil && (u.Host != "" || u.Scheme == "file")
	}
	user, _, _, ok := matchScpAt(s, colon)
	return ok && user != ""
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
	// GitHub takes a name in any case, and people type it that way.
	if ra.Host != rb.Host || ra.Path != rb.Path && !(ra.Host == "github.com" && strings.EqualFold(ra.Path, rb.Path)) {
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

// effectivePort returns the port with the scheme's default folded to "", so ssh://host:22/x equals host:x.
func (r Remote) effectivePort() string {
	switch r.Scheme {
	case "ssh", "git+ssh":
		if r.Port == "22" {
			return ""
		}
	case "http":
		if r.Port == "80" {
			return ""
		}
	case "https":
		if r.Port == "443" {
			return ""
		}
	case "git":
		if r.Port == "9418" {
			return ""
		}
	}
	return r.Port
}
