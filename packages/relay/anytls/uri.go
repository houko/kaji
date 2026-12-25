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
	trimmed := trimASCIISpace(raw)
	if len(trimmed) < len(Scheme) || !strings.EqualFold(trimmed[:len(Scheme)], Scheme) {
		return Target{}, errNotAnyTLS
	}
	if t, err, handled := parseURIFast(trimmed[len(Scheme):]); handled {
		return t, err
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Path != "" && u.Path != "/") {
		return Target{}, errInvalidAnyTLS
	}
	sni, pin, daemon, ok := parseAnyTLSQuery(u.RawQuery)
	if !ok {
		return Target{}, errInvalidAnyTLS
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

func parseAnyTLSQuery(rawQuery string) (sni, pin, daemon string, ok bool) {
	var hasSNI, hasPin, hasDaemon bool
	for rest := rawQuery; rest != ""; {
		var part string
		part, rest, _ = strings.Cut(rest, "&")
		if strings.IndexByte(part, ';') >= 0 {
			return "", "", "", false
		}
		if part == "" {
			continue
		}
		rawK, rawV, _ := strings.Cut(part, "=")
		k, err := queryUnescapeFast(rawK)
		if err != nil {
			return "", "", "", false
		}
		v, err := queryUnescapeFast(rawV)
		if err != nil {
			return "", "", "", false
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
	return sni, pin, daemon, true
}

func parseURIFast(rest string) (Target, error, bool) {
	// Reject control bytes, non-ASCII, or backslash; let url.Parse handle any %-escaped authority.
	fragIdx := len(rest)
	queryIdx := -1
	slashIdx := -1
	atIdx := -1
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c < 0x20 || c >= 0x7f || c == '\\' {
			return Target{}, nil, false
		}
		if c == '#' {
			fragIdx = i
			break
		}
		if queryIdx < 0 {
			if c == '?' {
				queryIdx = i
				continue
			}
			if slashIdx < 0 {
				if c == '/' {
					slashIdx = i
					continue
				}
				if c == '%' || c == ' ' {
					return Target{}, nil, false
				}
				if c == '@' {
					atIdx = i
				}
			}
		}
	}
	// If there is a fragment, make sure it contains no control chars (url.Parse rejects them).
	for i := fragIdx + 1; i < len(rest); i++ {
		if rest[i] < 0x20 || rest[i] == 0x7f {
			return Target{}, nil, false
		}
	}
	beforeFrag := rest[:fragIdx]
	var rawQuery string
	beforeQuery := beforeFrag
	if queryIdx >= 0 {
		beforeQuery = beforeFrag[:queryIdx]
		rawQuery = beforeFrag[queryIdx+1:]
	}
	authority := beforeQuery
	if slashIdx >= 0 {
		authority = beforeQuery[:slashIdx]
		if slashIdx+1 < len(beforeQuery) {
			return Target{}, errInvalidAnyTLS, true
		}
	}
	var password, host string
	if atIdx >= 0 {
		password = authority[:atIdx]
		host = authority[atIdx+1:]
		// If password contains '@' or '[' or ']', defer to url.Parse for exact RFC validation.
		for i := 0; i < len(password); i++ {
			if password[i] == '@' || password[i] == '[' || password[i] == ']' {
				return Target{}, nil, false
			}
		}
	} else {
		host = authority
	}
	sni, pin, daemon, ok := parseAnyTLSQuery(rawQuery)
	if !ok {
		return Target{}, errInvalidAnyTLS, true
	}
	t := Target{Server: host, Password: password, SNI: sni, PinSHA256: pin, Daemon: daemon}
	norm, err := t.Normalize()
	return norm, err, true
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
	rest := wsURL[len("ws://"):]
	authEnd := len(rest)
	fallback := false
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c < 0x20 || c >= 0x7f || c == '\\' {
			fallback = true
			break
		}
		if authEnd == len(rest) {
			if c == '/' || c == '?' || c == '#' {
				authEnd = i
				continue
			}
			if c == '@' || c == '%' || c == ' ' {
				fallback = true
				break
			}
		}
	}
	if !fallback {
		hostport := rest[:authEnd]
		var host string
		if len(hostport) > 0 && hostport[0] == '[' {
			closeIdx := strings.IndexByte(hostport, ']')
			if closeIdx < 0 {
				fallback = true
			} else {
				host = hostport[1:closeIdx]
				tail := hostport[closeIdx+1:]
				if tail != "" {
					if tail[0] != ':' || !allDigits(tail[1:]) {
						fallback = true
					}
				}
			}
		} else if colon := strings.IndexByte(hostport, ':'); colon >= 0 {
			host = hostport[:colon]
			if !allDigits(hostport[colon+1:]) {
				fallback = true
			}
		} else {
			host = hostport
		}
		if !fallback {
			if host == "" || strings.EqualFold(host, "localhost") {
				return ""
			}
			if addr, err := netip.ParseAddr(host); err == nil && (addr.IsLoopback() || addr.IsUnspecified()) {
				return ""
			}
			return hostport
		}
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

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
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
