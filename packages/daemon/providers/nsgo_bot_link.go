//go:build !js

package providers

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	agio "github.com/nsgo-dev/nsgo-agio"
	"github.com/nsgo-dev/nsgo-agio/agent"
	"github.com/nsgo-dev/nsgo-agio/wire"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NSGo Bot serves every stream on one TLS port: the connection's ALPN protocol names the stream, and the client opens it with a token after it has recognized the server by its certificate.
const (
	nsgoBotChatStream = "nsgo-bot-chat/1"
	// nsgoBotConversation is the ID of the one conversation a bot has.
	nsgoBotConversation = "bot"
	// nsgoBotOpenTimeout bounds connecting until the conversation is there.
	nsgoBotOpenTimeout = 15 * time.Second
	// nsgoBotMaxField bounds the token and the reason of a refusal.
	nsgoBotMaxField = 1024
)

// The server's answers to the token.
const (
	nsgoBotAccepted   = 0
	nsgoBotRefused    = 1
	nsgoBotWrongToken = 2
)

var (
	errNSGoBotNotConfigured = errors.New("NSGo Bot is not connected yet: add its address and access code in Settings > Providers")
	errNSGoBotAccess        = errors.New("the access code is not what `nsgo-bot-server connect` prints on the bot's computer")
	errNSGoBotAddress       = errors.New("the address must be a host name or IP address, with a port only if it differs from the bot's own")
	errNSGoBotFingerprint   = errors.New("what answers at this address is not the NSGo Bot of the access code")
	errNSGoBotToken         = errors.New("NSGo Bot no longer accepts this access code: run `nsgo-bot-server connect` on its computer for the present one")
)

// nsgoBotRefusedError says that the server accepts the token but not the stream.
type nsgoBotRefusedError struct{ reason string }

func (e *nsgoBotRefusedError) Error() string { return "NSGo Bot refused the connection: " + e.reason }

// nsgoBotEndpoint is a bot as Kaji reaches it.
type nsgoBotEndpoint struct {
	addr string
	// fingerprint is the hex SHA-256 of the only certificate accepted.
	fingerprint string
	token       string
}

func newNSGoBotEndpoint(env map[string]string, options map[string]any) (nsgoBotEndpoint, error) {
	address := strings.TrimSpace(optionString(options, protocol.NSGoBotOptionAddress))
	code := strings.TrimSpace(env[protocol.NSGoBotAccessEnv])
	if address == "" || code == "" {
		return nsgoBotEndpoint{}, errNSGoBotNotConfigured
	}
	var access struct {
		Port        int    `json:"port"`
		Fingerprint string `json:"fingerprint"`
		Token       string `json:"token"`
	}
	// The error would quote the code, which holds the token.
	if json.Unmarshal([]byte(code), &access) != nil || access.Token == "" || len(access.Token) > nsgoBotMaxField || access.Port < 1 || access.Port > 65535 {
		return nsgoBotEndpoint{}, errNSGoBotAccess
	}
	if sum, err := hex.DecodeString(access.Fingerprint); err != nil || len(sum) != sha256.Size {
		return nsgoBotEndpoint{}, errNSGoBotAccess
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		host, port = strings.TrimSuffix(strings.TrimPrefix(address, "["), "]"), strconv.Itoa(access.Port)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(host, "/@[] ") || strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return nsgoBotEndpoint{}, errNSGoBotAddress
	}
	return nsgoBotEndpoint{addr: net.JoinHostPort(host, port), fingerprint: strings.ToLower(access.Fingerprint), token: access.Token}, nil
}

