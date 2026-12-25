package stdiorpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

type rpcResult struct {
	raw json.RawMessage
	err error
}

type pendingCall struct {
	done chan rpcResult
}

// Conn is a JSON-RPC 2.0 connection over a child process's newline-delimited stdin and stdout.
type Conn struct {
	w      io.WriteCloser
	opts   Options
	nextID atomic.Uint64

	sendMu     sync.Mutex
	mu         sync.Mutex
	closed     bool
	readErr    error
	pending    map[jsonrpc2.ID]*pendingCall
	drained    chan struct{}
	closeWOnce sync.Once
}

var bufioReaderPool = sync.Pool{
	New: func() any {
		return bufio.NewReaderSize(nil, 64*1024)
	},
}

// New starts reading r (the peer's stdout) and writes requests to w (its stdin). Request ids start at 1, since some peers treat a falsy id 0 as a notification.
func New(w io.WriteCloser, r io.Reader, opts Options) *Conn {
	c := &Conn{
		w:       w,
		opts:    opts,
		pending: make(map[jsonrpc2.ID]*pendingCall, 8),
		drained: make(chan struct{}),
	}
	br := bufioReaderPool.Get().(*bufio.Reader)
	br.Reset(r)
	go c.readLoop(br)
	return c
}

// Call sends a request and waits for its result. A nil params omits the member. When the peer's output ends first the error wraps the read failure, or is io.EOF when the output simply ended.
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	n := c.nextID.Add(1)
	id := jsonrpc2.ID{Num: n}
	if c.opts.StringIDs {
		id = jsonrpc2.ID{Str: strconv.FormatUint(n, 10), IsString: true}
	}
	call := &pendingCall{done: make(chan rpcResult, 1)}

	c.sendMu.Lock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.sendMu.Unlock()
		return nil, c.closedCallErr(method)
	}
	c.pending[id] = call
	c.mu.Unlock()

	werr := c.writeRequestLocked(&id, method, params)
	c.sendMu.Unlock()
	if werr != nil {
		c.mu.Lock()
		delete(c.pending, id)
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return nil, c.closedCallErr(method)
		}
		return nil, werr
	}

	select {
	case <-ctx.Done():
		c.mu.Lock()
		if c.pending[id] == call {
			delete(c.pending, id)
		}
		c.mu.Unlock()
		return nil, ctx.Err()
	case res := <-call.done:
		if res.err == nil {
			return res.raw, nil
		}
		var rpcErr *jsonrpc2.Error
		switch {
		case errors.As(res.err, &rpcErr):
			e := &Error{name: c.opts.Name, Method: method, Code: rpcErr.Code, Message: rpcErr.Message}
			if rpcErr.Data != nil {
				e.Data = *rpcErr.Data
			}
			return nil, e
		case errors.Is(res.err, jsonrpc2.ErrClosed):
			return nil, c.closedCallErr(method)
		}
		return nil, res.err
	}
}

func (c *Conn) closedCallErr(method string) error {
	if readErr := c.Err(); readErr != nil {
		return fmt.Errorf("%s: %w", c.label(method), readErr)
	}
	return io.EOF
}

// Notify sends a notification. A nil params omits the member.
func (c *Conn) Notify(method string, params any) error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return jsonrpc2.ErrClosed
	}
	return c.writeRequestLocked(nil, method, params)
}

func (c *Conn) closeW() error {
	var err error
	c.closeWOnce.Do(func() {
		err = c.w.Close()
	})
	return err
}

func (c *Conn) failPendingLocked() {
	for id, call := range c.pending {
		delete(c.pending, id)
		call.done <- rpcResult{err: jsonrpc2.ErrClosed}
	}
}

// Close closes the peer's stdin and fails pending calls; reading goes on until the peer's output ends, so Drained still reports when every message was handled.
func (c *Conn) Close() error {
	c.mu.Lock()
	already := c.closed
	c.closed = true
	c.failPendingLocked()
	c.mu.Unlock()
	if already {
		return nil
	}
	if err := c.closeW(); err != nil && !errors.Is(err, jsonrpc2.ErrClosed) {
		return err
	}
	return nil
}

