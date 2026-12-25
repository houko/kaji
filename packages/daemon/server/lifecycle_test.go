//go:build !js

package server_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func connectLifecycleTestClient(t *testing.T, url string) *client.Client {
	t.Helper()
	cl := client.New(client.Options{URL: url}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("client connect failed: %v", err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func TestDaemonDiagnosticsAndLogs(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := connectLifecycleTestClient(t, d.WSURL())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if !cl.ServerInfo().Features.DaemonLifecycle {
		t.Fatal("server_info should advertise daemonLifecycle")
	}

	report, err := cl.Diagnostics(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, section := range []string{"Kaji diagnostics", "Daemon process", "Runtime config", "Sessions", "Workspaces", "Providers", "Connections", "Tools", "Daemon log tail"} {
		if !strings.Contains(report, section) {
			t.Errorf("diagnostics missing section %q:\n%s", section, report)
		}
	}
	if strings.Contains(report, d.Addr()) {
		t.Errorf("diagnostics leaked the listen address %s", d.Addr())
	}

	// An RPC failure is written to daemon.log, which the log tail returns.
	if err := cl.Call(ctx, "kaji.no_such_rpc.request", nil, nil); err == nil {
		t.Fatal("expected an unsupported RPC error")
	}
	logs, err := cl.DaemonLogs(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(logs.Path, "daemon.log") {
		t.Fatalf("unexpected log path %q", logs.Path)
	}
	joined := strings.Join(logs.Lines, "\n")
	for _, want := range []string{"daemon starting", "daemon listening", "rpc failed"} {
		if !strings.Contains(joined, want) {
			t.Errorf("daemon log missing %q:\n%s", want, joined)
		}
	}

	st, err := cl.DaemonStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st["pid"] == nil || st["startedAt"] == nil || st["logPath"] != logs.Path {
		t.Fatalf("status lacks lifecycle fields: %v", st)
	}
}

func TestDaemonRestartRefusedWithoutHost(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := connectLifecycleTestClient(t, d.WSURL())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := cl.RestartServer(ctx, protocol.RestartServerRequest{}); err == nil || !strings.Contains(err.Error(), "cannot restart") {
		t.Fatalf("expected restart to be refused, got %v", err)
	}
	if _, err := http.Get("http://" + d.Addr() + "/health"); err != nil {
		t.Fatalf("daemon should keep running after a refused restart: %v", err)
	}
}

func TestDaemonLifecycleRPCsReachHost(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(context.Context, *client.Client) (protocol.LifecycleAck, error)
		want server.LifecycleIntent
		ack  string
	}{
		{
			name: "restart keeps terminals by default",
			call: func(ctx context.Context, cl *client.Client) (protocol.LifecycleAck, error) {
				return cl.RestartServer(ctx, protocol.RestartServerRequest{Reason: "test"})
			},
			want: server.LifecycleIntent{Action: server.LifecycleRestart, Reason: "test", KeepTerminals: true},
			ack:  "restart_requested",
		},
		{
			name: "restart can kill terminals",
			call: func(ctx context.Context, cl *client.Client) (protocol.LifecycleAck, error) {
				return cl.RestartServer(ctx, protocol.RestartServerRequest{KillTerminals: true})
			},
			want: server.LifecycleIntent{Action: server.LifecycleRestart, Reason: "client_request", KeepTerminals: false},
			ack:  "restart_requested",
		},
		{
			name: "shutdown closes terminals by default",
			call: func(ctx context.Context, cl *client.Client) (protocol.LifecycleAck, error) {
				return cl.ShutdownServer(ctx, false)
			},
			want: server.LifecycleIntent{Action: server.LifecycleShutdown, Reason: "client_request", KeepTerminals: false},
			ack:  "shutdown_requested",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := make(chan server.LifecycleIntent, 1)
			d, err := server.Start(server.Options{
				HomeDir:     t.TempDir(),
				ListenAddr:  "127.0.0.1:0",
				OnLifecycle: func(in server.LifecycleIntent) { got <- in },
			})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			cl := connectLifecycleTestClient(t, d.WSURL())
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			ack, err := tc.call(ctx, cl)
			if err != nil {
				t.Fatal(err)
			}
			if ack.Status != tc.ack || ack.PID == 0 || !ack.StartedAt.Equal(d.StartedAt()) {
				t.Fatalf("unexpected ack %+v", ack)
			}
			select {
			case in := <-got:
				if in != tc.want {
					t.Fatalf("intent = %+v, want %+v", in, tc.want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("host never received the lifecycle intent")
			}
			// The daemon closed itself before handing over the intent.
			hc := http.Client{Timeout: time.Second}
			if resp, err := hc.Get("http://" + d.Addr() + "/health"); err == nil {
				resp.Body.Close()
				t.Fatal("daemon still serving after a lifecycle request")
			}
		})
	}
}

func TestDaemonActsOnFirstLifecycleRequestOnly(t *testing.T) {
	got := make(chan server.LifecycleIntent, 4)
	d, err := server.Start(server.Options{
		HomeDir:     t.TempDir(),
		ListenAddr:  "127.0.0.1:0",
		OnLifecycle: func(in server.LifecycleIntent) { got <- in },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := connectLifecycleTestClient(t, d.WSURL())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := cl.RestartServer(ctx, protocol.RestartServerRequest{Reason: "first"}); err != nil {
		t.Fatal(err)
	}
	// A second request inside the flush window is acknowledged but must not start a second replacement.
	_, _ = cl.RestartServer(ctx, protocol.RestartServerRequest{Reason: "second"})
	select {
	case in := <-got:
		if in.Reason != "first" {
			t.Fatalf("first intent = %+v", in)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host never received the lifecycle intent")
	}
	select {
	case in := <-got:
		t.Fatalf("host received a second lifecycle intent %+v", in)
	case <-time.After(time.Second):
	}
}

func TestFailedDaemonKeepsRunningDaemonPIDRecord(t *testing.T) {
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// A second daemon for the same home cannot bind the taken address and closes itself.
	if _, err := server.Start(server.Options{HomeDir: home, ListenAddr: d.Addr()}); err == nil {
		t.Fatal("second daemon should fail to listen on a taken address")
	}
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := mgr.ReadPID()
	if err != nil {
		t.Fatalf("running daemon's PID record was removed: %v", err)
	}
	if rec.ListenAddr != d.Addr() || !rec.StartedAt.Equal(d.StartedAt()) {
		t.Fatalf("PID record = %+v, want the running daemon's", rec)
	}
	d.Close()
	if _, err := mgr.ReadPID(); err == nil {
		t.Fatal("closing the daemon should remove its own PID record")
	}
}
