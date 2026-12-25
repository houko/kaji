package stdiorpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/sourcegraph/jsonrpc2"
)

// Options configure a Conn.
type Options struct {
	// Name prefixes request errors, as in "acp session/prompt: ..."; empty leaves just the method.
	Name string
	// StringIDs sends request ids as decimal strings ("1", "2", ...) instead of numbers, as Codex app-server clients do.
	StringIDs bool
	// Handle receives every request and notification from the peer, in arrival order, on the read goroutine: a handler that blocks holds back every later message, so one that waits (a permission prompt) must reply from its own goroutine. Nil refuses requests with method-not-found and drops notifications.
	Handle func(r *Request)
	// OnInvalidLine sees an output line that is not a JSON-RPC message; the line is skipped either way, since agent CLIs print banners and logs on stdout.
	OnInvalidLine func(line []byte, err error)
	// OnUnmatchedResponse sees a response that answers no pending request, such as an error with a null id.
	OnUnmatchedResponse func(resp *jsonrpc2.Response)
}

// Conn is a JSON-RPC 2.0 connection over a child process's newline-delimited stdin and stdout.
type Conn struct {
	rpc    *jsonrpc2.Conn
	stream *lineStream
	opts   Options
	nextID atomic.Uint64
}

// New starts reading r (the peer's stdout) and writes requests to w (its stdin). Request ids start at 1, since some peers treat a falsy id 0 as a notification.
func New(w io.WriteCloser, r io.Reader, opts Options) *Conn {
	c := &Conn{opts: opts, stream: &lineStream{w: w, r: bufio.NewReaderSize(r, 64*1024), onInvalid: opts.OnInvalidLine, drained: make(chan struct{})}}
	connOpts := []jsonrpc2.ConnOpt{jsonrpc2.SetLogger(log.New(io.Discard, "", 0))}
	if opts.OnUnmatchedResponse != nil {
		connOpts = append(connOpts, jsonrpc2.OnRecv(func(req *jsonrpc2.Request, resp *jsonrpc2.Response) {
			// jsonrpc2 passes the matching request with every answered response, so a response without one answers nothing.
			if req == nil && resp != nil {
				opts.OnUnmatchedResponse(resp)
			}
		}))
	}
	c.rpc = jsonrpc2.NewConn(context.Background(), c.stream, handler{opts.Handle}, connOpts...)
	return c
}

// Call sends a request and waits for its result. A nil params omits the member. When the peer's output ends first the error wraps the read failure, or is io.EOF when the output simply ended.
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	n := c.nextID.Add(1)
	id := jsonrpc2.ID{Num: n}
	if c.opts.StringIDs {
		id = jsonrpc2.ID{Str: strconv.FormatUint(n, 10), IsString: true}
	}
	var result json.RawMessage
	err := c.rpc.Call(ctx, method, params, &result, jsonrpc2.PickID(id))
	if err == nil {
		return result, nil
	}
	var rpcErr *jsonrpc2.Error
	switch {
	case errors.As(err, &rpcErr):
		e := &Error{name: c.opts.Name, Method: method, Code: rpcErr.Code, Message: rpcErr.Message}
		if rpcErr.Data != nil {
			e.Data = *rpcErr.Data
		}
		return nil, e
	case errors.Is(err, jsonrpc2.ErrClosed):
		if readErr := c.Err(); readErr != nil {
			return nil, fmt.Errorf("%s: %w", c.label(method), readErr)
		}
		return nil, io.EOF
	}
	return nil, err
}

// Notify sends a notification. A nil params omits the member.
func (c *Conn) Notify(method string, params any) error {
	return c.rpc.Notify(context.Background(), method, params)
}

// Close closes the peer's stdin and fails pending calls; reading goes on until the peer's output ends, so Drained still reports when every message was handled.
func (c *Conn) Close() error {
	if err := c.rpc.Close(); err != nil && !errors.Is(err, jsonrpc2.ErrClosed) {
		return err
	}
	return nil
}

// Drained is closed once the peer's output has ended and every message read from it was handled.
func (c *Conn) Drained() <-chan struct{} { return c.stream.drained }

// Err is the failure that stopped reading the peer's output, nil while it is read or when it simply ended.
func (c *Conn) Err() error {
	c.stream.mu.Lock()
	defer c.stream.mu.Unlock()
	if c.stream.err == nil {
		return nil
	}
	return fmt.Errorf("reading %s output: %w", nonEmpty(c.opts.Name, "peer"), c.stream.err)
}

func (c *Conn) label(method string) string {
	if c.opts.Name == "" {
		return method
	}
	return c.opts.Name + " " + method
}

// Request is a request or notification the peer sent.
type Request struct {
	Method string
	// Params is the raw params member; nil when it was absent.
	Params json.RawMessage
	// ID identifies a request; Notif marks a notification, which takes no reply.
	ID    jsonrpc2.ID
	Notif bool

	conn *jsonrpc2.Conn
	ctx  context.Context
}

