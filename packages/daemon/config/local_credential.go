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
	"regexp"
	"strings"
)

// localCredentialFile holds a random per-run owner token readable only by the daemon's user (0600). Local clients (desktop app, CLI, provider hooks) present it instead of the daemon password, mirroring Paseo's local-credential.ts.
const localCredentialFile = "local-credential"

var localCredentialPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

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
	b, err := os.ReadFile(filepath.Join(homeDir, localCredentialFile))
	if err != nil {
		return ""
	}
	token := strings.TrimSpace(string(b))
	if !localCredentialPattern.MatchString(token) {
		return ""
	}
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
	b, err := os.ReadFile(filepath.Join(homeDir, "kaji.pid"))
	if err != nil {
		return ""
	}
	var rec PIDRecord
	if err := json.Unmarshal(b, &rec); err != nil || rec.ListenAddr == "" {
		return ""
	}
	selected := normalizeLoopbackTarget(target)
	listening := normalizeLoopbackTarget(rec.ListenAddr)
	if selected == "" || listening == "" || selected != listening {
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
	if strings.Contains(t, "://") {
		u, err := url.Parse(t)
		if err != nil {
			return ""
		}
		t = u.Host
	}
	host, port, err := net.SplitHostPort(t)
	if err != nil || port == "" {
		return ""
	}
	h := strings.ToLower(strings.Trim(host, "[]"))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || h == "" {
		return "localhost:" + port
	}
	if ip := net.ParseIP(h); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return "localhost:" + port
	}
	return h + ":" + port
}
