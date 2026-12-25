//go:build !js

package anytls

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"
)

// Supported reports whether this build can open the TLS connection AnyTLS needs.
const Supported = true

const (
	// idleTimeout is how long a session without a stream is kept for the next one.
	idleTimeout = 30 * time.Second
	// reuseTimeout bounds the wait for a stream on a kept session. Its connection may be gone without notice, as after a change of network, and then a new one is made.
	reuseTimeout = 3 * time.Second
)

// ErrRefused reports a server that hung up right after the sign-in, which is its only answer to a wrong password.
var ErrRefused = errors.New("the AnyTLS server closed the connection; check the AnyTLS password")

// CertificateError reports a server whose certificate is not trusted, or is not the pinned one.
type CertificateError struct {
	Fingerprint string // hex SHA-256 of the certificate the server showed
	Err         error
}

func (e *CertificateError) Error() string {
	return fmt.Sprintf("the certificate of the AnyTLS server is not trusted: %v. If your server's certificate has the SHA-256 fingerprint %s, add it to the connection", e.Err, e.Fingerprint)
}

func (e *CertificateError) Unwrap() error { return e.Err }

// pool holds what is kept for one target between connections.
type pool struct {
	target Target

	mu   sync.Mutex
	pad  *padding // what the server sent last
	seq  uint64
	idle []*session // oldest first
}

var (
	poolsMu sync.Mutex
	pools   = map[Target]*pool{}
)

func poolFor(t Target) *pool {
	poolsMu.Lock()
	defer poolsMu.Unlock()
	p := pools[t]
	if p == nil {
		pad, err := parsePadding(initialPadding)
		if err != nil {
			panic(err)
		}
		p = &pool{target: t, pad: pad}
		pools[t] = p
	}
	return p
}

// Dial connects to the daemon of t through its AnyTLS server. Connections to one target share TLS sessions one after another.
func Dial(ctx context.Context, t Target) (net.Conn, error) {
	t, err := t.Normalize()
	if err != nil {
		return nil, err
	}
	if err := t.Check(); err != nil {
		return nil, err
	}
	p := poolFor(t)
	for s := p.take(); s != nil; s = p.take() {
		rctx, cancel := context.WithTimeout(ctx, reuseTimeout)
		conn, err := s.open(rctx, t.Daemon)
		cancel()
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		select {
		case <-s.done:
		default:
			// The session works, so the error is about the computer.
			return nil, err
		}
	}
	s, err := p.connect(ctx)
	if err != nil {
		return nil, err
	}
	return s.open(ctx, t.Daemon)
}

func (p *pool) connect(ctx context.Context) (*session, error) {
	p.mu.Lock()
	p.seq++
	seq, pad := p.seq, p.pad
	p.mu.Unlock()
	conn, err := dialTLS(ctx, p.target)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	s, err := newSession(conn, p.target.Password, pad, seq, p.put, p.setPadding)
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return s, nil
}

func dialTLS(ctx context.Context, t Target) (net.Conn, error) {
	host, _, err := net.SplitHostPort(t.Server)
	if err != nil {
		return nil, err
	}
	if t.SNI != "" {
		host = t.SNI
	}
	// The padding schedule sets the size of each write, which dynamic record sizing would cut up.
	cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, DynamicRecordSizingDisabled: true}
	if t.PinSHA256 != "" {
		cfg.InsecureSkipVerify = true // VerifyConnection compares the whole certificate instead.
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if got := fingerprint(cs.PeerCertificates[0].Raw); got != t.PinSHA256 {
				return &CertificateError{Fingerprint: got, Err: errors.New("it is not the one with the saved fingerprint")}
			}
			return nil
		}
	}
	conn, err := (&tls.Dialer{Config: cfg}).DialContext(ctx, "tcp", t.Server)
	var untrusted *tls.CertificateVerificationError
	if errors.As(err, &untrusted) && len(untrusted.UnverifiedCertificates) > 0 {
		return nil, &CertificateError{Fingerprint: fingerprint(untrusted.UnverifiedCertificates[0].Raw), Err: untrusted.Err}
	}
	if err != nil {
		return nil, fmt.Errorf("connect to the AnyTLS server: %w", err)
	}
	return conn, nil
}

func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

func (p *pool) setPadding(pad *padding) {
	p.mu.Lock()
	p.pad = pad
	p.mu.Unlock()
}

// take returns the newest kept session, which is no longer kept then.
func (p *pool) take() *session {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.idle) > 0 {
		s := p.idle[len(p.idle)-1]
		p.idle = p.idle[:len(p.idle)-1]
		select {
		case <-s.done:
		default:
			return s
		}
	}
	return nil
}

// put keeps s for the next stream, for a while.
func (p *pool) put(s *session) {
	now := time.Now()
	p.mu.Lock()
	s.idleSince = now
	i, _ := slices.BinarySearchFunc(p.idle, s.seq, func(o *session, seq uint64) int { return int(int64(o.seq) - int64(seq)) })
	p.idle = slices.Insert(p.idle, i, s)
	p.mu.Unlock()
	time.AfterFunc(idleTimeout, func() {
		p.mu.Lock()
		i := slices.Index(p.idle, s)
		expired := i >= 0 && s.idleSince.Equal(now)
		if expired {
			p.idle = slices.Delete(p.idle, i, i+1)
		}
		p.mu.Unlock()
		if expired {
			s.fail(net.ErrClosed)
		}
	})
}
