//go:build !js

package server

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fleetDaemon is a daemon that keeps its address and home over a restart.
type fleetDaemon struct {
	*Daemon
	home, addr string
	cl         *client.Client
	// first is an address the daemon announces before its real one.
	first string
}

func newFleetDaemon(t *testing.T) *fleetDaemon {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return &fleetDaemon{home: t.TempDir(), addr: ln.Addr().String()}
}

func (f *fleetDaemon) start(t *testing.T) *fleetDaemon {
	t.Helper()
	url := "ws://" + f.addr + "/ws"
	d, err := Start(Options{HomeDir: f.home, ListenAddr: f.addr, Fleet: &FleetOptions{
		SelfAddresses: func(protocol.ConnectedHost) []string {
			if f.first != "" {
				return []string{f.first, url}
			}
			return []string{url}
		},
		ShareAddress: func(h protocol.ConnectedHost) string {
			if h.AuthToken != "" {
				return ""
			}
			return h.URL
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	f.Daemon = d
	f.cl = nil
	if !d.cfgMgr.PasswordConfigured() {
		f.cl = dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	}
	return f
}

func startFleet(t *testing.T, n int) []*fleetDaemon {
	t.Helper()
	out := make([]*fleetDaemon, n)
	for i := range out {
		out[i] = newFleetDaemon(t).start(t)
	}
	return out
}

func (f *fleetDaemon) add(t *testing.T, name string, to *fleetDaemon) protocol.ConnectedHost {
	t.Helper()
	h, err := f.cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: name, URL: to.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (f *fleetDaemon) host(t *testing.T, of *fleetDaemon) (protocol.ConnectedHost, bool) {
	t.Helper()
	list, err := f.listHosts()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(h protocol.ConnectedHost) bool { return h.ServerID == of.ServerID() })
	if i < 0 {
		return protocol.ConnectedHost{}, false
	}
	return list[i], true
}

// wantMesh waits until every daemon is linked to every other one and to nothing else.
func wantMesh(t *testing.T, all ...*fleetDaemon) {
	t.Helper()
	waitFor(t, 20*time.Second, "a full mesh", func() bool {
		for _, d := range all {
			list, err := d.listHosts()
			if err != nil || len(list) != len(all)-1 {
				return false
			}
			for _, other := range all {
				if other == d {
					continue
				}
				if h, ok := d.host(t, other); !ok || h.Status != "online" {
					return false
				}
			}
		}
		return true
	})
}

func TestAddingAHostOnceMeshesTheFleet(t *testing.T) {
	d := startFleet(t, 5)
	names := []string{"", "beta", "gamma", "delta", "epsilon"}
	for i := 1; i < 4; i++ {
		d[0].add(t, names[i], d[i])
	}
	wantMesh(t, d[:4]...)
	// One more daemon joins through one that was itself only told about the others.
	d[2].add(t, names[4], d[4])
	wantMesh(t, d...)
	for i, on := range d {
		for j := 1; j < len(d); j++ {
			if h, ok := on.host(t, d[j]); i != j && (!ok || h.Name != names[j]) {
				t.Errorf("daemon %d calls daemon %d %q, want %q", i, j, h.Name, names[j])
			}
		}
	}

	// Removed on one daemon, a host is gone everywhere, and it forgets the others.
	h, _ := d[1].host(t, d[3])
	if err := d[1].cl.RemoveHubHost(t.Context(), h.ID); err != nil {
		t.Fatal(err)
	}
	rest := []*fleetDaemon{d[0], d[1], d[2], d[4]}
	wantMesh(t, rest...)
	waitFor(t, 20*time.Second, "the removed daemon to forget the fleet", func() bool {
		if list, err := d[3].listHosts(); err != nil || len(list) > 0 {
			// What it does by itself every two minutes.
			d[3].conn.fleet.Exchange()
			return false
		}
		return true
	})
	wantMesh(t, rest...)

	// Added again, it is back everywhere.
	d[4].add(t, names[3], d[3])
	wantMesh(t, d...)
}

// Hosts that were added before daemons shared them spread too, which is how an existing fleet gets its mesh.
func TestFleetOfAnEarlierVersionMeshes(t *testing.T) {
	b, c := newFleetDaemon(t).start(t), newFleetDaemon(t).start(t)
	a := newFleetDaemon(t)
	st, err := store.Open(a.home)
	if err != nil {
		t.Fatal(err)
	}
	for id, d := range map[string]*fleetDaemon{"host-b": b, "host-c": c} {
		if _, err := st.SaveConnectedHost(protocol.ConnectedHost{ID: id, Name: id, URL: d.WSURL(), ServerID: d.ServerID()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	wantMesh(t, a.start(t), b, c)
}

// A daemon that was away while a host was removed does not bring it back.
func TestRemovedHostStaysRemoved(t *testing.T) {
	d := startFleet(t, 4)
	a, b, c, gone := d[0], d[1], d[2], d[3]
	a.add(t, "b", b)
	a.add(t, "c", c)
	a.add(t, "gone", gone)
	wantMesh(t, d...)
	c.Close()
	h, _ := a.host(t, gone)
	if err := a.cl.RemoveHubHost(t.Context(), h.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "b to drop the host", func() bool { _, ok := b.host(t, gone); return !ok })
	gone.Close()
	c.start(t)
	wantMesh(t, a, b, c)
}

func TestFleetKeepsCredentialsAndPrivateHosts(t *testing.T) {
	a, b := newFleetDaemon(t).start(t), newFleetDaemon(t).start(t)
	locked := newFleetDaemon(t)
	setPassword(t, locked.home, "s3cret")
	locked.start(t)
	private := newFleetDaemon(t)
	if err := os.WriteFile(filepath.Join(private.home, "config.yaml"), []byte("private_hosts: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	private.start(t)
	if _, err := a.cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "locked", URL: locked.WSURL(), AuthToken: "s3cret"}); err != nil {
		t.Fatal(err)
	}
	private.add(t, "a", a)
	waitFor(t, 10*time.Second, "the links", func() bool {
		h, _ := a.host(t, locked)
		p, _ := private.host(t, a)
		return h.Status == "online" && p.Status == "online"
	})
	a.add(t, "b", b)
	waitFor(t, 10*time.Second, "b to learn of a", func() bool { _, ok := b.host(t, a); return ok })
	res, err := a.conn.fleet.Receive(t.Context(), protocol.FleetSync{ServerID: b.ServerID()})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range res.Members {
		if m.ServerID == locked.ServerID() && len(m.Addresses) > 0 {
			t.Errorf("a host with a password is shared: %+v", m)
		}
		if m.ServerID == private.ServerID() {
			t.Errorf("a private daemon is shared: %+v", m)
		}
	}
	if _, ok := b.host(t, locked); ok {
		t.Error("b lists a host it has no password for")
	}
	if list, _ := private.listHosts(); len(list) != 1 {
		t.Errorf("a private daemon learned hosts: %+v", list)
	}
	if _, err := private.conn.fleet.Receive(t.Context(), protocol.FleetSync{ServerID: a.ServerID()}); err == nil {
		t.Error("a private daemon answered an exchange")
	}
}

// The first address a daemon announces may not work from where the other one is.
func TestFleetFindsTheAddressThatWorks(t *testing.T) {
	a, b, other := newFleetDaemon(t), newFleetDaemon(t).start(t), newFleetDaemon(t).start(t)
	// Another daemon answers there, so only its identity tells that it is the wrong one.
	a.first = other.WSURL()
	a.start(t)
	a.add(t, "b", b)
	waitFor(t, 20*time.Second, "b to reach a", func() bool {
		h, ok := b.host(t, a)
		return ok && h.Status == "online" && h.URL == a.WSURL()
	})
}

// A host the user adds replaces the same one that was learned, under whichever address.
func TestUserRecordReplacesTheLearnedOne(t *testing.T) {
	d := startFleet(t, 3)
	d[0].add(t, "b", d[1])
	d[0].add(t, "c", d[2])
	wantMesh(t, d...)
	mine := func(url string) func() bool {
		return func() bool {
			h, ok := d[1].host(t, d[2])
			list, _ := d[1].listHosts()
			return ok && h.Name == "mine" && h.URL == url && !h.FromFleet && h.Status == "online" && len(list) == 2
		}
	}
	d[1].add(t, "mine", d[2])
	waitFor(t, 10*time.Second, "the same address", mine(d[2].WSURL()))

	alias := strings.Replace(d[0].WSURL(), "127.0.0.1", "localhost", 1)
	if _, err := d[2].cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "first", URL: alias}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "another address", func() bool {
		h, ok := d[2].host(t, d[0])
		list, _ := d[2].listHosts()
		return ok && h.Name == "first" && h.URL == alias && h.Status == "online" && len(list) == 2
	})
}

func TestShareableAddress(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh is a shell script")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nfor a; do last=$a; done\ncase $last in\nbox) echo 'user dev'; echo 'hostname 192.0.2.7'; echo 'port 2222';;\nloop) echo 'user dev'; echo 'hostname 127.0.0.1'; echo 'port 22';;\n*) echo \"user ${last%@*}\"; echo \"hostname ${last#*@}\"; echo 'port 22';;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, c := range []struct{ url, token, want string }{
		{url: "ssh://box?daemonPort=7000", want: "ssh://dev@192.0.2.7:2222?daemonPort=7000"},
		{url: "ssh://dev@192.0.2.8", want: "ssh://dev@192.0.2.8"},
		{url: "ssh://loop"},
		{url: "ssh://root@192.0.2.9?identityFile=%2Fk&knownHostsFile=%2Fh"},
		{url: "ws://192.0.2.1:6767/ws", want: "ws://192.0.2.1:6767/ws"},
		{url: "ws://192.0.2.1:6767/ws", token: "x"},
		{url: "ws://localhost:6767/ws"},
		{url: "ws://127.0.0.1:6767/ws"},
		{url: "wss://me:pw@example.com/ws"},
		{url: "wss://example.com/ws?token=x"},
		{url: "anytls://pw@example.com:443"},
	} {
		if got := shareableAddress(context.Background(), protocol.ConnectedHost{URL: c.url, AuthToken: c.token}); got != c.want {
			t.Errorf("%s: %q, want %q", c.url, got, c.want)
		}
	}
}
