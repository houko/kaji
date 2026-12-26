package stdiorpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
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

// Conn is a JSON-RPC 2.0 connection over a child process's newline-delimited stdin and stdout.
type Conn struct {
	w      io.WriteCloser
	opts   Options
	nextID atomic.Uint64
	closed atomic.Bool

	sendMu     sync.Mutex
	mu         sync.Mutex
	readErr    error
	pending    map[uint64]chan rpcResult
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
		pending: make(map[uint64]chan rpcResult, 8),
		drained: make(chan struct{}),
	}
	br := bufioReaderPool.Get().(*bufio.Reader)
	br.Reset(r)
	go c.readLoop(br)
	return c
}

// Call sends a request and waits for its result. A nil params omits the member. When the peer's output ends first the error wraps the read failure, or is io.EOF when the output simply ended.
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if c.closed.Load() {
		return nil, c.closedCallErr(method)
	}
	n := c.nextID.Add(1)
	pe := lineEncoderPool.Get().(*pooledLineEncoder)
	if err := encodeRequest(pe, n, true, c.opts.StringIDs, method, params); err != nil {
		releaseLineEncoder(pe)
		return nil, err
	}
	done := make(chan rpcResult, 1)

	c.sendMu.Lock()
	c.mu.Lock()
	if c.closed.Load() {
		c.mu.Unlock()
		c.sendMu.Unlock()
		releaseLineEncoder(pe)
		return nil, c.closedCallErr(method)
	}
	c.pending[n] = done
	c.mu.Unlock()

	_, werr := c.w.Write(pe.buf.Bytes())
	c.sendMu.Unlock()
	releaseLineEncoder(pe)
	if werr != nil {
		c.mu.Lock()
		delete(c.pending, n)
		closed := c.closed.Load()
		c.mu.Unlock()
		if closed {
			return nil, c.closedCallErr(method)
		}
		return nil, &peerGoneError{werr}
	}

	select {
	case <-ctx.Done():
		c.mu.Lock()
		if c.pending[n] == done {
			delete(c.pending, n)
		}
		c.mu.Unlock()
		// An answer that came first counts: the peer has done what was asked, such as start a turn that now has to be stopped.
		select {
		case res := <-done:
			return c.answer(method, res)
		default:
			return nil, ctx.Err()
		}
	case res := <-done:
		return c.answer(method, res)
	}
}

