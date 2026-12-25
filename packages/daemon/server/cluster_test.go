//go:build !js

package server_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestClusterWithoutABalancer(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", DesktopManaged: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := connectLifecycleTestClient(t, d.WSURL())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := cl.ClusterStatus(ctx)
	if err != nil || st.BalancerPID != 0 || len(st.Members) != 1 || st.Members[0].PID != os.Getpid() || st.Members[0].State != protocol.ClusterActive || st.Members[0].StartedAt.IsZero() {
		t.Fatalf("status %+v, %v", st, err)
	}
	if err := cl.ClusterAction(ctx, protocol.ClusterActionRequest{Action: protocol.ClusterUpdate}); err == nil || !strings.Contains(err.Error(), "desktop app") {
		t.Fatalf("action: %v", err)
	}
}
