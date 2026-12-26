package stdiorpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sourcegraph/jsonrpc2"
)

// fakePeer is the other end of a Conn: it reads the client's frames and writes whatever the test scripts.
type fakePeer struct {
	in  *bufio.Reader
	out *io.PipeWriter
}

func newPair(t *testing.T, opts Options) (*Conn, *fakePeer) {
	t.Helper()
	clientR, peerW := io.Pipe()
	peerR, clientW := io.Pipe()
	c := New(clientW, clientR, opts)
	t.Cleanup(func() {
		_ = c.Close()
		_ = peerW.Close()
	})
	return c, &fakePeer{in: bufio.NewReader(peerR), out: peerW}
}

func (p *fakePeer) next(t *testing.T) map[string]any {
	t.Helper()
	line, err := p.in.ReadBytes('\n')
	if err != nil {
		t.Errorf("peer read: %v", err)
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		t.Errorf("peer decode %q: %v", line, err)
	}
	return m
}

func (p *fakePeer) write(t *testing.T, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if _, err := io.WriteString(p.out, l+"\n"); err != nil {
			t.Errorf("peer write: %v", err)
		}
	}
}

func testCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// A result far over the 4 MB line cap the hand-rolled clients had is read whole, after banner and junk lines that are skipped.
func TestCallReadsMessageLargerThanOldLineCap(t *testing.T) {
	var invalid []string
	c, peer := newPair(t, Options{OnInvalidLine: func(line []byte, _ error) { invalid = append(invalid, string(line)) }})
	big := strings.Repeat("x", 6*1024*1024)
	go func() {
		req := peer.next(t)
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{"data": big}})
		peer.write(t, "starting agent v1", `{"type":"log"}`, "", string(b))
	}()
	raw, err := c.Call(testCtx(t), "session/prompt", map[string]any{"sessionId": "s1"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || len(res.Data) != len(big) {
		t.Fatalf("result has %d bytes (%v), want %d", len(res.Data), err, len(big))
	}
	if len(invalid) != 2 {
		t.Fatalf("invalid lines = %q, want the banner and the log object", invalid)
	}
}

// An error response keeps its data member, both on the typed error and in its message.
func TestCallKeepsErrorData(t *testing.T) {
	c, peer := newPair(t, Options{Name: "acp"})
	go func() {
		req := peer.next(t)
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req["id"], "error": map[string]any{"code": -32603, "message": "Internal error", "data": map[string]any{"details": "model quota exceeded"}}})
		peer.write(t, string(b))
	}()
	_, err := c.Call(testCtx(t), "session/prompt", nil)
	var rpcErr *Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("err = %v (%T), want *Error", err, err)
	}
	if rpcErr.Code != -32603 || !strings.Contains(string(rpcErr.Data), "model quota exceeded") {
		t.Fatalf("error = %+v", rpcErr)
	}
	if got, want := err.Error(), `acp session/prompt: Internal error ({"details":"model quota exceeded"})`; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

