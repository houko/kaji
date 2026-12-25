//go:build !js

package anytls

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
)

func BenchmarkPaddingSplit_AfterStop(b *testing.B) {
	pad, err := parsePadding(initialPadding)
	if err != nil {
		b.Fatal(err)
	}
	data := make([]byte, 16*1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = pad.split(20, data)
	}
}

func BenchmarkPaddingSplit_Padded(b *testing.B) {
	pad, err := parsePadding(initialPadding)
	if err != nil {
		b.Fatal(err)
	}
	data := make([]byte, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = pad.split(2, data)
	}
}

func BenchmarkAnyTLSSession_StreamThroughput_64KB(b *testing.B) {
	pad, err := parsePadding(initialPadding)
	if err != nil {
		b.Fatal(err)
	}
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	// Minimal in-memory AnyTLS v2 server that accepts auth, confirms stream 1, and drains frames.
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		authHead := make([]byte, 34)
		if _, err := io.ReadFull(serverConn, authHead); err != nil {
			return
		}
		fill := binary.BigEndian.Uint16(authHead[32:34])
		if fill > 0 {
			if _, err := io.CopyN(io.Discard, serverConn, int64(fill)); err != nil {
				return
			}
		}
		var hdr [headerSize]byte
		buf := make([]byte, maxPayload)
		sentAck := false
		for {
			if _, err := io.ReadFull(serverConn, hdr[:]); err != nil {
				return
			}
			id := binary.BigEndian.Uint32(hdr[1:5])
			n := binary.BigEndian.Uint16(hdr[5:7])
			if _, err := io.ReadFull(serverConn, buf[:n]); err != nil {
				return
			}
			if hdr[0] == cmdSYN && !sentAck {
				sentAck = true
				var reply []byte
				reply = appendFrame(reply, cmdServerSettings, 0, []byte("v=2\n"))
				reply = appendFrame(reply, cmdSYNACK, id, nil)
				_, _ = serverConn.Write(reply)
			}
		}
	}()

	s, err := newSession(clientConn, "bench-password", pad, 1, func(*session) {}, func(*padding) {})
	if err != nil {
		b.Fatal(err)
	}
	st, err := s.open(context.Background(), "127.0.0.1:6767")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	payload := bytes.Repeat([]byte("A"), 64*1024)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.Write(payload); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	_ = clientConn.Close()
	<-serverDone
}
