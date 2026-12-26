//go:build !js

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/hub"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newPass7TestDaemon(t *testing.T) *Daemon {
	t.Helper()
	home := t.TempDir()
	cfgMgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	am, err := session.NewManager(st, providers.NewRegistry(cfgMgr.Config()))
	if err != nil {
		t.Fatal(err)
	}
	return &Daemon{
		cfgMgr:     cfgMgr,
		store:      st,
		sessions:   am,
		hub:        hub.NewManager(st),
		secrets:    secrets.NewService(st, home),
		listenAddr: "127.0.0.1:6767",
		clients:    make(map[string]*wsClient),
		startedAt:  time.Now().UTC(),
	}
}

func TestPass7AppendJSONTimeParity(t *testing.T) {
	jst := time.FixedZone("JST", 9*3600)
	negHalf := time.FixedZone("NEG", -(5*3600 + 30*60))
	zeroZone := time.FixedZone("Z0", 0)
	times := []time.Time{
		time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 26, 10, 30, 45, 1, time.UTC),
		time.Date(2026, 12, 26, 10, 30, 45, 123456000, time.UTC),
		time.Date(2026, 12, 26, 10, 30, 45, 500000000, time.UTC),
		time.Date(2026, 12, 26, 10, 30, 45, 999999999, jst),
		time.Date(2026, 1, 2, 3, 4, 5, 70000, negHalf),
		time.Date(2026, 6, 15, 12, 0, 0, 0, zeroZone),
		time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC),
	}
	for _, ts := range times {
		want, err := json.Marshal(ts)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := appendJSONTime(nil, ts)
		if !ok {
			t.Fatalf("appendJSONTime(%v) returned ok=false", ts)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("time %v: got %s, want %s", ts, got, want)
		}
	}
	if _, ok := appendJSONTime(nil, time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Fatal("expected year 10000 to return ok=false")
	}
}

func TestPass7PermissionsAppendJSONParity(t *testing.T) {
	cases := [][]protocol.DaemonPermission{
		nil,
		{protocol.PermDaemonRead},
		{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite, protocol.PermHubExecute},
		protocol.AllDaemonPermissions,
	}
	for i, perms := range cases {
		sp := newSessionPermissions(perms)
		want, err := json.Marshal(sp.list())
		if err != nil {
			t.Fatal(err)
		}
		got := sp.appendJSON(nil)
		if !bytes.Equal(got, want) {
			t.Fatalf("case %d: got %s, want %s", i, got, want)
		}
	}
}

func TestPass7FlushClientsChangedWireParity(t *testing.T) {
	d := newPass7TestDaemon(t)
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)

	makeClient := func(id string, ct protocol.ClientType, name string, perms []protocol.DaemonPermission, offset time.Duration, sub, subAll, authed bool) *wsClient {
		c := &wsClient{
			id:          id,
			clientID:    "cli-" + id,
			clientType:  ct,
			appVersion:  "1.2.3",
			principalID: "pr-" + id,
			transport:   benchNoopTransport{},
			sendCh:      make(chan outboundFrame, 4),
			connectedAt: base.Add(offset),
			meta: connMeta{
				transport:  protocol.SessionTransportLocal,
				remoteAddr: "127.0.0.1:12345",
			},
			clientsSub:    sub,
			clientsSubAll: subAll,
		}
		if name != "" {
			c.meta.clientInfo = &protocol.HelloClientInfo{Name: name, Platform: "darwin"}
		}
		c.setAuthLocked(authed, newSessionPermissions(perms))
		d.addClient(c)
		t.Cleanup(func() {
			d.removeClient(c)
			c.close()
		})
		return c
	}

	// Mix of desktop (first, middle, last), internal CLI, internal MCP, host link CLI, and unauthenticated observer.
	cFirst := makeClient("s-0", protocol.ClientDesktop, "Desktop 0", protocol.AllDaemonPermissions, 0, true, false, true)
	cIntCLI := makeClient("s-1", protocol.ClientCLI, "cli-tool", []protocol.DaemonPermission{protocol.PermDaemonRead}, time.Second, true, false, true)
	cMid := makeClient("s-2", protocol.ClientDesktop, `Web "quoted"`, []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite}, 2*time.Second, true, true, true)
	cHostLink := makeClient("s-3", protocol.ClientCLI, "Kaji host link", protocol.AllDaemonPermissions, 3*time.Second, false, false, true)
	cIntMCP := makeClient("s-4", protocol.ClientMCP, "mcp", []protocol.DaemonPermission{protocol.PermWorkspaceRead}, 4*time.Second, true, true, true)
	cLast := makeClient("s-5", protocol.ClientDesktop, "Desktop Last", protocol.AllDaemonPermissions, 5*time.Second, true, false, true)
	cUnauth := makeClient("s-6", protocol.ClientDesktop, "Unauth", nil, 6*time.Second, true, false, false)
	_ = cHostLink

	d.flushClientsChanged()

	observers := []struct {
		name            string
		c               *wsClient
		includeInternal bool
	}{
		{"first_public", cFirst, false},
		{"internal_cli_public", cIntCLI, false},
		{"middle_all", cMid, true},
		{"internal_mcp_all", cIntMCP, true},
		{"last_public", cLast, false},
		{"unauth_public", cUnauth, false},
	}

	for _, ob := range observers {
		t.Run(ob.name, func(t *testing.T) {
			select {
			case frame := <-ob.c.sendCh:
				wantSnap := d.connectedClientsSnapshot(ob.c, ob.includeInternal)
				want, err := marshalSessionEvent(protocol.MsgDaemonClientsChanged, wantSnap)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(frame.data, want) {
					t.Fatalf("wire mismatch:\n got: %s\nwant: %s", frame.data, want)
				}
			default:
				t.Fatalf("no frame delivered to %s", ob.name)
			}
		})
	}
}

