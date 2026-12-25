//go:build !js

package anytls_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/relay/anytls/anytlstest"
)

// echo returns the address of a server that sends back what it gets and hangs up after the client's "bye".
func echo(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 64<<10)
				for {
					n, err := c.Read(buf)
					if err != nil {
						return
					}
					_, _ = c.Write(buf[:n])
					if string(buf[:n]) == "bye" {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func dial(t *testing.T, target anytls.Target) net.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c, err := anytls.Dial(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func roundTrip(t *testing.T, c net.Conn, size int) {
	t.Helper()
	want := make([]byte, size)
	_, _ = rand.Read(want)
	go func() { _, _ = c.Write(want) }()
	got := make([]byte, size)
	if _, err := io.ReadFull(c, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("the data came back changed")
	}
}

// settle waits for the session of a closed stream to be free again, which happens behind Close.
func settle() { time.Sleep(100 * time.Millisecond) }

func TestStreamsShareOneSession(t *testing.T) {
	srv := anytlstest.Start(t, "secret")
	target := srv.Target(echo(t))
	for _, size := range []int{1, 1000, 3 << 20} {
		c := dial(t, target)
		roundTrip(t, c, size)
		_ = c.Close()
		if _, err := c.Write([]byte("x")); err == nil {
			t.Fatal("wrote to a closed connection")
		}
		settle()
	}
	if s, n := srv.Sessions.Load(), srv.Streams.Load(); s != 1 || n != 3 {
		t.Fatalf("%d sessions for %d streams", s, n)
	}
	if srv.Heartbeats.Load() != 1 {
		t.Fatal("the heartbeat was not answered")
	}
	if got := srv.Settings(); len(got) != 1 || !strings.HasPrefix(got[0], "v=2\nclient=kaji/") {
		t.Fatalf("settings = %q", got)
	}
}

func TestConcurrentStreams(t *testing.T) {
	srv := anytlstest.Start(t, "secret")
	target := srv.Target(echo(t))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 5 {
				c, err := anytls.Dial(t.Context(), target)
				if err != nil {
					t.Error(err)
					return
				}
				go func() { _, _ = c.Write([]byte("hello")) }()
				if _, err := io.ReadFull(c, make([]byte, 5)); err != nil {
					t.Error(err)
				}
				_ = c.Close()
			}
		})
	}
	wg.Wait()
	if s := srv.Sessions.Load(); s > 40 || s < 1 {
		t.Fatalf("%d sessions", s)
	}
}

func TestServerEndsTheStream(t *testing.T) {
	srv := anytlstest.Start(t, "secret")
	target := srv.Target(echo(t))
	c := dial(t, target)
	if _, err := c.Write([]byte("bye")); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(c); err != nil || string(got) != "bye" {
		t.Fatalf("read %q, %v", got, err)
	}
	_ = c.Close()
	settle()
	roundTrip(t, dial(t, target), 10)
	if n := srv.Sessions.Load(); n != 1 {
		t.Fatalf("%d sessions", n)
	}
}

func TestDeadlines(t *testing.T) {
	srv := anytlstest.Start(t, "secret")
	c := dial(t, srv.Target(echo(t)))
	_ = c.SetDeadline(time.Now().Add(30 * time.Millisecond))
	var ne net.Error
	if _, err := c.Read(make([]byte, 1)); !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("read ended with %v", err)
	}
	_ = c.SetDeadline(time.Time{})
	roundTrip(t, c, 100)
}

func TestLostSessionIsReplaced(t *testing.T) {
	srv := anytlstest.Start(t, "secret")
	target := srv.Target(echo(t))
	c := dial(t, target)
	roundTrip(t, c, 10)
	srv.DropAll()
	if _, err := c.Read(make([]byte, 1)); err == nil || err == io.EOF {
		t.Fatalf("a lost connection ended with %v", err)
	}
	c = dial(t, target)
	roundTrip(t, c, 10)
	_ = c.Close()
	settle()
	// The kept session no longer answers, as after a change of network. A new one would not either, so the caller's limit applies.
	srv.Mute.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if _, err := anytls.Dial(ctx, target); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("dial ended with %v", err)
	}
	if n := srv.Sessions.Load(); n != 3 {
		t.Fatalf("%d sessions, want a new one after the kept one gave no answer", n)
	}
}

func TestLegacyServer(t *testing.T) {
	srv := anytlstest.Start(t, "secret")
	srv.Legacy = true
	roundTrip(t, dial(t, srv.Target(echo(t))), 100000)
}