// Reply answers a request: with result when err is nil, otherwise with err, whose code is kept when it is a *jsonrpc2.Error and is -32000 (server error) otherwise. Replying to a notification does nothing.
func (r *Request) Reply(result any, err error) error {
	if r.Notif {
		return nil
	}
	if err != nil {
		var rpcErr *jsonrpc2.Error
		if !errors.As(err, &rpcErr) {
			rpcErr = &jsonrpc2.Error{Code: -32000, Message: err.Error()}
		}
		return r.conn.ReplyWithError(r.ctx, r.ID, rpcErr)
	}
	return r.conn.Reply(r.ctx, r.ID, result)
}

// MethodNotFound is the error that refuses a request this client does not serve.
func MethodNotFound(message string) error {
	return &jsonrpc2.Error{Code: jsonrpc2.CodeMethodNotFound, Message: message}
}

// InvalidParams is the error that rejects a request's params.
func InvalidParams(message string) error {
	return &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: message}
}

type handler struct{ handle func(r *Request) }

func (h handler) Handle(ctx context.Context, conn *jsonrpc2.Conn, req *jsonrpc2.Request) {
	r := &Request{Method: req.Method, ID: req.ID, Notif: req.Notif, conn: conn, ctx: ctx}
	if req.Params != nil {
		r.Params = *req.Params
	}
	if h.handle == nil {
		_ = r.Reply(nil, MethodNotFound("method not supported: "+req.Method))
		return
	}
	h.handle(r)
}

// Error is an error response to a request, keeping the error's data member.
type Error struct {
	Method  string
	Code    int64
	Message string
	// Data is the raw data member, nil when the peer sent none.
	Data json.RawMessage

	name string
}

// maxErrorData bounds how much of an error's data the message carries; Data keeps all of it.
const maxErrorData = 2048

func (e *Error) Error() string {
	s := e.Method + ": " + e.Message
	if e.name != "" {
		s = e.name + " " + s
	}
	if detail := e.dataText(); detail != "" {
		s += " (" + detail + ")"
	}
	return s
}

// dataText renders the data member for the message: a JSON string as its text, anything else as compact JSON.
func (e *Error) dataText() string {
	raw := bytes.TrimSpace(e.Data)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var buf bytes.Buffer
		if json.Compact(&buf, raw) != nil {
			return ""
		}
		text = buf.String()
	}
	if len(text) > maxErrorData {
		// Cut on a rune boundary so the message stays valid UTF-8.
		cut := maxErrorData
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	return text
}

type pooledLineEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var lineEncoderPool = sync.Pool{
	New: func() any {
		pe := &pooledLineEncoder{}
		pe.buf.Grow(1024)
		pe.enc = json.NewEncoder(&pe.buf)
		return pe
	},
}

const maxPooledLineBufCap = 256 << 10

// lineStream is a jsonrpc2.ObjectStream of newline-delimited JSON with no cap on line length. It skips lines that are not JSON-RPC messages and records the failure that ends reading.
type lineStream struct {
	w         io.WriteCloser
	r         *bufio.Reader
	onInvalid func(line []byte, err error)

	// next is the read error that came with the last decoded message, returned by the following read.
	next    error
	lineBuf []byte

	mu      sync.Mutex
	err     error
	drained chan struct{}
	once    sync.Once
}

func (s *lineStream) readLine() ([]byte, error) {
	frag, err := s.r.ReadSlice('\n')
	if err != bufio.ErrBufferFull {
		return frag, err
	}
	s.lineBuf = append(s.lineBuf[:0], frag...)
	for err == bufio.ErrBufferFull {
		frag, err = s.r.ReadSlice('\n')
		s.lineBuf = append(s.lineBuf, frag...)
	}
	return s.lineBuf, err
}

func (s *lineStream) ReadObject(v any) error {
	for {
		var line []byte
		err := s.next
		if err == nil {
			line, err = s.readLine()
		}
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			uerr := json.Unmarshal(trimmed, v)
			if uerr == nil {
				s.next = err
				return nil
			}
			// A failed decode can leave v half filled, which would misroute the next message decoded into it.
			reflect.ValueOf(v).Elem().SetZero()
			if s.onInvalid != nil {
				s.onInvalid(bytes.Clone(trimmed), uerr)
			}
		}
		if err != nil {
			s.mu.Lock()
			s.err = readFailure(err)
			s.mu.Unlock()
			// jsonrpc2 reads the next message only after handling the previous one, so every message has been handled by now.
			s.once.Do(func() { close(s.drained) })
			return err
		}
	}
}

func (s *lineStream) WriteObject(v any) error {
	pe := lineEncoderPool.Get().(*pooledLineEncoder)
	pe.buf.Reset()
	err := pe.enc.Encode(v)
	if err != nil {
		if pe.buf.Cap() <= maxPooledLineBufCap {
			lineEncoderPool.Put(pe)
		}
		return err
	}
	_, werr := s.w.Write(pe.buf.Bytes())
	if pe.buf.Cap() <= maxPooledLineBufCap {
		lineEncoderPool.Put(pe)
	}
	if werr != nil {
		return &peerGoneError{werr}
	}
	return nil
}

// peerGoneError is a write the peer no longer reads. It is an io.EOF like the end of the peer's output, since which of the two a call meets first is chance.
type peerGoneError struct{ err error }

func (e *peerGoneError) Error() string   { return e.err.Error() }
func (e *peerGoneError) Unwrap() []error { return []error{io.EOF, e.err} }

func (s *lineStream) Close() error { return s.w.Close() }

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