// dial opens the chat stream. ctx bounds only the opening.
func (e nsgoBotEndpoint) dial(ctx context.Context) (net.Conn, error) {
	d := tls.Dialer{
		// A computer that vanished without a word is noticed in half a minute.
		NetDialer: &net.Dialer{KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: 15 * time.Second, Interval: 5 * time.Second, Count: 3}},
		Config: &tls.Config{
			MinVersion: tls.VersionTLS13,
			NextProtos: []string{nsgoBotChatStream},
			// The certificate is self-signed: it is known by its fingerprint instead of by who issued it. The token is not sent to any other server.
			InsecureSkipVerify: true,
			VerifyConnection: func(cs tls.ConnectionState) error {
				sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
				if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(e.fingerprint)) != 1 {
					return errNSGoBotFingerprint
				}
				return nil
			},
		},
	}
	conn, err := d.DialContext(ctx, "tcp", e.addr)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	err = nsgoBotOpen(conn, e.token)
	if !stop() {
		err = ctx.Err()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// nsgoBotOpen sends the token and reads the answer.
func nsgoBotOpen(conn io.ReadWriter, token string) error {
	if _, err := conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(token))), token...)); err != nil {
		return err
	}
	var status [1]byte
	if _, err := io.ReadFull(conn, status[:]); err != nil {
		return err
	}
	switch status[0] {
	case nsgoBotAccepted:
		return nil
	case nsgoBotWrongToken:
		return errNSGoBotToken
	case nsgoBotRefused:
		var size [2]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return err
		}
		n := binary.BigEndian.Uint16(size[:])
		if n > nsgoBotMaxField {
			return errors.New("NSGo Bot refused the connection")
		}
		reason := make([]byte, n)
		if _, err := io.ReadFull(conn, reason); err != nil {
			return err
		}
		return &nsgoBotRefusedError{reason: string(reason)}
	}
	return fmt.Errorf("NSGo Bot answered with the unknown status %d", status[0])
}

// nsgoBotLink is an open chat stream whose conversation is known.
type nsgoBotLink struct {
	*wire.Client
	// changed holds one value while there is news.
	changed chan struct{}
}

// connect opens the chat stream and waits for the conversation. ctx bounds only that.
func (e nsgoBotEndpoint) connect(ctx context.Context) (*nsgoBotLink, error) {
	ctx, cancel := context.WithTimeout(ctx, nsgoBotOpenTimeout)
	defer cancel()
	conn, err := e.dial(ctx)
	if err != nil {
		return nil, e.unreachable(err)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	client, err := wire.Connect(conn, "")
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, e.unreachable(err)
	}
	l := &nsgoBotLink{Client: client, changed: make(chan struct{}, 1)}
	client.Watch(func() {
		select {
		case l.changed <- struct{}{}:
		default:
		}
	})
	for l.conversation() == nil {
		select {
		case <-l.changed:
		case <-client.Done():
			client.Close()
			return nil, e.unreachable(errors.New("the connection ended"))
		case <-ctx.Done():
			client.Close()
			return nil, e.unreachable(ctx.Err())
		}
	}
	return l, nil
}

// connectAgain retries connect until it succeeds, cannot any more, or nsgoBotReconnectFor is over.
func (e nsgoBotEndpoint) connectAgain(ctx context.Context) (*nsgoBotLink, error) {
	began := time.Now()
	for wait := nsgoBotMinRetry; ; wait = min(2*wait, nsgoBotMaxRetry) {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		link, err := e.connect(ctx)
		switch {
		case err == nil:
			return link, nil
		case ctx.Err() != nil:
			return nil, ctx.Err()
		// A wrong certificate does not end the attempts: on another network, another computer may have the bot's address.
		case errors.Is(err, errNSGoBotToken):
			return nil, err
		case time.Since(began) > nsgoBotReconnectFor:
			return nil, fmt.Errorf("the connection was lost for good, though the bot may have finished: %w", err)
		}
	}
}

// unreachable words why connecting failed. What the bot itself or its certificate says stands alone; anything else names the address, which is where the user looks for the mistake.
func (e nsgoBotEndpoint) unreachable(err error) error {
	var refused *nsgoBotRefusedError
	switch {
	case errors.As(err, &refused), errors.Is(err, errNSGoBotToken), errors.Is(err, errNSGoBotFingerprint), errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("NSGo Bot did not answer at %s: check the address and that its computer is on and in reach: %w", e.addr, err)
	}
	return fmt.Errorf("NSGo Bot cannot be reached at %s: check the address and that its server runs: %w", e.addr, err)
}

// model is the one the bot is set to, always with a name, or false if it has none.
func (l *nsgoBotLink) model() (agent.Model, bool) {
	s := l.State()
	m, ok := s.Model(s.Conversation(nsgoBotConversation).Model)
	if models := s.Models(); !ok && len(models) > 0 {
		m, ok = models[0], true
	}
	m.Name = cmp.Or(m.Name, m.ID)
	return m, ok
}

func (l *nsgoBotLink) conversation() *agio.Conversation {
	s := l.State()
	return s.Conversation(nsgoBotConversation)
}