func TestFailuresSayWhatIsWrong(t *testing.T) {
	srv := anytlstest.Start(t, "secret")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	good := srv.Target(echo(t))

	wrong := good
	wrong.Password = "hunter2"
	if _, err := anytls.Dial(ctx, wrong); !errors.Is(err, anytls.ErrRefused) {
		t.Errorf("wrong password: %v", err)
	}

	unreachable := good
	unreachable.Daemon = "127.0.0.1:1"
	if _, err := anytls.Dial(ctx, unreachable); err == nil || !strings.Contains(err.Error(), "could not reach the computer") {
		t.Errorf("unreachable computer: %v", err)
	}

	unpinned := good
	unpinned.PinSHA256 = ""
	var cert *anytls.CertificateError
	if _, err := anytls.Dial(ctx, unpinned); !errors.As(err, &cert) || cert.Fingerprint != srv.PinSHA256 {
		t.Errorf("self-signed certificate: %v", err)
	}
	other := good
	other.PinSHA256 = strings.Repeat("00", 32)
	cert = nil
	if _, err := anytls.Dial(ctx, other); !errors.As(err, &cert) || cert.Fingerprint != srv.PinSHA256 {
		t.Errorf("another certificate: %v", err)
	}
	other.Password = ""
	if _, err := anytls.Dial(ctx, other); err == nil {
		t.Error("dialed without a password")
	}
	// Only the wrong password and the unreachable computer got as far as a session.
	if n := srv.Sessions.Load(); n != 1 {
		t.Errorf("%d sessions", n)
	}
}

func TestPaddingShapesTheRecords(t *testing.T) {
	srv := anytlstest.Start(t, "secret")
	srv.Padding = "stop=3\n0=10-10\n1=600-600\n2=50-50,700-700"
	target := srv.Target(echo(t))
	first := dial(t, target)
	roundTrip(t, first, 10)
	// While the first stream is open the second needs a session of its own, which uses the scheme the server sent.
	second := dial(t, target)
	roundTrip(t, second, 10)
	records := srv.Records()
	if len(records) != 2 || len(records[0]) < 2 || len(records[1]) < 4 {
		t.Fatalf("records = %v", records)
	}
	if r := records[0]; r[0] != 32+2+30 || r[1] < 100 || r[1] > 400 {
		t.Errorf("initial scheme sent %v", r)
	}
	if r := records[1]; r[0] != 32+2+10 || r[1] != 600 || r[2] != 50 || r[3] != 700 {
		t.Errorf("the server's scheme sent %v", r)
	}
	if s := srv.Settings(); strings.TrimPrefix(s[0], "v=2") == strings.TrimPrefix(s[1], "v=2") {
		t.Error("both sessions named the same scheme")
	}
}

// TestSingBox runs against a real server: KAJI_SING_BOX=/path/to/sing-box go test ./anytls -run SingBox
func TestSingBox(t *testing.T) {
	bin := os.Getenv("KAJI_SING_BOX")
	if bin == "" {
		t.Skip("KAJI_SING_BOX is not set")
	}
	dir := t.TempDir()
	out, err := exec.Command("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "2", "-subj", "/CN=home.example.test",
		"-keyout", filepath.Join(dir, "key.pem"), "-out", filepath.Join(dir, "cert.pem")).CombinedOutput()
	if err != nil {
		t.Fatalf("openssl: %v: %s", err, out)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	_ = ln.Close()
	cfg, _ := json.Marshal(map[string]any{
		"log": map[string]any{"level": "debug"},
		"inbounds": []any{map[string]any{
			"type": "anytls", "listen": "127.0.0.1", "listen_port": addr.Port, "users": []any{map[string]any{"name": "kaji", "password": "correct horse"}},
			"padding_scheme": []string{"stop=3", "0=20-40", "1=200-300", "2=300-400,c,500-600"},
			"tls":            map[string]any{"enabled": true, "certificate_path": filepath.Join(dir, "cert.pem"), "key_path": filepath.Join(dir, "key.pem")},
		}},
		"outbounds": []any{map[string]any{"type": "direct"}},
	})
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	cmd := exec.Command(bin, "run", "-c", path)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		c, err := net.Dial("tcp", addr.String())
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sing-box does not listen: %s", log.String())
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	target := anytls.Target{Server: addr.String(), Password: "correct horse", Daemon: echo(t)}
	var cert *anytls.CertificateError
	if _, err := anytls.Dial(ctx, target); !errors.As(err, &cert) {
		t.Fatalf("self-signed certificate: %v", err)
	}
	target.PinSHA256 = cert.Fingerprint
	for _, size := range []int{1, 100000, 8 << 20} {
		c := dial(t, target)
		roundTrip(t, c, size)
		_ = c.Close()
		settle()
	}
	c := dial(t, target)
	_, _ = c.Write([]byte("bye"))
	if got, err := io.ReadAll(c); err != nil || string(got) != "bye" {
		t.Fatalf("read %q, %v", got, err)
	}
	unreachable := target
	unreachable.Daemon = "127.0.0.1:1"
	if _, err := anytls.Dial(ctx, unreachable); err == nil || !strings.Contains(err.Error(), "could not reach the computer") {
		t.Errorf("unreachable computer: %v", err)
	}
	wrong := target
	wrong.Password = "hunter2"
	if _, err := anytls.Dial(ctx, wrong); !errors.Is(err, anytls.ErrRefused) {
		t.Errorf("wrong password: %v", err)
	}
}
