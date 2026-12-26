//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFleetPageShowsEveryHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, link := newPlacedHosts(t, ctx, 4)
	here.cpu.Store(90)
	there.cpu.Store(5)
	here.conn.placer.Refresh(ctx)
	base := "http://" + here.listenAddr

	read := func() protocol.FleetStatus {
		t.Helper()
		here.fleet.mu.Lock()
		here.fleet.last = protocol.FleetStatus{}
		here.fleet.mu.Unlock()
		resp, err := http.Get(base + protocol.FleetDataPath)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var st protocol.FleetStatus
		if err := json.NewDecoder(resp.Body).Decode(&st); err != nil || resp.StatusCode != http.StatusOK || len(st.Nodes) != 2 {
			t.Fatalf("status %d, %+v, %v", resp.StatusCode, st, err)
		}
		return st
	}
	st := read()
	own, other := st.Nodes[0], st.Nodes[1]
	if own.ID != "" || own.State != protocol.FleetActive || own.Status == nil || own.Status.ServerID != here.cfgMgr.ServerID() || own.Version != Version || own.Reason != protocol.PlacementCPU || own.Next {
		t.Errorf("own node %+v", own)
	}
	if other.ID != link || other.Name != "Build Server" || other.State != protocol.FleetActive || other.Status == nil || other.Status.StartedAt.IsZero() || other.Load == nil || other.Load.Caps.MaxSessions != 4 || !other.Next {
		t.Errorf("connected node %+v", other)
	}
	if len(own.History) == 0 || len(other.History) == 0 || other.History[0].MemoryPercent == nil {
		t.Errorf("history of this host %+v, of the connected one %+v", own.History, other.History)
	}

	there.Close()
	waitFor(t, 20*time.Second, "the closed host to show as offline", func() bool {
		n := read().Nodes[1]
		return n.State == protocol.FleetOffline && n.Status == nil && n.Load == nil && n.Version == Version && len(n.History) > 0
	})
}

func TestFleetPageLoadsOnlyWhatIsServed(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	base, err := url.Parse("http://" + d.listenAddr + protocol.FleetPath)
	if err != nil {
		t.Fatal(err)
	}
	get := func(ref, ifNoneMatch string) (*http.Response, string) {
		t.Helper()
		u, err := base.Parse(ref)
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, u.String(), nil)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, string(body)
	}

	page, html := get("", "")
	if page.StatusCode != http.StatusOK || page.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("page %d %v", page.StatusCode, page.Header)
	}
	if csp := page.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "unsafe") {
		t.Errorf("content security policy %q", csp)
	}
	types := map[string]string{".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8"}
	// The files the page names, and the modules those import.
	queue := []string{""}
	bodies := map[string]string{"": html}
	refs := regexp.MustCompile(`(?:\b(?:href|src)=|\bfrom |\bimport )"([^"]+)"`)
	for len(queue) > 0 {
		from := queue[0]
		queue = queue[1:]
		for _, m := range refs.FindAllStringSubmatch(bodies[from], -1) {
			ref := m[1]
			if from != "" {
				ref = path.Join(path.Dir(from), ref)
			}
			if _, seen := bodies[ref]; seen {
				continue
			}
			resp, body := get(ref, "")
			if want := types[path.Ext(ref)]; resp.StatusCode != http.StatusOK || want == "" || resp.Header.Get("Content-Type") != want {
				t.Errorf("%s, which %q loads: %d %s", ref, from, resp.StatusCode, resp.Header.Get("Content-Type"))
			}
			bodies[ref] = body
			queue = append(queue, ref)
		}
	}
	for _, ref := range []string{"status/app.js", "status/model.js", "status/words.js", "status/style.css"} {
		if bodies[ref] == "" {
			t.Errorf("the page does not load %s", ref)
		}
	}

	for ref := range bodies {
		resp, _ := get(ref, "")
		tag := resp.Header.Get("ETag")
		if tag == "" || resp.Header.Get("Cache-Control") != "no-cache" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%q: headers %v", ref, resp.Header)
		}
		for _, match := range []string{tag, "W/" + tag, `"other", ` + tag} {
			if resp, body := get(ref, match); resp.StatusCode != http.StatusNotModified || body != "" {
				t.Errorf("%q with If-None-Match %s: %d, %d bytes", ref, match, resp.StatusCode, len(body))
			}
		}
		if resp, body := get(ref, `"other"`); resp.StatusCode != http.StatusOK || body != bodies[ref] {
			t.Errorf("%q with the tag of another version: %d, %d bytes", ref, resp.StatusCode, len(body))
		}
	}

	_, index := get("/", "")
	for _, ref := range []string{"status/", "status/index.html", "status/missing.js", "status/testdata", "status/testdata/fleet.json", "status/test/model.test.js", "status/test%2Fmodel.test.js", "status/model.test.js", "status/..%2Ffleet.go", "status/.js"} {
		// Deeper paths belong to the web client, which answers every address with its own page.
		if resp, body := get(ref, ""); resp.StatusCode != http.StatusNotFound && body != index {
			t.Errorf("%s: %d %.80s", ref, resp.StatusCode, body)
		}
	}
	err = fs.WalkDir(fleetFiles, ".", func(name string, e fs.DirEntry, err error) error {
		if strings.Contains(name, "test") {
			t.Errorf("%s is part of the daemon", name)
		}
		return err
	})
	if err != nil {
		t.Error(err)
	}
}

func TestFleetReadersShareOneRound(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// Stands for a round that a slow host holds up.
	release := make(chan struct{})
	round := d.fleet.flight.DoChan("", func() (any, error) {
		<-release
		return protocol.FleetStatus{Nodes: []protocol.FleetNode{{Name: "shared"}}}, nil
	})
	gone, leave := context.WithCancel(t.Context())
	leave()
	if _, err := d.fleetStatus(gone); !errors.Is(err, context.Canceled) {
		t.Errorf("a reader who left gets %v", err)
	}
	got := make(chan protocol.FleetStatus, 1)
	go func() {
		st, _ := d.fleetStatus(t.Context())
		got <- st
	}()
	select {
	case st := <-got:
		t.Fatalf("a reader did not wait for the round: %+v", st)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	<-round
	if st := <-got; len(st.Nodes) != 1 || st.Nodes[0].Name != "shared" {
		t.Errorf("a reader got another round: %+v", st)
	}
}

func TestFleetDataNeedsTheSameCredentialAsAClient(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	get := func(remote, token string) int {
		r := httptest.NewRequest(http.MethodGet, protocol.FleetDataPath, nil)
		r.RemoteAddr, r.Host = remote, "127.0.0.1:6767"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		d.httpServer.Handler.ServeHTTP(w, r)
		return w.Code
	}
	const local, tailnet = "127.0.0.1:5000", "100.100.1.2:5000"
	expect := func(what string, got, want int) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %d, want %d", what, got, want)
		}
	}
	expect("without a password", get(local, ""), http.StatusOK)
	expect("from the tailnet", get(tailnet, ""), http.StatusUnauthorized)
	expect("with an invitation", get(local, invitationTokenPrefix+"x"), http.StatusUnauthorized)
	expect("with a revoked device", get(tailnet, deviceTokenPrefix+"x"), http.StatusUnauthorized)

	t.Setenv("KAJI_PASSWORD", "hunter2")
	expect("without the password", get(local, ""), http.StatusUnauthorized)
	expect("with a wrong password", get(local, "hunter3"), http.StatusUnauthorized)
	expect("with the password", get(local, "hunter2"), http.StatusOK)
	expect("with the password from the tailnet", get(tailnet, "hunter2"), http.StatusUnauthorized)
}