// Drained is closed once the peer's output has ended and every message read from it was handled.
func (c *Conn) Drained() <-chan struct{} { return c.drained }

// Err is the failure that stopped reading the peer's output, nil while it is read or when it simply ended.
func (c *Conn) Err() error {
	c.mu.Lock()
	err := c.readErr
	c.mu.Unlock()
	if err == nil {
		return nil
	}
	return fmt.Errorf("reading %s output: %w", nonEmpty(c.opts.Name, "peer"), err)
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

	conn *Conn
}

// Reply answers a request: with result when err is nil, otherwise with err, whose code is kept when it is a *jsonrpc2.Error and is -32000 (server error) otherwise. Replying to a notification does nothing.
func (r *Request) Reply(result any, err error) error {
	if r.Notif {
		return nil
	}
	if r.conn == nil {
		return jsonrpc2.ErrClosed
	}
	r.conn.sendMu.Lock()
	defer r.conn.sendMu.Unlock()
	r.conn.mu.Lock()
	closed := r.conn.closed
	r.conn.mu.Unlock()
	if closed {
		return jsonrpc2.ErrClosed
	}
	if err != nil {
		var rpcErr *jsonrpc2.Error
		if !errors.As(err, &rpcErr) {
			rpcErr = &jsonrpc2.Error{Code: -32000, Message: err.Error()}
		}
		return r.conn.writeResponseLocked(r.ID, nil, rpcErr)
	}
	return r.conn.writeResponseLocked(r.ID, result, nil)
}

// MethodNotFound is the error that refuses a request this client does not serve.
func MethodNotFound(message string) error {
	return &jsonrpc2.Error{Code: jsonrpc2.CodeMethodNotFound, Message: message}
}

// InvalidParams is the error that rejects a request's params.
func InvalidParams(message string) error {
	return &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: message}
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

func releaseLineEncoder(pe *pooledLineEncoder) {
	if pe.buf.Cap() <= maxPooledLineBufCap {
		lineEncoderPool.Put(pe)
	}
}

func appendJSONString(pe *pooledLineEncoder, s string) {
	simple := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			simple = false
			break
		}
	}
	if simple {
		pe.buf.WriteByte('"')
		pe.buf.WriteString(s)
		pe.buf.WriteByte('"')
		return
	}
	_ = pe.enc.Encode(s)
	if b := pe.buf.Bytes(); len(b) > 0 && b[len(b)-1] == '\n' {
		pe.buf.Truncate(len(b) - 1)
	}
}

func appendJSONID(pe *pooledLineEncoder, id jsonrpc2.ID) {
	if id.IsString {
		appendJSONString(pe, id.Str)
		return
	}
	var numBuf [24]byte
	pe.buf.Write(strconv.AppendUint(numBuf[:0], id.Num, 10))
}

func encodeCompactValue(pe *pooledLineEncoder, v any) error {
	if raw, ok := v.(json.RawMessage); ok {
		if len(raw) == 0 {
			pe.buf.WriteString("null")
		} else {
			pe.buf.Write(raw)
		}
		return nil
	}
	if err := pe.enc.Encode(v); err != nil {
		return err
	}
	if b := pe.buf.Bytes(); len(b) > 0 && b[len(b)-1] == '\n' {
		pe.buf.Truncate(len(b) - 1)
	}
	return nil
}

