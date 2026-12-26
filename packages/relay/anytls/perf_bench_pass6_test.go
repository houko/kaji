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

func BenchmarkAnyTLSSession_ReadThroughput_64KB(b *testing.B) {
	pad, err := parsePadding(initialPadding)
	if err != nil {
		b.Fatal(err)
	}
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	const msgSize = 64 * 1024
	const chunkSize = 16*1024 - headerSize
	// Pre-build one 64 KiB payload framed as 5 cmdPSH frames for stream 1.
	var framed []byte
	src := bytes.Repeat([]byte("R"), msgSize)
	for off := 0; off < len(src); off += chunkSize {
		end := min(off+chunkSize, len(src))
		framed = appendFrame(framed, cmdPSH, 1, src[off:end])
	}

	startWrite := make(chan struct{})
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
				go func(streamID uint32) {
					var reply []byte
					reply = appendFrame(reply, cmdServerSettings, 0, []byte("v=2\n"))
					reply = appendFrame(reply, cmdSYNACK, streamID, nil)
					if _, err := serverConn.Write(reply); err != nil {
						return
					}
					close(startWrite)
					for {
						if _, err := serverConn.Write(framed); err != nil {
							return
						}
					}
				}(id)
			}
		}
	}()
	_ = startWrite

	s, err := newSession(clientConn, "bench-password", pad, 1, func(*session) {}, func(*padding) {})
	if err != nil {
		b.Fatal(err)
	}
	st, err := s.open(context.Background(), "127.0.0.1:6767")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	dst := make([]byte, 8*1024)
	b.SetBytes(msgSize)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rem := msgSize
		for rem > 0 {
			n, err := st.Read(dst[:min(len(dst), rem)])
			if err != nil {
				b.Fatal(err)
			}
			rem -= n
		}
	}
	b.StopTimer()
	_ = clientConn.Close()
	<-serverDone
}