// answer is what Call returns for the peer's answer.
func (c *Conn) answer(method string, res rpcResult) (json.RawMessage, error) {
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

func (c *Conn) closedCallErr(method string) error {
	if readErr := c.Err(); readErr != nil {
		return fmt.Errorf("%s: %w", c.label(method), readErr)
	}
	return io.EOF
}

// Notify sends a notification. A nil params omits the member.
func (c *Conn) Notify(method string, params any) error {
	if c.closed.Load() {
		return jsonrpc2.ErrClosed
	}
	pe := lineEncoderPool.Get().(*pooledLineEncoder)
	if err := encodeRequest(pe, 0, false, false, method, params); err != nil {
		releaseLineEncoder(pe)
		return err
	}
	c.sendMu.Lock()
	if c.closed.Load() {
		c.sendMu.Unlock()
		releaseLineEncoder(pe)
		return jsonrpc2.ErrClosed
	}
	_, werr := c.w.Write(pe.buf.Bytes())
	c.sendMu.Unlock()
	releaseLineEncoder(pe)
	if werr != nil {
		return &peerGoneError{werr}
	}
	return nil
}

func (c *Conn) closeW() error {
	var err error
	c.closeWOnce.Do(func() {
		err = c.w.Close()
	})
	return err
}

func (c *Conn) failPendingLocked() {
	for id, done := range c.pending {
		delete(c.pending, id)
		done <- rpcResult{err: jsonrpc2.ErrClosed}
	}
}

// Close closes the peer's stdin and fails pending calls; reading goes on until the peer's output ends, so Drained still reports when every message was handled.
func (c *Conn) Close() error {
	c.mu.Lock()
	already := c.closed.Swap(true)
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
	if r.conn == nil || r.conn.closed.Load() {
		return jsonrpc2.ErrClosed
	}
	var rpcErr *jsonrpc2.Error
	if err != nil {
		if !errors.As(err, &rpcErr) {
			rpcErr = &jsonrpc2.Error{Code: -32000, Message: err.Error()}
		}
	}
	pe := lineEncoderPool.Get().(*pooledLineEncoder)
	if encErr := encodeResponse(pe, r.ID, result, rpcErr); encErr != nil {
		releaseLineEncoder(pe)
		return encErr
	}
	r.conn.sendMu.Lock()
	if r.conn.closed.Load() {
		r.conn.sendMu.Unlock()
		releaseLineEncoder(pe)
		return jsonrpc2.ErrClosed
	}
	_, werr := r.conn.w.Write(pe.buf.Bytes())
	r.conn.sendMu.Unlock()
	releaseLineEncoder(pe)
	if werr != nil {
		return &peerGoneError{werr}
	}
	return nil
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
	switch tv := v.(type) {
	case json.RawMessage:
		if len(tv) == 0 {
			pe.buf.WriteString("null")
		} else {
			pe.buf.Write(tv)
		}
		return nil
	case map[string]string:
		return encodeStringMap(pe, tv)
	case map[string]any:
		if len(tv) <= 16 {
			return encodeAnyMap(pe, tv)
		}
	case string:
		appendJSONString(pe, tv)
		return nil
	case bool:
		if tv {
			pe.buf.WriteString("true")
		} else {
			pe.buf.WriteString("false")
		}
		return nil
	case int:
		var nb [24]byte
		pe.buf.Write(strconv.AppendInt(nb[:0], int64(tv), 10))
		return nil
	case int64:
		var nb [24]byte
		pe.buf.Write(strconv.AppendInt(nb[:0], tv, 10))
		return nil
	case uint64:
		var nb [24]byte
		pe.buf.Write(strconv.AppendUint(nb[:0], tv, 10))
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

func encodeStringMap(pe *pooledLineEncoder, m map[string]string) error {
	if m == nil {
		pe.buf.WriteString("null")
		return nil
	}
	if len(m) == 0 {
		pe.buf.WriteString("{}")
		return nil
	}
	var stackKeys [16]string
	var keys []string
	if len(m) <= len(stackKeys) {
		keys = stackKeys[:0]
	} else {
		keys = make([]string, 0, len(m))
	}
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	pe.buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			pe.buf.WriteByte(',')
		}
		appendJSONString(pe, k)
		pe.buf.WriteByte(':')
		appendJSONString(pe, m[k])
	}
	pe.buf.WriteByte('}')
	return nil
}

func encodeAnyMap(pe *pooledLineEncoder, m map[string]any) error {
	if m == nil {
		pe.buf.WriteString("null")
		return nil
	}
	if len(m) == 0 {
		pe.buf.WriteString("{}")
		return nil
	}
	var stackKeys [16]string
	keys := stackKeys[:0]
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	pe.buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			pe.buf.WriteByte(',')
		}
		appendJSONString(pe, k)
		pe.buf.WriteByte(':')
		val := m[k]
		if val == nil {
			pe.buf.WriteString("null")
		} else if err := encodeCompactValue(pe, val); err != nil {
			return err
		}
	}
	pe.buf.WriteByte('}')
	return nil
}

func encodeRequest(pe *pooledLineEncoder, idNum uint64, hasID, stringID bool, method string, params any) error {
	pe.buf.Reset()
	pe.buf.WriteString(`{"jsonrpc":"2.0"`)
	if hasID {
		var numBuf [24]byte
		if stringID {
			pe.buf.WriteString(`,"id":"`)
			pe.buf.Write(strconv.AppendUint(numBuf[:0], idNum, 10))
			pe.buf.WriteByte('"')
		} else {
			pe.buf.WriteString(`,"id":`)
			pe.buf.Write(strconv.AppendUint(numBuf[:0], idNum, 10))
		}
	}
	pe.buf.WriteString(`,"method":`)
	appendJSONString(pe, method)
	if params != nil {
		pe.buf.WriteString(`,"params":`)
		if err := encodeCompactValue(pe, params); err != nil {
			return err
		}
	}
	pe.buf.WriteString("}\n")
	return nil
}