func (c *Conn) writeRequestLocked(id *jsonrpc2.ID, method string, params any) error {
	pe := lineEncoderPool.Get().(*pooledLineEncoder)
	pe.buf.Reset()
	pe.buf.WriteString(`{"jsonrpc":"2.0"`)
	if id != nil {
		pe.buf.WriteString(`,"id":`)
		appendJSONID(pe, *id)
	}
	pe.buf.WriteString(`,"method":`)
	appendJSONString(pe, method)
	if params != nil {
		pe.buf.WriteString(`,"params":`)
		if err := encodeCompactValue(pe, params); err != nil {
			releaseLineEncoder(pe)
			return err
		}
	}
	pe.buf.WriteString("}\n")
	_, werr := c.w.Write(pe.buf.Bytes())
	releaseLineEncoder(pe)
	if werr != nil {
		return &peerGoneError{werr}
	}
	return nil
}

func (c *Conn) writeResponseLocked(id jsonrpc2.ID, result any, rpcErr *jsonrpc2.Error) error {
	pe := lineEncoderPool.Get().(*pooledLineEncoder)
	pe.buf.Reset()
	pe.buf.WriteString(`{"jsonrpc":"2.0","id":`)
	appendJSONID(pe, id)
	if rpcErr != nil {
		pe.buf.WriteString(`,"error":`)
		if err := encodeCompactValue(pe, rpcErr); err != nil {
			releaseLineEncoder(pe)
			return err
		}
	} else {
		pe.buf.WriteString(`,"result":`)
		if result == nil {
			pe.buf.WriteString("null")
		} else if err := encodeCompactValue(pe, result); err != nil {
			releaseLineEncoder(pe)
			return err
		}
	}
	pe.buf.WriteString("}\n")
	_, werr := c.w.Write(pe.buf.Bytes())
	releaseLineEncoder(pe)
	if werr != nil {
		return &peerGoneError{werr}
	}
	return nil
}

// wireID decodes a JSON-RPC id (number, string, or null) in a single pass with minimal allocations.
type wireID struct {
	present bool
	isNull  bool
	id      jsonrpc2.ID
}

func (w *wireID) UnmarshalJSON(b []byte) error {
	b = trimASCIISpaceBytes(b)
	w.present = true
	if len(b) == 4 && string(b) == "null" {
		w.isNull = true
		w.id = jsonrpc2.ID{}
		return nil
	}
	if len(b) >= 2 && b[0] == '"' && b[len(b)-1] == '"' {
		inner := b[1 : len(b)-1]
		if bytes.IndexByte(inner, '\\') < 0 {
			w.id = jsonrpc2.ID{Str: string(inner), IsString: true}
			return nil
		}
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		w.id = jsonrpc2.ID{Str: s, IsString: true}
		return nil
	}
	if n, ok := parseUintBytes(b); ok {
		w.id = jsonrpc2.ID{Num: n}
		return nil
	}
	if len(b) > 0 && b[0] == '-' {
		if n, err := strconv.ParseInt(string(b), 10, 64); err == nil {
			w.id = jsonrpc2.ID{Num: uint64(n)}
			return nil
		}
	}
	return fmt.Errorf("jsonrpc2: unexpected ID %s", string(b))
}

type wireMethod struct {
	present bool
	val     string
}

func (m *wireMethod) UnmarshalJSON(b []byte) error {
	b = trimASCIISpaceBytes(b)
	if len(b) < 2 || b[0] != '"' || b[len(b)-1] != '"' {
		return errors.New("jsonrpc2: method must be a string")
	}
	m.present = true
	inner := b[1 : len(b)-1]
	if bytes.IndexByte(inner, '\\') < 0 {
		m.val = string(inner)
		return nil
	}
	return json.Unmarshal(b, &m.val)
}