func TestErrorDataStringIsShownAsText(t *testing.T) {
	err := &Error{Method: "initialize", Message: "Authentication required", Data: json.RawMessage(`"run agent login first"`)}
	if got, want := err.Error(), "initialize: Authentication required (run agent login first)"; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

// Long data is cut on a rune boundary, so a multi-byte character straddling the cap is dropped whole.
func TestErrorDataCapKeepsValidUTF8(t *testing.T) {
	data, _ := json.Marshal("a" + strings.Repeat("界", maxErrorData))
	msg := (&Error{Method: "m", Message: "failed", Data: data}).Error()
	if !utf8.ValidString(msg) {
		t.Fatalf("message is not valid UTF-8: %q", msg[len(msg)-16:])
	}
	if !strings.HasSuffix(msg, "界…)") {
		t.Fatalf("message tail = %q", msg[len(msg)-16:])
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// A broken stdout fails the pending call with the read error instead of a bare EOF.
func TestReadFailureFailsPendingCall(t *testing.T) {
	readErr := errors.New("input/output error")
	c := New(nopWriteCloser{io.Discard}, failingReader{readErr}, Options{Name: "codex app-server"})
	defer c.Close()
	<-c.Drained()
	_, err := c.Call(testCtx(t), "thread/start", nil)
	if !errors.Is(err, readErr) || !strings.Contains(err.Error(), "codex app-server thread/start: reading codex app-server output") {
		t.Fatalf("err = %v, want the read failure", err)
	}
	if !errors.Is(c.Err(), readErr) {
		t.Fatalf("Err() = %v", c.Err())
	}
}

func TestOutputEndFailsPendingCallWithEOF(t *testing.T) {
	c, peer := newPair(t, Options{})
	go func() {
		peer.next(t)
		_ = peer.out.Close()
	}()
	if _, err := c.Call(testCtx(t), "initialize", nil); !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want io.EOF", err)
	}
	<-c.Drained()
	if c.Err() != nil {
		t.Fatalf("Err() = %v after a clean end", c.Err())
	}
}

// Notifications reach the handler in order, a request is answered with its own id kind, and string ids go out as Codex expects.
type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }
func (failingWriter) Close() error                { return nil }

// A peer that exits at once may be met by the write before the end of its output is read.
func TestWriteToGonePeerIsEOF(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	broken := errors.New("write |1: broken pipe")
	c := New(failingWriter{broken}, r, Options{Name: "codex app-server"})
	if _, err := c.Call(testCtx(t), "initialize", nil); !errors.Is(err, io.EOF) || !errors.Is(err, broken) || err.Error() != broken.Error() {
		t.Fatalf("err = %v, want the write's error, as an io.EOF", err)
	}
}

func TestHandlerOrderRepliesAndStringIDs(t *testing.T) {
	got := make(chan string, 8)
	c, peer := newPair(t, Options{StringIDs: true, Handle: func(r *Request) {
		got <- r.Method + string(r.Params)
		switch r.Method {
		case "fs/read_text_file":
			_ = r.Reply(map[string]any{"content": "hi"}, nil)
		case "terminal/create":
			_ = r.Reply(nil, InvalidParams("bad terminal"))
		}
	}})
	go func() {
		req := peer.next(t)
		if req["id"] != "1" {
			t.Errorf("request id = %#v, want the string \"1\"", req["id"])
		}
		// io.Pipe has no buffer, so the peer writes from its own goroutine while it reads the client's replies, as a real process with OS pipes can.
		go peer.write(t,
			`{"jsonrpc":"2.0","method":"session/update","params":{"n":1}}`,
			`{"jsonrpc":"2.0","method":"session/update","params":{"n":2}}`,
			`{"jsonrpc":"2.0","id":7,"method":"fs/read_text_file","params":{}}`,
			`{"jsonrpc":"2.0","id":"t-1","method":"terminal/create","params":{}}`,
		)
		if r := peer.next(t); r["id"] != float64(7) || r["result"].(map[string]any)["content"] != "hi" {
			t.Errorf("fs reply = %v", r)
		}
		if r := peer.next(t); r["id"] != "t-1" || r["error"].(map[string]any)["code"] != float64(-32602) {
			t.Errorf("terminal reply = %v", r)
		}
		peer.write(t, `{"id":"1","result":{}}`)
	}()
	if _, err := c.Call(testCtx(t), "thread/start", nil); err != nil {
		t.Fatalf("Call: %v", err)
	}
	want := []string{`session/update{"n":1}`, `session/update{"n":2}`, `fs/read_text_file{}`, `terminal/create{}`}
	for _, w := range want {
		if g := <-got; g != w {
			t.Fatalf("handled %q, want %q", g, w)
		}
	}
}

func TestUnhandledRequestIsRefused(t *testing.T) {
	_, peer := newPair(t, Options{})
	peer.write(t, `{"jsonrpc":"2.0","id":3,"method":"session/request_permission","params":{}}`)
	r := peer.next(t)
	if r["id"] != float64(3) || r["error"].(map[string]any)["code"] != float64(-32601) {
		t.Fatalf("reply = %v", r)
	}
}

func TestUnmatchedResponseIsReported(t *testing.T) {
	seen := make(chan string, 1)
	_, peer := newPair(t, Options{OnUnmatchedResponse: func(resp *jsonrpc2.Response) {
		if resp.Error != nil {
			seen <- resp.Error.Message
		}
	}})
	peer.write(t, `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"parse error"}}`)
	select {
	case msg := <-seen:
		if msg != "parse error" {
			t.Fatalf("message = %q", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("unmatched response was not reported")
	}
}

func TestLineReaderHasNoLengthCap(t *testing.T) {
	big := strings.Repeat("y", 5*1024*1024)
	lr := NewLineReader(strings.NewReader("a\r\n\n" + big + "\nlast"))
	var lines []string
	for line := range lr.Lines() {
		lines = append(lines, string(line))
	}
	if lr.Err() != nil {
		t.Fatalf("Err: %v", lr.Err())
	}
	if len(lines) != 4 || lines[0] != "a" || lines[1] != "" || len(lines[2]) != len(big) || lines[3] != "last" {
		t.Fatalf("lines = %d %q", len(lines), lines[0])
	}
	readErr := errors.New("boom")
	lr = NewLineReader(failingReader{readErr})
	for range lr.Lines() {
	}
	if !errors.Is(lr.Err(), readErr) {
		t.Fatalf("Err = %v, want %v", lr.Err(), readErr)
	}
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func BenchmarkStdioRPCRoundTrip(b *testing.B) {
	clientR, peerW := io.Pipe()
	peerR, clientW := io.Pipe()
	c := New(clientW, clientR, Options{})
	defer func() {
		_ = c.Close()
		_ = peerW.Close()
	}()

	go func() {
		br := bufio.NewReaderSize(peerR, 64*1024)
		for {
			line, err := br.ReadBytes('\n')
			if err != nil {
				return
			}
			var req struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(line, &req) != nil || len(req.ID) == 0 {
				continue
			}
			resp := append([]byte(`{"jsonrpc":"2.0","id":`), req.ID...)
			resp = append(resp, `,"result":{"ok":true,"status":"done"}}`+"\n"...)
			if _, err := peerW.Write(resp); err != nil {
				return
			}
		}
	}()

	ctx := context.Background()
	params := map[string]any{"sessionId": "sess-1", "delta": "streaming token output"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.Call(ctx, "session/update", params); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStdioRPCReadStream(b *testing.B) {
	const batch = 256
	line := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-1","delta":"assistant output token chunk with typical markdown content"}}` + "\n"
	payload := strings.Repeat(line, batch)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		done := make(chan struct{})
		count := 0
		c := New(nopWriteCloser{io.Discard}, strings.NewReader(payload), Options{
			Handle: func(r *Request) {
				count++
				if count == batch {
					close(done)
				}
			},
		})
		<-done
		<-c.Drained()
		_ = c.Close()
	}
}

func TestCallContextCancelNullResultAndInvalidEnvelope(t *testing.T) {
	var invalid int
	c, peer := newPair(t, Options{
		OnInvalidLine: func([]byte, error) { invalid++ },
	})
	go func() {
		req1 := peer.next(t)
		// Both method and result present -> invalid envelope; followed by valid null result.
		peer.write(t,
			`{"jsonrpc":"2.0","id":1,"method":"x","result":true}`,
			`{"jsonrpc":"2.0","id":`+string(mustJSON(t, req1["id"]))+`,"result":null}`,
		)
		// Second call will be canceled before any response arrives.
		_ = peer.next(t)
	}()
	raw, err := c.Call(testCtx(t), "ping", nil)
	if err != nil || string(raw) != "null" {
		t.Fatalf("null result: raw=%q err=%v", raw, err)
	}
	if invalid != 1 {
		t.Fatalf("expected 1 invalid envelope, got %d", invalid)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := c.Call(ctx, "slow", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled call err = %v, want DeadlineExceeded", err)
	}
}

// writerFunc is the input of a peer that answers before the write returns.
type writerFunc func()

func (f writerFunc) Write(b []byte) (int, error) { f(); return len(b), nil }
func (writerFunc) Close() error                  { return nil }

// The peer speaks right after its answer, and what it says ends the call's context, as when somebody stops a turn at its first word.
func TestAnswerBeforeTheCancelCounts(t *testing.T) {
	for range 50 {
		ctx, cancel := context.WithCancel(testCtx(t))
		out, peer := io.Pipe()
		answer := writerFunc(func() {
			_, _ = io.WriteString(peer, `{"jsonrpc":"2.0","id":1,"result":"started"}`+"\n"+`{"jsonrpc":"2.0","method":"said"}`+"\n")
			<-ctx.Done()
		})
		c := New(answer, out, Options{Handle: func(*Request) { cancel() }})
		if raw, err := c.Call(ctx, "turn/start", nil); err != nil || string(raw) != `"started"` {
			t.Fatalf("raw = %q, err = %v", raw, err)
		}
		_ = peer.Close()
		_ = c.Close()
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func BenchmarkLineReader(b *testing.B) {
	const batch = 256
	line := `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"streaming token chunk"}}` + "\n"
	payload := strings.Repeat(line, batch)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		lr := NewLineReader(strings.NewReader(payload))
		n := 0
		for l := range lr.Lines() {
			if len(l) > 0 {
				n++
			}
		}
		if n != batch || lr.Err() != nil {
			b.Fatalf("n=%d err=%v", n, lr.Err())
		}
	}
}

func BenchmarkStdioRPCRoundTrip_StringIDs(b *testing.B) {
	clientR, peerW := io.Pipe()
	peerR, clientW := io.Pipe()
	c := New(clientW, clientR, Options{StringIDs: true})
	defer func() {
		_ = c.Close()
		_ = peerW.Close()
	}()

	go func() {
		br := bufio.NewReaderSize(peerR, 64*1024)
		for {
			line, err := br.ReadBytes('\n')
			if err != nil {
				return
			}
			var req struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(line, &req) != nil || len(req.ID) == 0 {
				continue
			}
			resp := append([]byte(`{"jsonrpc":"2.0","id":`), req.ID...)
			resp = append(resp, `,"result":{"ok":true}}`+"\n"...)
			if _, err := peerW.Write(resp); err != nil {
				return
			}
		}
	}()

	ctx := context.Background()
	params := map[string]string{"sessionId": "sess-1", "delta": "token"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.Call(ctx, "session/update", params); err != nil {
			b.Fatal(err)
		}
	}
}

func TestParseFastWireEdgeCases(t *testing.T) {
	var fw fastWire
	if !parseFastWire([]byte(`{"jsonrpc":"2.0","id":"42","result":{"ok":true}}`), &fw) {
		t.Fatal("expected fast parse for string numeric id")
	}
	if !fw.idPresent || !fw.idIsString || !fw.idHasNum || fw.idNum != 42 || string(fw.resultRaw) != `{"ok":true}` {
		t.Fatalf("unexpected fastWire: %+v", fw)
	}
	if !parseFastWire([]byte(`{"jsonrpc":"2.0","id":null,"method":"session/update","params":[1,2]}`), &fw) {
		t.Fatal("expected fast parse for null id notification")
	}
	if !fw.idNull || !fw.methodPresent || string(fw.methodRaw) != "session/update" {
		t.Fatalf("unexpected notification fastWire: %+v", fw)
	}
	// Escaped method string must decline fast path so json.Unmarshal handles it.
	if parseFastWire([]byte(`{"jsonrpc":"2.0","method":"foo\/bar"}`), &fw) {
		t.Fatal("expected fast parse to decline escaped method string")
	}
}

func TestReadArenaNotificationIsolation(t *testing.T) {
	const count = 100
	var sb strings.Builder
	for i := 0; i < count; i++ {
		if i == 50 {
			// Oversized params (> notifMaxSlabParam) exercises direct clone path.
			sb.WriteString(`{"jsonrpc":"2.0","method":"session/update","params":{"big":"` + strings.Repeat("x", 3000) + `"}}` + "\n")
		} else {
			sb.WriteString(`{"jsonrpc":"2.0","method":"session/update","params":{"idx":` + string(rune('0'+i%10)) + `}}` + "\n")
		}
	}
	var got []*Request
	c := New(nopWriteCloser{io.Discard}, strings.NewReader(sb.String()), Options{
		Handle: func(r *Request) {
			// Verify slab-allocated params have cap == len so appending cannot corrupt subsequent slab entries.
			if len(r.Params) <= notifMaxSlabParam && cap(r.Params) != len(r.Params) {
				t.Errorf("slab params cap %d != len %d", cap(r.Params), len(r.Params))
			}
			_ = append(r.Params, '!')
			got = append(got, r)
		},
	})
	<-c.Drained()
	_ = c.Close()

	if len(got) != count {
		t.Fatalf("got %d notifications, want %d", len(got), count)
	}
	seen := make(map[*Request]bool, count)
	for i, r := range got {
		if seen[r] {
			t.Fatalf("duplicate *Request pointer at %d", i)
		}
		seen[r] = true
		if i == 50 {
			if len(r.Params) < 3000 {
				t.Fatalf("oversized params truncated: %d", len(r.Params))
			}
		} else {
			want := `{"idx":` + string(rune('0'+i%10)) + `}`
			if string(r.Params) != want {
				t.Fatalf("idx %d params=%q want %q", i, r.Params, want)
			}
		}
	}
}
