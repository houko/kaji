//go:build !js

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/proxyenv"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The password of the proxy reaches the programs the daemon starts and nothing else: not config.yaml, not a client, not what is shown of a program's output.
func TestProxyPasswordStaysOnTheHost(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy", "NODE_USE_ENV_PROXY"} {
		t.Setenv(name, "")
	}
	const written, given = "written-in-the-file", "given$by@client"
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("proxy:\n  url: http://me:"+written+"@127.0.0.1:7890\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	check := func(what, address, password string) protocol.DaemonConfig {
		t.Helper()
		cfg, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Proxy.URL != address || cfg.Proxy.PasswordSet != (password != "") {
			t.Fatalf("%s: a client sees %+v", what, cfg.Proxy)
		}
		file, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		env := os.Getenv("HTTPS_PROXY")
		if password == "" {
			if env != address {
				t.Fatalf("%s: programs get %q", what, env)
			}
			return cfg
		}
		if strings.Contains(string(file), password) {
			t.Fatalf("%s: the password is in config.yaml", what)
		}
		login := url.UserPassword("me", password).String()
		if env != strings.Replace(address, "me", login, 1) {
			t.Fatalf("%s: programs get %q", what, env)
		}
		if shown := d.secretRedactor("").Redact("proxy " + env); !strings.Contains(shown, "[REDACTED:PROXY_PASSWORD]") || strings.Contains(shown, login) {
			t.Fatalf("%s: output shows %q", what, shown)
		}
		report, err := cl.Diagnostics(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(report, password) || strings.Contains(report, login) || !strings.Contains(report, "127.0.0.1:") {
			t.Fatalf("%s: the diagnostic report is\n%s", what, report)
		}
		return cfg
	}
	set := func(cfg protocol.DaemonConfig) {
		t.Helper()
		saved, err := cl.SetDaemonConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(saved.Proxy.URL, given) {
			t.Fatalf("the reply has the password: %+v", saved.Proxy)
		}
	}

	cfg := check("written in config.yaml", "http://me@127.0.0.1:7890", written)
	cfg.Proxy.URL = "me:" + given + "@127.0.0.1:7891"
	set(cfg)
	cfg = check("given by a client", "http://me@127.0.0.1:7891", given)
	// Another setting saved with what the client saw keeps the password.
	cfg.HostPressureWarnings = !cfg.HostPressureWarnings
	set(cfg)
	cfg = check("another setting saved", "http://me@127.0.0.1:7891", given)
	// It belongs to one address: another one does not get it.
	cfg.Proxy.URL = "http://me@127.0.0.1:7892"
	set(cfg)
	cfg = check("another address", "http://me@127.0.0.1:7892", "")

	cfg.Proxy.URL = "ftp://me:" + given + "@127.0.0.1"
	if _, err := cl.SetDaemonConfig(ctx, cfg); err == nil || strings.Contains(err.Error(), given) {
		t.Fatalf("an address that is no proxy: %v", err)
	}
	cfg.Proxy.URL = ""
	set(cfg)
	check("no proxy", "", "")
}

// A client from before the setting sends the config without it.
func TestConfigFromAnOlderClientKeepsTheProxy(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.Proxy.Bypass = "example.com" }); err != nil {
		t.Fatal(err)
	}
	if err := cl.Call(ctx, protocol.MsgDaemonConfigSetReq, map[string]any{"pluginsEnabled": true}, nil); err != nil {
		t.Fatal(err)
	}
	if got := d.cfgMgr.Config().Proxy.Bypass; got != "example.com" {
		t.Errorf("bypass = %q", got)
	}
}

// A test of the proxy says what is wrong without the password, and which proxy it was about.
func TestProxyTest(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy", "NODE_USE_ENV_PROXY"} {
		t.Setenv(name, "")
	}
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if !cl.ServerInfo().Features.ProxyTest {
		t.Fatal("the daemon does not say that it can test its proxy")
	}
	if _, err := cl.TestProxy(ctx); err == nil {
		t.Fatal("tested without a proxy")
	}

	const password = "given$by@client"
	var asked, signedIn atomic.Value
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, given, _ := (&http.Request{Header: http.Header{"Authorization": r.Header.Values("Proxy-Authorization")}}).BasicAuth()
		asked.Store(r.Method + " " + r.Host)
		signedIn.Store(given)
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	host := strings.TrimPrefix(proxy.URL, "http://")
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Proxy.URL = "http://" + url.UserPassword("me", password).String() + "@" + host
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	defer proxyenv.Set(nil, nil)
	res, err := cl.TestProxy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Proxy != "http://me@"+host || res.Host == "" || res.Error == "" || strings.Contains(res.Error, "client") {
		t.Errorf("result: %+v", res)
	}
	if asked.Load() != "CONNECT "+res.Host+":443" || signedIn.Load() != password {
		t.Errorf("the proxy was asked for %v, signed in with %v", asked.Load(), signedIn.Load())
	}
}
