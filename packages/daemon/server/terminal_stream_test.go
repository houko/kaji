//go:build unix && !ios && !android

package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	nsterm "github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/terminal"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// slowLinkBytes is what slowTransport takes in a second: much less than a terminal prints, and well above what writeTimeout asks of a client.
const slowLinkBytes = 512 << 10

// slowTransport takes slowLinkBytes a second, as a remote link does. It goes by the size of a message and not by their number: a terminal prints in pieces of a kilobyte on some systems, and a link that is slow for each of them is slower than any client the daemon keeps.
type slowTransport struct {
	relay.Transport
	free time.Time // when the link has taken what was read so far
}

func (s *slowTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	typ, data, err := s.Transport.Read(ctx)
	// A sleep that took too long is made up for, so a busy computer does not make the link slower.
	if due := time.Now().Add(-250 * time.Millisecond); s.free.Before(due) {
		s.free = due
	}
	s.free = s.free.Add(time.Duration(len(data)) * time.Second / slowLinkBytes)
	time.Sleep(time.Until(s.free))
	return typ, data, err
}

// upToEnd returns the last lines of a terminal's text up to the end mark. What the shell prints after it may be on its way still.
func upToEnd(text string) string {
	text, _, _ = strings.Cut(text, "end-42")
	lines := strings.Split(text, "\n")
	return strings.Join(lines[max(0, len(lines)-10):], "\n")
}

// screenText is the text of a terminal that was given the output, or "" where no terminal can be made.
func screenText(t *testing.T, output []byte) string {
	t.Helper()
	if nsterm.Load() != nil {
		return ""
	}
	conn, end := io.Pipe()
	defer end.Close()
	term, err := nsterm.New(nsterm.Options{Conn: struct {
		io.Reader
		io.Writer
		io.Closer
	}{conn, io.Discard, conn}})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Resize(80, 24)
	term.Feed(output)
	return term.Text()
}

