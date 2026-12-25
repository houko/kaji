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
	sig   fileSig
	token string
}

type cachedPIDTarget struct {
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
	path := filepath.Join(homeDir, localCredentialFile)
	sig := statFile(path)
	if !sig.exists {
		return ""
	}
	localCredMu.RLock()
	cached, ok := localCredCache[path]
	localCredMu.RUnlock()
	if ok && cached.sig == sig {
		return cached.token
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
	localCredCache[path] = cachedLocalCred{sig: sig, token: token}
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
	pidPath := filepath.Join(homeDir, "kaji.pid")
	sig := statFile(pidPath)
	if !sig.exists {
		return ""
	}
	var listening string
	pidTargetMu.RLock()
	cached, ok := pidTargetCache[pidPath]
	pidTargetMu.RUnlock()
	if ok && cached.sig == sig {
		listening = cached.listening
	} else {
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
		pidTargetCache[pidPath] = cachedPIDTarget{sig: sig, listening: listening}
		pidTargetMu.Unlock()
	}
	if listening == "" {
		return ""
	}
	selected := normalizeLoopbackTarget(target)
	if selected == "" || selected != listening {
		return ""
	}
	return ReadLocalCredential(homeDir)
}

// normalizeLoopbackTarget reduces a ws URL or host:port to "localhost:<port>" for loopback hosts and "host:port" otherwise.
func normalizeLoopbackTarget(target string) string {
	t := strings.TrimSpace(target)
	if t == "" {
		return ""
	}
	if idx := strings.Index(t, "://"); idx >= 0 {
		rest := t[idx+3:]
		if end := strings.IndexAny(rest, "/?#"); end >= 0 {
			rest = rest[:end]
		}
		// Fall back to url.Parse only for userinfo or unusual syntax.
		if strings.IndexByte(rest, '@') >= 0 {
			u, err := url.Parse(t)
			if err != nil {
				return ""
			}
			t = u.Host
		} else {
			t = rest
		}
	}
	// Fast path for non-bracketed host:port without allocations.
	var host, port string
	if len(t) > 0 && t[0] != '[' {
		if colon := strings.LastIndexByte(t, ':'); colon >= 0 && strings.IndexByte(t[:colon], ':') < 0 {
			host, port = t[:colon], t[colon+1:]
		} else {
			var err error
			host, port, err = net.SplitHostPort(t)
			if err != nil {
				return ""
			}
		}
	} else {
		var err error
		host, port, err = net.SplitHostPort(t)
		if err != nil {
			return ""
		}
		host = strings.Trim(host, "[]")
	}
	if port == "" {
		return ""
	}
	if host == "" || host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "0.0.0.0" || host == "::" {
		return "localhost:" + port
	}
	h := strings.ToLower(host)
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return "localhost:" + port
	}
	if ip := net.ParseIP(h); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return "localhost:" + port
	}
	return h + ":" + port
}
