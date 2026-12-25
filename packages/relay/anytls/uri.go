// Package anytls reaches a Kaji daemon on a private network through an AnyTLS server, without a system VPN or another app. It implements the client side of version 2 of the published protocol (https://github.com/anytls/anytls-go/blob/main/docs/protocol.md), TCP only.
package anytls

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// Scheme starts the URI of a daemon behind an AnyTLS server.
const Scheme = "anytls://"

const (
	defaultServerPort = 443
	defaultDaemonPort = 6767
)

// Target is a daemon and the AnyTLS server that reaches it. It is comparable.
type Target struct {
	Server   string // host:port of the AnyTLS server
	Password string
	SNI      string // the name the server's certificate is for; empty uses the host of Server
	// PinSHA256 is the lower-case hex SHA-256 of the server's certificate. When set, only that certificate is accepted, whoever signed it.
	PinSHA256 string
	Daemon    string // host:port of the daemon as the server reaches it
}

// IsURI reports whether raw is an anytls:// URI.
func IsURI(raw string) bool {
	raw = strings.TrimSpace(raw)
	return len(raw) >= len(Scheme) && strings.EqualFold(raw[:len(Scheme)], Scheme)
}

// ParseURI reads `anytls://password@server[:port]/?daemon=host[:port][&sni=name][&pinSHA256=hex]`: the URI AnyTLS clients share, with the address of the daemon added. The password may be missing, as in the form the app stores, and so may the daemon, which Check catches. Errors never quote the URI, which holds the password.
func ParseURI(raw string) (Target, error) {
	if !IsURI(raw) {
		return Target{}, errors.New("not an anytls:// link")
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Path != "" && u.Path != "/") {
		return Target{}, errors.New("invalid AnyTLS link")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return Target{}, errors.New("invalid AnyTLS link")
	}
	t := Target{Server: u.Host, SNI: q.Get("sni"), PinSHA256: q.Get("pinSHA256"), Daemon: q.Get("daemon")}
	if u.User != nil {
		// A password with an unescaped colon is split in two by the URL syntax.
		t.Password = u.User.Username()
		if rest, ok := u.User.Password(); ok {
			t.Password += ":" + rest
		}
	}
	return t.Normalize()
}

// Normalize checks t and fills in the default ports.
func (t Target) Normalize() (Target, error) {
	var err error
	if t.Server, err = hostPort(t.Server, defaultServerPort, "AnyTLS server"); err != nil {
		return t, err
	}
	if t.Daemon = strings.TrimSpace(t.Daemon); t.Daemon != "" {
		if t.Daemon, err = hostPort(t.Daemon, defaultDaemonPort, "computer"); err != nil {
			return t, err
		}
		if host, _, _ := net.SplitHostPort(t.Daemon); len(host) > 255 {
			return t, errors.New("the address of the computer is too long")
		}
	}
	t.SNI = strings.TrimSpace(t.SNI)
	t.PinSHA256 = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(t.PinSHA256), ":", ""))
	if t.PinSHA256 != "" {
		if sum, err := hex.DecodeString(t.PinSHA256); err != nil || len(sum) != sha256.Size {
			return t, errors.New("the certificate fingerprint must be a SHA-256 in hex")
		}
	}
	return t, nil
}

// Check reports what t still lacks to be dialed.
func (t Target) Check() error {
	if t.Password == "" {
		return errors.New("the AnyTLS password is missing")
	}
	if t.Daemon == "" {
		return errors.New("the address of the computer behind the AnyTLS server is missing")
	}
	return nil
}

// DaemonAddress returns the host:port of a daemon's ws:// URL when other computers on its network can use it, or "": a daemon that listens on the loopback interface or on every address does not name one.
func DaemonAddress(wsURL string) string {
	u, err := url.Parse(wsURL)
	if err != nil || u.Scheme != "ws" || u.Hostname() == "" || strings.EqualFold(u.Hostname(), "localhost") {
		return ""
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return ""
	}
	return u.Host
}

func hostPort(address string, port int, what string) (string, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", fmt.Errorf("the address of the %s is missing", what)
	}
	bad := fmt.Errorf("the address of the %s is invalid", what)
	host, p, err := net.SplitHostPort(address)
	if err != nil {
		// No port: a name, an IPv4 address, or an IPv6 address with or without brackets.
		host = strings.TrimSuffix(strings.TrimPrefix(address, "["), "]")
		if strings.Contains(host, ":") && net.ParseIP(host) == nil {
			return "", bad
		}
		p = strconv.Itoa(port)
	}
	if n, err := strconv.ParseUint(p, 10, 16); err != nil || n == 0 {
		return "", bad
	}
	if host == "" || strings.ContainsAny(host, "/?#@[]") || strings.IndexFunc(host, unicode.IsSpace) >= 0 {
		return "", bad
	}
	return net.JoinHostPort(host, p), nil
}

// URI is the form ParseURI reads, password included.
func (t Target) URI() string {
	u := url.URL{Scheme: "anytls", Host: t.Server, Path: "/"}
	if t.Password != "" {
		u.User = url.User(t.Password)
	}
	q := url.Values{}
	if t.Daemon != "" {
		q.Set("daemon", t.Daemon)
	}
	if t.SNI != "" {
		q.Set("sni", t.SNI)
	}
	if t.PinSHA256 != "" {
		q.Set("pinSHA256", t.PinSHA256)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Redact drops the password from an anytls:// URI, for display. Any other URL is returned as it is.
func Redact(raw string) string {
	if !IsURI(raw) {
		return raw
	}
	t, err := ParseURI(raw)
	if err != nil {
		return Scheme + "…"
	}
	t.Password = ""
	return t.URI()
}