type wireMessage struct {
	ID     wireID          `json:"id"`
	Method wireMethod      `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *jsonrpc2.Error `json:"error"`
}

var (
	errUnknownRPCMessage = errors.New("jsonrpc2: unable to determine message type (request or response)")
	jsonNullBytes        = json.RawMessage("null")
)

func trimASCIISpaceBytes(b []byte) []byte {
	start := 0
	for start < len(b) && (b[start] == ' ' || b[start] == '\t' || b[start] == '\r' || b[start] == '\n') {
		start++
	}
	end := len(b)
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\r' || b[end-1] == '\n') {
		end--
	}
	return b[start:end]
}

func parseUintBytes(b []byte) (uint64, bool) {
	if len(b) == 0 || len(b) > 20 {
		return 0, false
	}
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if n > (1<<64-1-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}

func readLine(br *bufio.Reader, lineBuf *[]byte) ([]byte, error) {
	frag, err := br.ReadSlice('\n')
	if err != bufio.ErrBufferFull {
		return frag, err
	}
	*lineBuf = append((*lineBuf)[:0], frag...)
	for err == bufio.ErrBufferFull {
		frag, err = br.ReadSlice('\n')
		*lineBuf = append(*lineBuf, frag...)
	}
	return *lineBuf, err
}

func (c *Conn) readLoop(br *bufio.Reader) {
	var (
		lineBuf []byte
		msg     wireMessage
	)
	defer func() {
		br.Reset(nil)
		bufioReaderPool.Put(br)
		close(c.drained)
	}()
	for {
		line, err := readLine(br, &lineBuf)
		if trimmed := trimASCIISpaceBytes(line); len(trimmed) > 0 {
			c.dispatchLine(trimmed, &msg)
		}
		if err != nil {
			c.mu.Lock()
			c.readErr = readFailure(err)
			c.closed = true
			c.failPendingLocked()
			c.mu.Unlock()
			_ = c.closeW()
			return
		}
	}
}

func (c *Conn) dispatchLine(trimmed []byte, msg *wireMessage) {
	if trimmed[0] != '{' {
		if c.opts.OnInvalidLine != nil {
			c.opts.OnInvalidLine(bytes.Clone(trimmed), errUnknownRPCMessage)
		}
		return
	}
	*msg = wireMessage{}
	if uerr := json.Unmarshal(trimmed, msg); uerr != nil {
		if c.opts.OnInvalidLine != nil {
			c.opts.OnInvalidLine(bytes.Clone(trimmed), uerr)
		}
		return
	}
	isRequest := msg.Method.present
	isResponse := len(msg.Result) > 0 || msg.Error != nil
	if isRequest == isResponse {
		if c.opts.OnInvalidLine != nil {
			c.opts.OnInvalidLine(bytes.Clone(trimmed), errUnknownRPCMessage)
		}
		return
	}

	if isRequest {
		r := &Request{
			Method: msg.Method.val,
			Params: msg.Params,
			ID:     msg.ID.id,
			Notif:  !msg.ID.present || msg.ID.isNull,
			conn:   c,
		}
		if c.opts.Handle == nil {
			_ = r.Reply(nil, MethodNotFound("method not supported: "+r.Method))
			return
		}
		c.opts.Handle(r)
		return
	}

	id := msg.ID.id
	c.mu.Lock()
	call := c.pending[id]
	if call != nil {
		delete(c.pending, id)
	}
	c.mu.Unlock()

	if call == nil {
		if c.opts.OnUnmatchedResponse != nil {
			resp := &jsonrpc2.Response{ID: id, Error: msg.Error}
			if len(msg.Result) > 0 {
				res := msg.Result
				resp.Result = &res
			} else if msg.Error == nil {
				res := jsonNullBytes
				resp.Result = &res
			}
			c.opts.OnUnmatchedResponse(resp)
		}
		return
	}

	if msg.Error != nil {
		call.done <- rpcResult{err: msg.Error}
		return
	}
	raw := msg.Result
	if len(raw) == 0 {
		raw = jsonNullBytes
	}
	call.done <- rpcResult{raw: raw}
}

// peerGoneError is a write the peer no longer reads. It is an io.EOF like the end of the peer's output, since which of the two a call meets first is chance.
type peerGoneError struct{ err error }

func (e *peerGoneError) Error() string   { return e.err.Error() }
func (e *peerGoneError) Unwrap() []error { return []error{io.EOF, e.err} }

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