func encodeResponse(pe *pooledLineEncoder, id jsonrpc2.ID, result any, rpcErr *jsonrpc2.Error) error {
	pe.buf.Reset()
	pe.buf.WriteString(`{"jsonrpc":"2.0","id":`)
	appendJSONID(pe, id)
	if rpcErr != nil {
		pe.buf.WriteString(`,"error":`)
		if err := encodeCompactValue(pe, rpcErr); err != nil {
			return err
		}
	} else {
		pe.buf.WriteString(`,"result":`)
		if result == nil {
			pe.buf.WriteString("null")
		} else if err := encodeCompactValue(pe, result); err != nil {
			return err
		}
	}
	pe.buf.WriteString("}\n")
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

const (
	notifReqSlabSize   = 32
	notifBytesSlabSize = 8 * 1024
	notifMaxSlabParam  = 2 * 1024
)

// readArena allocates immutable *Request structs and 3-index-capped Params byte slices
// for incoming notifications in chunked append-only slabs, eliminating 2 heap allocations per streamed notification.
type readArena struct {
	reqs []Request
	buf  []byte
}

func (a *readArena) allocNotif(method string, paramsRaw []byte, c *Conn) *Request {
	if len(a.reqs) == 0 {
		a.reqs = make([]Request, notifReqSlabSize)
	}
	r := &a.reqs[0]
	a.reqs = a.reqs[1:]

	var params json.RawMessage
	if n := len(paramsRaw); n > 0 {
		if n <= notifMaxSlabParam {
			if len(a.buf) < n {
				a.buf = make([]byte, notifBytesSlabSize)
			}
			dst := a.buf[:n:n]
			copy(dst, paramsRaw)
			a.buf = a.buf[n:]
			params = dst
		} else {
			params = bytes.Clone(paramsRaw)
		}
	}
	*r = Request{
		Method: method,
		Params: params,
		Notif:  true,
		conn:   c,
	}
	return r
}

func (c *Conn) readLoop(br *bufio.Reader) {
	var (
		lineBuf []byte
		msg     wireMessage
		arena   readArena
	)
	defer func() {
		br.Reset(nil)
		bufioReaderPool.Put(br)
		close(c.drained)
	}()
	for {
		line, err := readLine(br, &lineBuf)
		if trimmed := trimASCIISpaceBytes(line); len(trimmed) > 0 {
			c.dispatchLine(trimmed, &msg, &arena)
		}
		if err != nil {
			c.mu.Lock()
			c.readErr = readFailure(err)
			c.closed.Store(true)
			c.failPendingLocked()
			c.mu.Unlock()
			_ = c.closeW()
			return
		}
	}
}

func internMethodBytes(b []byte) string {
	switch string(b) {
	case "session/update":
		return "session/update"
	case "session/prompt":
		return "session/prompt"
	case "session/request_permission":
		return "session/request_permission"
	case "session/tokenUsage":
		return "session/tokenUsage"
	case "session/contextUsage":
		return "session/contextUsage"
	case "session/todoListChanged":
		return "session/todoListChanged"
	case "item/delta":
		return "item/delta"
	case "item/started":
		return "item/started"
	case "item/updated":
		return "item/updated"
	case "item/completed":
		return "item/completed"
	case "item/agentMessage/delta":
		return "item/agentMessage/delta"
	case "item/commandExecution/outputDelta":
		return "item/commandExecution/outputDelta"
	case "item/reasoning/summaryTextDelta":
		return "item/reasoning/summaryTextDelta"
	case "item/reasoning/textDelta":
		return "item/reasoning/textDelta"
	case "turn/started":
		return "turn/started"
	case "turn/completed":
		return "turn/completed"
	case "approval/requested":
		return "approval/requested"
	case "approval/updated":
		return "approval/updated"
	case "userInput/requested":
		return "userInput/requested"
	case "codex/event/agent_message_delta":
		return "codex/event/agent_message_delta"
	case "fs/read_text_file":
		return "fs/read_text_file"
	case "fs/write_text_file":
		return "fs/write_text_file"
	case "terminal/create":
		return "terminal/create"
	case "terminal/output":
		return "terminal/output"
	case "terminal/wait_for_exit":
		return "terminal/wait_for_exit"
	case "terminal/kill":
		return "terminal/kill"
	case "terminal/release":
		return "terminal/release"
	case "thread/start":
		return "thread/start"
	case "initialize":
		return "initialize"
	case "notifications/message":
		return "notifications/message"
	default:
		return string(b)
	}
}

func skipSpaces(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	return i
}

func scanPlainString(b []byte, i int) ([]byte, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return nil, i, false
	}
	i++
	start := i
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return b[start:i], i + 1, true
		}
		if c == '\\' || c < 0x20 {
			return nil, i, false
		}
		i++
	}
	return nil, i, false
}