// TestBusyTerminalKeepsTheConnection floods a terminal over a slow link: the connection stays, a conversation goes on meanwhile, and the terminal ends with the right screen.
func TestBusyTerminalKeepsTheConnection(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	events, lost := make(chan struct{}, 1), make(chan error, 1)
	cl := client.New(client.Options{BroadcastDelivery: true, Dialer: func(ctx context.Context) (relay.Transport, error) {
		conn, err := client.DialTransport(ctx, d.WSURL())
		return &slowTransport{Transport: conn}, err
	}}, client.EventHandlers{
		OnStreamEvent: func(protocol.SessionStreamEvent) {
			select {
			case events <- struct{}{}:
			default:
			}
		},
		OnDisconnect: func(err error) { lost <- err },
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := cl.OpenTerminalConn(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var mu sync.Mutex
	var output []byte
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, err := conn.Read(buf)
			mu.Lock()
			output = append(output, buf[:n]...)
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	if _, err := conn.Write([]byte("yes 'a line of a build that prints a lot of them' | head -c 40000000; echo end-$((40+2))\r")); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd: t.TempDir(), InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Inspect README.md",
	}); err != nil {
		t.Fatalf("a request while the terminal is busy: %v", err)
	}
	select {
	case <-events:
	case err := <-lost:
		t.Fatalf("the busy terminal ended the connection: %v", err)
	case <-ctx.Done():
		t.Fatal("the conversation did not go on while the terminal was busy")
	}
	for ended := false; !ended; {
		select {
		case err := <-lost:
			t.Fatalf("the busy terminal ended the connection: %v", err)
		case <-ctx.Done():
			t.Fatal("the end of the output did not arrive")
		case <-time.After(50 * time.Millisecond):
			mu.Lock()
			ended = bytes.Contains(output, []byte("end-42"))
			mu.Unlock()
		}
	}
	mu.Lock()
	got := slices.Clone(output)
	mu.Unlock()
	if !bytes.Contains(got, []byte(terminalReset)) {
		t.Fatalf("the client took all %d bytes, so it never fell behind", len(got))
	}
	want, err := cl.CaptureTerminal(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if shown := screenText(t, got); shown != "" && upToEnd(shown) != upToEnd(want) {
		t.Fatalf("the client shows\n%s\nand the terminal has\n%s", upToEnd(shown), upToEnd(want))
	}
}

// TestBusyTerminalOnARouteKeepsTheConnection floods a terminal of a computer that is reached through another one: what the slow link does not take waits there, and the connection that carries the route stays.
func TestBusyTerminalOnARouteKeepsTheConnection(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	near, far := startTestDaemon(t, t.TempDir()), startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	lost := make(chan error, 2)
	gone := client.EventHandlers{OnDisconnect: func(err error) { lost <- err }}
	cl := dialTestClient(t, ctx, client.Options{Dialer: func(ctx context.Context) (relay.Transport, error) {
		conn, err := client.DialTransport(ctx, near.WSURL())
		return &slowTransport{Transport: conn}, err
	}}, gone)
	host, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "far", URL: far.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "link online", func() bool {
		list, err := cl.ListHubHosts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(list, func(h protocol.ConnectedHost) bool { return h.ID == host.ID && h.Status == "online" })
	})
	routed := dialTestClient(t, ctx, client.Options{Dialer: client.RouteDialer(cl, host.ID)}, gone)
	info, err := routed.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := routed.OpenTerminalConn(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("yes 'a line of a build that prints a lot of them' | head -c 40000000; echo end-$((40+2))\r")); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		var tail []byte
		buf := make([]byte, 64<<10)
		for {
			n, err := conn.Read(buf)
			if tail = append(tail, buf[:n]...); bytes.Contains(tail, []byte("end-42")) {
				close(ended)
				return
			}
			tail = slices.Clone(tail[max(0, len(tail)-16):])
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-ended:
	case err := <-lost:
		t.Fatalf("the busy terminal ended the connection: %v", err)
	case <-ctx.Done():
		t.Fatal("the end of the output did not arrive")
	}
	if _, err := cl.ListHubHosts(ctx); err != nil {
		t.Fatalf("a request to the computer in between: %v", err)
	}
}

// TestTerminalStreamOrder drives the stream of a client that reads nothing by itself.
func TestTerminalStreamOrder(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d := &Daemon{terminals: terminal.NewManager(nil)}
	defer d.terminals.CloseAll()
	info, err := d.terminals.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80}, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no %s", what)
			}
		}
	}
	run := func(command, printed string) {
		t.Helper()
		if err := d.terminals.WriteInput(info.ID, []byte(command+"\r")); err != nil {
			t.Fatal(err)
		}
		waitFor(printed, func() bool { out, _ := d.terminals.Capture(info.ID); return strings.Contains(out, printed) })
	}
	run("echo before-$((40+2))", "before-42")

	cl := &wsClient{transport: benchNoopTransport{}, sendCh: make(chan outboundFrame, 256), termDetach: map[string]func(){}}
	var got bytes.Buffer
	take := func() {
		for {
			select {
			case f := <-cl.sendCh:
				cl.bufBytes.Add(-int64(len(f.data)))
				cl.termBytes.Add(-int64(len(f.data)))
				got.Write(f.data[2:])
			default:
				return
			}
		}
	}
	idle := func(st *terminalStream) func() bool {
		return func() bool { take(); st.mu.Lock(); defer st.mu.Unlock(); return !st.sending }
	}

	st, _, err := d.attachTerminal(cl, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	run("echo early-$((40+2))", "early-42")
	if len(cl.sendCh) != 0 {
		t.Fatal("output went out ahead of the reply to the attach request")
	}
	go st.send()
	waitFor("idle stream", idle(st))
	waitFor("early-42 sent", func() bool { take(); return strings.Contains(got.String(), "early-42") })
	before, early := strings.Index(got.String(), "before-42"), strings.Index(got.String(), "early-42")
	if before < 0 || before > early || strings.Contains(got.String(), terminalReset) {
		t.Fatalf("the snapshot does not come first, or resets a fresh terminal: %q", got.String())
	}

	// The connection takes nothing while the terminal prints more than may wait.
	got.Reset()
	cl.termBytes.Store(terminalSendBytes)
	run("yes 'a line' | head -c 6000000; echo late-$((40+2))", "late-42")
	waitFor("client that fell behind", func() bool { st.mu.Lock(); defer st.mu.Unlock(); return st.behind && len(st.live) == 0 })
	if len(cl.sendCh) != 0 {
		t.Fatal("output was sent over a full connection")
	}
	cl.termBytes.Store(0)
	waitFor("late-42 sent", func() bool { take(); return strings.Contains(got.String(), "late-42") })
	if !strings.HasPrefix(got.String(), terminalReset) {
		t.Fatalf("a client that fell behind is not reset first: %.80q", got.String())
	}

	// A file transfer keeps this much waiting while it runs.
	waitFor("idle stream", idle(st))
	got.Reset()
	cl.bufBytes.Store(protocol.MaxOutboundBufferBytes/2 + protocol.FileTransferChunkSize)
	run("echo beside-$((40+2))", "beside-42")
	waitFor("beside-42 sent", func() bool { take(); return strings.Contains(got.String(), "beside-42") })
	cl.bufBytes.Store(0)

	// Attaching again ends the earlier subscription, and closing the client the last one.
	second, _, err := d.attachTerminal(cl, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	go second.send()
	waitFor("idle stream", idle(second))
	got.Reset()
	run("echo once-$((40+2))", "once-42")
	waitFor("once-42 sent", func() bool { take(); return strings.Contains(got.String(), "once-42") })
	waitFor("idle stream", idle(second))
	if n := strings.Count(got.String(), "once-42"); n != 1 {
		t.Fatalf("the output came %d times", n)
	}
	cl.close()
	run("echo closed-$((40+2))", "closed-42")
	if st, _, err := d.attachTerminal(cl, info.ID); err != nil || !st.stopped || !second.stopped {
		t.Fatalf("a closed client keeps a subscription: %v", err)
	}
}

// TestTerminalKeepsPictures prints a picture as Sixel and another the way iTerm2 takes them, before anyone looks at the terminal: a client that opens it afterwards shows both.
func TestTerminalKeepsPictures(t *testing.T) {
	if err := nsterm.Load(); err != nil {
		t.Skipf("libghostty-vt unavailable here: %v", err)
	}
	t.Setenv("SHELL", "/bin/sh")
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	dir := t.TempDir()
	var logo bytes.Buffer
	if err := png.Encode(&logo, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	for name, picture := range map[string]string{
		"chart": "\x1bPq\"1;1;60;12#1;2;100;0;0#1!60~-!60~\x1b\\\n",
		"logo":  "\x1b]1337;File=inline=1;width=4;height=2:" + base64.StdEncoding.EncodeToString(logo.Bytes()) + "\x07\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(picture), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: dir, Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.SendTerminalInput(ctx, info.ID, "/bin/cat chart logo; echo end-$((40+2))\r"); err != nil {
		t.Fatal(err)
	}
	for {
		out, err := cl.CaptureTerminal(ctx, info.ID)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "end-42") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	conn, err := cl.OpenTerminalConn(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	term, err := nsterm.New(nsterm.Options{Conn: conn})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Resize(80, 24)
	mirror, err := term.NewMirror()
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()
	// A terminal sends a picture on once and names it in the cells it covers.
	var shown []byte
	for bytes.Count(shown, []byte("\x1b_Ga=p,U=1")) < 2 {
		if ctx.Err() != nil {
			t.Fatalf("the terminal opened later shows %q", shown)
		}
		frame, _ := mirror.Frame()
		shown = append(shown, frame...)
		time.Sleep(50 * time.Millisecond)
	}
	if !bytes.ContainsRune(shown, '\U0010EEEE') {
		t.Fatalf("no cell shows a picture: %q", shown)
	}
	if text := term.Text(); strings.ContainsRune(text, '\U0010EEEE') || !strings.Contains(text, "end-42") {
		t.Fatalf("the text of the terminal is %q", text)
	}
}
