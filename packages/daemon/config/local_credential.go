//go:build !js

package config

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// localCredentialFile holds a random per-run owner token readable only by the daemon's user (0600). Local clients (desktop app, CLI, provider hooks) present it instead of the daemon password, mirroring Paseo's local-credential.ts.
const localCredentialFile = "local-credential"

func isValidLocalCredential(token string) bool {
	if len(token) != 43 {
		return false
	}
	for i := 0; i < 43; i++ {
		c := token[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

type cachedLocalCred struct {
	path  string
	sig   fileSig
	token string
}

type cachedPIDTarget struct {
	path      string
	sig       fileSig
	listening string
}

var (
	localCredMu    sync.RWMutex
	localCredCache = make(map[string]cachedLocalCred, 8)
	pidTargetMu    sync.RWMutex
	pidTargetCache = make(map[string]cachedPIDTarget, 8)
)

// WriteLocalCredential generates a fresh credential, publishes it atomically with mode 0600, and returns it.
func (m *Manager) WriteLocalCredential() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	if err := WriteFileAtomic(filepath.Join(m.homeDir, localCredentialFile), []byte(token+"\n"), 0o600); err != nil {
		return "", err
	}
	return token, nil
}

// DeleteLocalCredential removes the credential file; a missing file is not an error.
func (m *Manager) DeleteLocalCredential() {
	_ = os.Remove(filepath.Join(m.homeDir, localCredentialFile))
}

// ReadLocalCredential returns the credential published in homeDir, or "" when none is present or it is malformed.
func ReadLocalCredential(homeDir string) string {
	localCredMu.RLock()
	cached, ok := localCredCache[homeDir]
	localCredMu.RUnlock()
	if ok {
		sig := statFile(cached.path)
		if !sig.exists {
			return ""
		}
		if cached.sig == sig {
			return cached.token
		}
	}
	path := cached.path
	if path == "" {
		path = filepath.Join(homeDir, localCredentialFile)
	}
	sig := statFile(path)
	if !sig.exists {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	token := strings.TrimSpace(string(b))
	if !isValidLocalCredential(token) {
		token = ""
	}
	localCredMu.Lock()
	if len(localCredCache) >= 128 {
		clear(localCredCache)
	}
	localCredCache[homeDir] = cachedLocalCred{path: path, sig: sig, token: token}
	localCredMu.Unlock()
	return token
}

// MatchesLocalCredential compares a candidate token against the expected credential in constant time.
func MatchesLocalCredential(expected, candidate string) bool {
	if expected == "" || candidate == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(candidate)) == 1
}

// ReadLocalCredentialForTarget returns homeDir's local credential only when target (a ws:// URL or host:port) points at the daemon that published homeDir's PID record. This keeps the credential from being sent to some other daemon that happens to answer on the address.
func ReadLocalCredentialForTarget(homeDir, target string) string {
	var listening string
	pidTargetMu.RLock()
	cached, ok := pidTargetCache[homeDir]
	pidTargetMu.RUnlock()
	if ok {
		sig := statFile(cached.path)
		if !sig.exists {
			return ""
		}
		if cached.sig == sig {
			listening = cached.listening
		} else {
			ok = false
		}
	}
	if !ok {
		pidPath := cached.path
		if pidPath == "" {
			pidPath = filepath.Join(homeDir, "kaji.pid")
		}
		sig := statFile(pidPath)
		if !sig.exists {
			return ""
		}
		b, err := os.ReadFile(pidPath)
		if err != nil {
			return ""
		}
		var rec PIDRecord
		if err := json.Unmarshal(b, &rec); err == nil && rec.ListenAddr != "" {
			listening = normalizeLoopbackTarget(rec.ListenAddr)
		}
		pidTargetMu.Lock()
		if len(pidTargetCache) >= 128 {
			clear(pidTargetCache)
		}
		pidTargetCache[homeDir] = cachedPIDTarget{path: pidPath, sig: sig, listening: listening}
		pidTargetMu.Unlock()
	}
	if listening == "" || !matchesLoopbackTarget(listening, target) {
		return ""
	}
	return ReadLocalCredential(homeDir)
}

func splitTargetHostPort(target string) (host, port string, ok bool) {
	t := strings.TrimSpace(target)
	if t == "" {
		return "", "", false
	}
	if idx := strings.Index(t, "://"); idx >= 0 {
		rest := t[idx+3:]
		if end := strings.IndexAny(rest, "/?#"); end >= 0 {
			rest = rest[:end]
		}
		if strings.IndexByte(rest, '@') >= 0 {
			u, err := url.Parse(t)
			if err != nil {
				return "", "", false
			}
			t = u.Host
		} else {
			t = rest
		}
	}
	if len(t) > 0 && t[0] != '[' {
		if colon := strings.LastIndexByte(t, ':'); colon >= 0 && strings.IndexByte(t[:colon], ':') < 0 {
			host, port = t[:colon], t[colon+1:]
		} else {
			var err error
			host, port, err = net.SplitHostPort(t)
			if err != nil {
				return "", "", false
			}
		}
	} else {
		var err error
		host, port, err = net.SplitHostPort(t)
		if err != nil {
			return "", "", false
		}
		host = strings.Trim(host, "[]")
	}
	if port == "" {
		return "", "", false
	}
	return host, port, true
}

func isLoopbackOrUnspecifiedHost(host string) bool {
	if host == "" || host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "0.0.0.0" || host == "::" {
		return true
	}
	if strings.EqualFold(host, "localhost") || (len(host) > len(".localhost") && strings.EqualFold(host[len(host)-len(".localhost"):], ".localhost")) {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return true
	}
	return false
}

// matchesLoopbackTarget checks whether normalizeLoopbackTarget(target) == normalized without allocating.
func matchesLoopbackTarget(normalized, target string) bool {
	host, port, ok := splitTargetHostPort(target)
	if !ok {
		return false
	}
	colon := strings.LastIndexByte(normalized, ':')
	if colon < 0 || normalized[colon+1:] != port {
		return false
	}
	wantHost := normalized[:colon]
	if isLoopbackOrUnspecifiedHost(host) {
		return wantHost == "localhost"
	}
	return strings.EqualFold(host, wantHost)
}

// normalizeLoopbackTarget reduces a ws URL or host:port to "localhost:<port>" for loopback hosts and "host:port" otherwise.
func normalizeLoopbackTarget(target string) string {
	host, port, ok := splitTargetHostPort(target)
	if !ok {
		return ""
	}
	if isLoopbackOrUnspecifiedHost(host) {
		return "localhost:" + port
	}
	return strings.ToLower(host) + ":" + port
}
