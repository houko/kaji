package relay

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/coder/websocket"
)

// stream carries bytes over a transport's binary messages.
type stream struct {
	t      Transport
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	rest   []byte
}

// NewStream returns t's binary messages as one ordered byte stream, for a socket that carries a protocol of its own instead of a session. Text messages are skipped. One goroutine may read while another writes.
func NewStream(t Transport) io.ReadWriteCloser {
	ctx, cancel := context.WithCancel(context.Background())
	return &stream{t: t, ctx: ctx, cancel: cancel}
}

func (s *stream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(s.rest) == 0 {
		typ, data, err := s.t.Read(s.ctx)
		if err != nil {
			var closed websocket.CloseError
			if s.ctx.Err() != nil || errors.As(err, &closed) && closed.Code == websocket.StatusNormalClosure {
				return 0, io.EOF
			}
			return 0, err
		}
		if typ == websocket.MessageBinary {
			s.rest = data
		}
	}
	n := copy(p, s.rest)
	s.rest = s.rest[n:]
	return n, nil
}

// maxStreamMessage keeps each message well under the sockets' read limit.
const maxStreamMessage = 256 << 10

func (s *stream) Write(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		chunk := p[written:min(len(p), written+maxStreamMessage)]
		if err := s.t.Write(s.ctx, websocket.MessageBinary, chunk); err != nil {
			return written, err
		}
		written += len(chunk)
	}
	return written, nil
}

func (s *stream) Close() error {
	var err error
	s.once.Do(func() {
		err = s.t.Close(websocket.StatusNormalClosure, "")
		s.cancel()
	})
	return err
}
