//go:build !js

// Package anytlstest runs a small AnyTLS server for tests.
package anytlstest

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// Server is an AnyTLS server on the loopback interface with a self-signed certificate. Set its options before the first connection.
type Server struct {
	Addr, Password string
	PinSHA256      string // fingerprint of its certificate
	// Legacy speaks version 1 of the protocol, which confirms nothing.
	Legacy bool
	// Mute takes streams and never answers.
	Mute atomic.Bool
	// Padding is a scheme to send to clients that have another one.
	Padding string
	// Sessions, Streams and Heartbeats count what clients opened and answered.
	Sessions, Streams, Heartbeats atomic.Int64

	mu       sync.Mutex
	conns    map[net.Conn]bool
	settings []string
	records  [][]int
}

// Start runs a server until the test ends.
func Start(t testing.TB, password string) *Server {
	t.Helper()
	// httptest brings a certificate for 127.0.0.1 and example.com.
	hs := httptest.NewUnstartedServer(nil)
	hs.StartTLS()
	cert := hs.TLS.Certificates[0]
	hs.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(cert.Certificate[0])
	s := &Server{Addr: ln.Addr().String(), Password: password, PinSHA256: hex.EncodeToString(sum[:]), conns: map[net.Conn]bool{}}
	t.Cleanup(func() { _ = ln.Close(); s.DropAll() })
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{cert}}))
		}
	}()
	return s
}

// Target reaches daemon through the server.
func (s *Server) Target(daemon string) anytls.Target {
	return anytls.Target{Server: s.Addr, Password: s.Password, PinSHA256: s.PinSHA256, Daemon: daemon}
}

// DropAll cuts every open connection.
func (s *Server) DropAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		_ = c.Close()
	}
}

// Settings returns the settings each session sent.
func (s *Server) Settings() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.settings...)
}

// Records returns, for each session, the sizes of the TLS records it sent, the sign-in first.
func (s *Server) Records() [][]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]int, len(s.records))
	for i, r := range s.records {
		out[i] = append([]int(nil), r...)
	}
	return out
}

// recordReader notes the size of each read. crypto/tls returns at most one record per Read.
type recordReader struct {
	s *Server
	i int
	r io.Reader
}

func (r *recordReader) Read(b []byte) (int, error) {
	n, err := r.r.Read(b)
	r.s.mu.Lock()
	if r.i < 0 {
		r.i = len(r.s.records)
		r.s.records = append(r.s.records, nil)
	}
	if n > 0 {
		r.s.records[r.i] = append(r.s.records[r.i], n)
	}
	r.s.mu.Unlock()
	return n, err
}

type conn struct {
	*Server
	c       net.Conn
	writeMu sync.Mutex
	mu      sync.Mutex
	streams map[uint32]net.Conn
}

func (c *conn) send(cmd byte, id uint32, data []byte) {
	b := binary.BigEndian.AppendUint32([]byte{cmd}, id)
	b = binary.BigEndian.AppendUint16(b, uint16(len(data)))
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, _ = c.c.Write(append(b, data...))
}

func (s *Server) serve(nc net.Conn) {
	s.mu.Lock()
	s.conns[nc] = true
	s.mu.Unlock()
	defer nc.Close()
	r := bufio.NewReaderSize(&recordReader{s: s, i: -1, r: nc}, 64<<10)
	head := make([]byte, sha256.Size+2)
	if _, err := io.ReadFull(r, head); err != nil {
		return
	}
	want := sha256.Sum256([]byte(s.Password))
	if !bytes.Equal(head[:sha256.Size], want[:]) {
		return
	}
	if _, err := r.Discard(int(binary.BigEndian.Uint16(head[sha256.Size:]))); err != nil {
		return
	}
	s.Sessions.Add(1)
	c := &conn{Server: s, c: nc, streams: map[uint32]net.Conn{}}
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, up := range c.streams {
			_ = up.Close()
		}
	}()
	for {
		var h [7]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return
		}
		id := binary.BigEndian.Uint32(h[1:])
		data := make([]byte, binary.BigEndian.Uint16(h[5:]))
		if _, err := io.ReadFull(r, data); err != nil {
			return
		}
		switch h[0] {
		case 4:
			s.mu.Lock()
			s.settings = append(s.settings, string(data))
			s.mu.Unlock()
			if !s.Legacy {
				c.send(10, 0, []byte("v=2"))
			}
			if s.Padding != "" {
				c.send(6, 0, []byte(s.Padding))
			}
			c.send(8, 0, nil)
		case 9:
			s.Heartbeats.Add(1)
		case 2:
			c.mu.Lock()
			up := c.streams[id]
			c.mu.Unlock()
			if up != nil {
				_, _ = up.Write(data)
				continue
			}
			s.Streams.Add(1)
			if s.Mute.Load() {
				continue
			}
			address, rest, err := readAddress(data)
			if err == nil {
				up, err = net.Dial("tcp", address)
			}
			if err != nil {
				if !s.Legacy {
					c.send(7, id, []byte(err.Error()))
				}
				continue
			}
			c.mu.Lock()
			c.streams[id] = up
			c.mu.Unlock()
			if !s.Legacy {
				c.send(7, id, nil)
			}
			_, _ = up.Write(rest)
			go func() {
				buf := make([]byte, 32<<10)
				for {
					n, err := up.Read(buf)
					if n > 0 {
						c.send(2, id, buf[:n])
					}
					if err != nil {
						if !errors.Is(err, net.ErrClosed) {
							c.send(3, id, nil)
						}
						return
					}
				}
			}()
		case 3:
			c.mu.Lock()
			up := c.streams[id]
			delete(c.streams, id)
			c.mu.Unlock()
			if up != nil {
				_ = up.Close()
			}
		}
	}
}

func readAddress(b []byte) (string, []byte, error) {
	bad := errors.New("bad address")
	if len(b) < 2 {
		return "", nil, bad
	}
	kind, b := b[0], b[1:]
	size := map[byte]int{1: 4, 3: int(b[0]), 4: 16}[kind]
	if kind == 3 {
		b = b[1:]
	}
	if size == 0 || len(b) < size+2 {
		return "", nil, bad
	}
	host := string(b[:size])
	if kind != 3 {
		ip, _ := netip.AddrFromSlice(b[:size])
		host = ip.String()
	}
	port := strconv.Itoa(int(binary.BigEndian.Uint16(b[size:])))
	return net.JoinHostPort(strings.TrimSpace(host), port), b[size+2:], nil
}