func TestPass7ScanJSONValueBoundsParity(t *testing.T) {
	inputs := []string{
		`{"clientId":"cli-1","activeWorkspaceId":"ws-1","focused":true}`,
		`{"a":1,"b":-2.5,"c":1e-3,"d":[null,false,true,0,"hello"],"e":{}}`,
		`{"escaped":"line1\nline2\"quoted\"","utf8":"日本語"}`,
		`"plain"`,
		`12345`,
		`true`,
		`false`,
		`null`,
		`{"bad":01}`,
		`{"bad":1.}`,
		`{"bad":1e}`,
		`{"unterminated": [1, 2}`,
		`{"trailing": 1,}`,
		`{"ctrl":"bad` + "\x01" + `"}`,
	}
	for _, in := range inputs {
		b := []byte(in)
		wantValid := json.Valid(b)
		start, end, ok := scanJSONValueBounds(b, 0)
		if ok != wantValid {
			t.Errorf("%q: ok=%v, want json.Valid=%v", in, ok, wantValid)
			continue
		}
		if ok && (start != 0 || end != len(b)) {
			t.Errorf("%q: bounds=[%d:%d], want [0:%d]", in, start, end, len(b))
		}
	}
}

func TestPass7ControlCenterTaskOrderParity(t *testing.T) {
	d := newPass7TestDaemon(t)
	c := newControlCenter(d, nil)
	defer c.close()

	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	c.mu.Lock()
	for i := 5; i >= 1; i-- {
		key := fmt.Sprintf("T-%d", i)
		c.setTaskLocked(store.ControlTask{
			Key:          key,
			Title:        "Task " + key,
			ServerID:     c.local.serverID,
			SessionID:    "se-" + key,
			State:        protocol.HookStateRunning,
			RegisteredAt: base.Add(time.Duration(i) * time.Minute),
		})
	}
	list1 := c.taskListLocked()
	if len(list1) != 5 || list1[0].Key != "T-1" || list1[4].Key != "T-5" {
		c.mu.Unlock()
		t.Fatalf("unexpected initial order: %+v", list1)
	}
	// Mutate RegisteredAt directly in map (bypassing setTaskLocked) to verify fallback detects out-of-order.
	t5 := c.tasks["T-5"]
	t5.RegisteredAt = base.Add(-time.Hour)
	c.tasks["T-5"] = t5
	list2 := c.taskListLocked()
	c.mu.Unlock()
	if len(list2) != 5 || list2[0].Key != "T-5" || list2[1].Key != "T-1" {
		t.Fatalf("direct mutation not detected: %+v", list2)
	}
}

func TestPass7SessionPreferencesRawParity(t *testing.T) {
	d := newPass7TestDaemon(t)
	model := "claude-opus-4-6"
	prefs, err := d.sessionPreferences(&protocol.SessionPreferenceChange{Provider: "claude", Model: &model})
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(prefs)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.sessionPreferencesRaw()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("preferences raw mismatch:\n got: %s\nwant: %s", got, want)
	}
}
