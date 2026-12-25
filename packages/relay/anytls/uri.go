// Package anytls reaches a Kaji daemon on a private network through an AnyTLS server, without a system VPN or another app. It implements the client side of version 2 of the published protocol (https://github.com/anytls/anytls-go/blob/main/docs/protocol.md), TCP only.
package anytls

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/netip"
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

var (
	errNotAnyTLS      = errors.New("not an anytls:// link")
	errInvalidAnyTLS  = errors.New("invalid AnyTLS link")
	errInvalidPinHash = errors.New("the certificate fingerprint must be a SHA-256 in hex")
)

func queryUnescapeFast(s string) (string, error) {
	if !strings.ContainsAny(s, "%+") {
		return s, nil
	}
	return url.QueryUnescape(s)
}

// ParseURI reads `anytls://password@server[:port]/?daemon=host[:port][&sni=name][&pinSHA256=hex]`: the URI AnyTLS clients share, with the address of the daemon added. The password may be missing, as in the form the app stores, and so may the daemon, which Check catches. Errors never quote the URI, which holds the password.
func ParseURI(raw string) (Target, error) {
	if !IsURI(raw) {
		return Target{}, errNotAnyTLS
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Path != "" && u.Path != "/") {
		return Target{}, errInvalidAnyTLS
	}
	var sni, pin, daemon string
	var hasSNI, hasPin, hasDaemon bool
	for rest := u.RawQuery; rest != ""; {
		var part string
		part, rest, _ = strings.Cut(rest, "&")
		if strings.IndexByte(part, ';') >= 0 {
			return Target{}, errInvalidAnyTLS
		}
		if part == "" {
			continue
		}
		rawK, rawV, _ := strings.Cut(part, "=")
		k, err := queryUnescapeFast(rawK)
		if err != nil {
			return Target{}, errInvalidAnyTLS
		}
		v, err := queryUnescapeFast(rawV)
		if err != nil {
			return Target{}, errInvalidAnyTLS
		}
		switch k {
		case "sni":
			if !hasSNI {
				sni, hasSNI = v, true
			}
		case "pinSHA256":
			if !hasPin {
				pin, hasPin = v, true
			}
		case "daemon":
			if !hasDaemon {
				daemon, hasDaemon = v, true
			}
		}
	}
	t := Target{Server: u.Host, SNI: sni, PinSHA256: pin, Daemon: daemon}
	if u.User != nil {
		// A password with an unescaped colon is split in two by the URL syntax.
		t.Password = u.User.Username()
		if rest, ok := u.User.Password(); ok {
			t.Password += ":" + rest
		}
	}
	return t.Normalize()
}

func normalizePinSHA256(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	const wantLen = sha256.Size * 2
	// Fast path: already 64 lowercase hex digits with no colons.
	if len(raw) == wantLen {
		allLowerHex := true
		for i := 0; i < wantLen; i++ {
			c := raw[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				allLowerHex = false
				break
			}
		}
		if allLowerHex {
			return raw, nil
		}
	}
	var out [wantLen]byte
	n := 0
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == ':' {
			continue
		}
		if c >= 'A' && c <= 'F' {
			c += 'a' - 'A'
		} else if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", errInvalidPinHash
		}
		if n >= wantLen {
			return "", errInvalidPinHash
		}
		out[n] = c
		n++
	}
	if n != wantLen {
		return "", errInvalidPinHash
	}
	return string(out[:]), nil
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
	if t.PinSHA256, err = normalizePinSHA256(t.PinSHA256); err != nil {
		return t, err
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
	if !strings.HasPrefix(wsURL, "ws://") {
		return ""
	}
	u, err := url.Parse(wsURL)
	if err != nil || u.Scheme != "ws" {
		return ""
	}
	host := u.Hostname()
	if host == "" || strings.EqualFold(host, "localhost") {
		return ""
	}
	if addr, err := netip.ParseAddr(host); err == nil && (addr.IsLoopback() || addr.IsUnspecified()) {
		return ""
	}
	return u.Host
}

func hostPort(address string, port int, what string) (string, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", fmt.Errorf("the address of the %s is missing", what)
	}
	host, p, err := net.SplitHostPort(address)
	hasPort := err == nil
	if !hasPort {
		// No port: a name, an IPv4 address, or an IPv6 address with or without brackets.
		host = strings.TrimSuffix(strings.TrimPrefix(address, "["), "]")
		if strings.IndexByte(host, ':') >= 0 {
			if _, parseErr := netip.ParseAddr(host); parseErr != nil {
				return "", fmt.Errorf("the address of the %s is invalid", what)
			}
		}
		p = strconv.Itoa(port)
	}
	if n, err := strconv.ParseUint(p, 10, 16); err != nil || n == 0 {
		return "", fmt.Errorf("the address of the %s is invalid", what)
	}
	if host == "" || strings.ContainsAny(host, "/?#@[]") || strings.IndexFunc(host, unicode.IsSpace) >= 0 {
		return "", fmt.Errorf("the address of the %s is invalid", what)
	}
	if hasPort {
		if strings.IndexByte(host, ':') < 0 {
			if len(address) == len(host)+1+len(p) {
				return address, nil
			}
		} else if len(address) == len(host)+3+len(p) && address[0] == '[' {
			return address, nil
		}
	}
	return net.JoinHostPort(host, p), nil
}

func isUnreservedUserChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' || c == '~'
}

func writeQueryEscaped(b *strings.Builder, s string) {
	const upperhex = "0123456789ABCDEF"
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else if c == ' ' {
			b.WriteByte('+')
		} else {
			b.WriteByte('%')
			b.WriteByte(upperhex[c>>4])
			b.WriteByte(upperhex[c&15])
		}
	}
}

// URI is the form ParseURI reads, password included.
func (t Target) URI() string {
	var b strings.Builder
	b.Grow(len(Scheme) + len(t.Password) + len(t.Server) + len(t.Daemon) + len(t.PinSHA256) + len(t.SNI) + 32)
	b.WriteString(Scheme)
	if t.Password != "" {
		simple := true
		for i := 0; i < len(t.Password); i++ {
			if !isUnreservedUserChar(t.Password[i]) {
				simple = false
				break
			}
		}
		if simple {
			b.WriteString(t.Password)
		} else {
			b.WriteString(url.User(t.Password).String())
		}
		b.WriteByte('@')
	}
	b.WriteString(t.Server)
	b.WriteByte('/')
	sep := byte('?')
	if t.Daemon != "" {
		b.WriteByte(sep)
		sep = '&'
		b.WriteString("daemon=")
		writeQueryEscaped(&b, t.Daemon)
	}
	if t.PinSHA256 != "" {
		b.WriteByte(sep)
		sep = '&'
		b.WriteString("pinSHA256=")
		writeQueryEscaped(&b, t.PinSHA256)
	}
	if t.SNI != "" {
		b.WriteByte(sep)
		b.WriteString("sni=")
		writeQueryEscaped(&b, t.SNI)
	}
	return b.String()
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