func skipValue(b []byte, i int) (int, bool) {
	i = skipSpaces(b, i)
	if i >= len(b) {
		return i, false
	}
	switch b[i] {
	case '"':
		i++
		for i < len(b) {
			c := b[i]
			if c == '"' {
				return i + 1, true
			}
			if c == '\\' {
				i += 2
				continue
			}
			if c < 0x20 {
				return i, false
			}
			i++
		}
		return i, false
	case '{', '[':
		depth := 0
		inStr := false
		for i < len(b) {
			c := b[i]
			if inStr {
				if c == '\\' {
					i += 2
					continue
				}
				if c == '"' {
					inStr = false
				}
				i++
				continue
			}
			switch c {
			case '"':
				inStr = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return i, false
	case 't':
		if i+4 <= len(b) && b[i+1] == 'r' && b[i+2] == 'u' && b[i+3] == 'e' {
			return i + 4, true
		}
		return i, false
	case 'f':
		if i+5 <= len(b) && b[i+1] == 'a' && b[i+2] == 'l' && b[i+3] == 's' && b[i+4] == 'e' {
			return i + 5, true
		}
		return i, false
	case 'n':
		if i+4 <= len(b) && b[i+1] == 'u' && b[i+2] == 'l' && b[i+3] == 'l' {
			return i + 4, true
		}
		return i, false
	default:
		start := i
		for i < len(b) {
			c := b[i]
			if (c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E' {
				i++
				continue
			}
			break
		}
		if i == start {
			return i, false
		}
		return i, true
	}
}

type fastWire struct {
	idPresent  bool
	idNull     bool
	idIsString bool
	idHasNum   bool
	idNum      uint64
	idRawStr   []byte

	methodPresent bool
	methodRaw     []byte

	paramsRaw []byte
	resultRaw []byte
	errorRaw  []byte
}

// parseFastWire scans a top-level JSON-RPC 2.0 object without encoding/json reflection.
// Returns false on any non-standard escaping or syntax so the caller falls back to json.Unmarshal.
func parseFastWire(data []byte, fw *fastWire) bool {
	*fw = fastWire{}
	if len(data) < 2 || data[0] != '{' {
		return false
	}
	i := skipSpaces(data, 1)
	if i < len(data) && data[i] == '}' {
		return skipSpaces(data, i+1) == len(data)
	}
	for {
		key, next, ok := scanPlainString(data, i)
		if !ok {
			return false
		}
		i = skipSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipSpaces(data, i+1)
		switch string(key) {
		case "jsonrpc":
			end, ok := skipValue(data, i)
			if !ok {
				return false
			}
			i = end
		case "id":
			fw.idPresent = true
			if i >= len(data) {
				return false
			}
			switch data[i] {
			case 'n':
				if i+4 <= len(data) && data[i+1] == 'u' && data[i+2] == 'l' && data[i+3] == 'l' {
					fw.idNull = true
					i += 4
				} else {
					return false
				}
			case '"':
				s, next, ok := scanPlainString(data, i)
				if !ok {
					return false
				}
				fw.idIsString = true
				fw.idRawStr = s
				if n, ok := parseUintBytes(s); ok {
					fw.idHasNum = true
					fw.idNum = n
				}
				i = next
			default:
				start := i
				for i < len(data) && data[i] >= '0' && data[i] <= '9' {
					i++
				}
				if i == start {
					return false
				}
				n, ok := parseUintBytes(data[start:i])
				if !ok {
					return false
				}
				fw.idHasNum = true
				fw.idNum = n
			}
		case "method":
			s, next, ok := scanPlainString(data, i)
			if !ok {
				return false
			}
			fw.methodPresent = true
			fw.methodRaw = s
			i = next
		case "params":
			start := i
			end, ok := skipValue(data, i)
			if !ok {
				return false
			}
			fw.paramsRaw = data[start:end]
			i = end
		case "result":
			start := i
			end, ok := skipValue(data, i)
			if !ok {
				return false
			}
			fw.resultRaw = data[start:end]
			i = end
		case "error":
			start := i
			end, ok := skipValue(data, i)
			if !ok {
				return false
			}
			fw.errorRaw = data[start:end]
			i = end
		default:
			end, ok := skipValue(data, i)
			if !ok {
				return false
			}
			i = end
		}
		i = skipSpaces(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			return skipSpaces(data, i+1) == len(data)
		}
		return false
	}
}

func (c *Conn) dispatchLine(trimmed []byte, msg *wireMessage, arena *readArena) {
	if trimmed[0] != '{' {
		if c.opts.OnInvalidLine != nil {
			c.opts.OnInvalidLine(bytes.Clone(trimmed), errUnknownRPCMessage)
		}
		return
	}

	var fw fastWire
	if parseFastWire(trimmed, &fw) && len(fw.errorRaw) == 0 {
		isRequest := fw.methodPresent
		isResponse := len(fw.resultRaw) > 0
		if isRequest == isResponse {
			if c.opts.OnInvalidLine != nil {
				c.opts.OnInvalidLine(bytes.Clone(trimmed), errUnknownRPCMessage)
			}
			return
		}
		if isRequest {
			isNotif := !fw.idPresent || fw.idNull
			if isNotif {
				if c.opts.Handle == nil {
					return
				}
				c.opts.Handle(arena.allocNotif(internMethodBytes(fw.methodRaw), fw.paramsRaw, c))
				return
			}
			var id jsonrpc2.ID
			if fw.idIsString {
				id = jsonrpc2.ID{Str: string(fw.idRawStr), IsString: true}
			} else {
				id = jsonrpc2.ID{Num: fw.idNum}
			}
			var params json.RawMessage
			if len(fw.paramsRaw) > 0 {
				params = bytes.Clone(fw.paramsRaw)
			}
			r := &Request{
				Method: internMethodBytes(fw.methodRaw),
				Params: params,
				ID:     id,
				Notif:  false,
				conn:   c,
			}
			if c.opts.Handle == nil {
				_ = r.Reply(nil, MethodNotFound("method not supported: "+r.Method))
				return
			}
			c.opts.Handle(r)
			return
		}

		var done chan rpcResult
		if fw.idPresent && !fw.idNull && fw.idHasNum && fw.idIsString == c.opts.StringIDs {
			c.mu.Lock()
			done = c.pending[fw.idNum]
			if done != nil {
				delete(c.pending, fw.idNum)
			}
			c.mu.Unlock()
		}
		if done == nil {
			if c.opts.OnUnmatchedResponse != nil {
				var id jsonrpc2.ID
				if fw.idPresent && !fw.idNull {
					if fw.idIsString {
						id = jsonrpc2.ID{Str: string(fw.idRawStr), IsString: true}
					} else {
						id = jsonrpc2.ID{Num: fw.idNum}
					}
				}
				res := json.RawMessage(bytes.Clone(fw.resultRaw))
				c.opts.OnUnmatchedResponse(&jsonrpc2.Response{ID: id, Result: &res})
			}
			return
		}
		var raw json.RawMessage
		if len(fw.resultRaw) == 4 && string(fw.resultRaw) == "null" {
			raw = jsonNullBytes
		} else {
			raw = bytes.Clone(fw.resultRaw)
		}
		done <- rpcResult{raw: raw}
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
	var done chan rpcResult
	if msg.ID.present && !msg.ID.isNull && id.IsString == c.opts.StringIDs {
		var num uint64
		var ok bool
		if id.IsString {
			num, ok = parseUintBytes([]byte(id.Str))
		} else {
			num, ok = id.Num, true
		}
		if ok {
			c.mu.Lock()
			done = c.pending[num]
			if done != nil {
				delete(c.pending, num)
			}
			c.mu.Unlock()
		}
	}

	if done == nil {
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
		done <- rpcResult{err: msg.Error}
		return
	}
	raw := msg.Result
	if len(raw) == 0 {
		raw = jsonNullBytes
	}
	done <- rpcResult{raw: raw}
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
