//go:build !js

// Package proxyenv sends the daemon's own requests, and those of every program it starts, through one proxy: programs read it from the environment they inherit, the daemon from http.DefaultTransport.
package proxyenv

import (
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/net/http/httpproxy"
)

// local is reached directly whatever the setting says: agents talk to the daemon and to what they run on this machine.
var local = []string{"localhost", "127.0.0.1", "::1"}

var (
	mu sync.Mutex
	// inherited holds what the variables in use were before the first Set; a nil value was not set.
	inherited map[string]*string
	applied   string
	// current picks the proxy of a request while one is set.
	current atomic.Pointer[func(*url.URL) (*url.URL, error)]
)

// http.ProxyFromEnvironment reads the environment once per process, so the default transport asks here instead.
func init() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.Proxy = ForRequest
	}
}

// ForRequest is the proxy for req under the current setting, or the one of the environment while there is none.
func ForRequest(req *http.Request) (*url.URL, error) {
	if pick := current.Load(); pick != nil {
		return (*pick)(req.URL)
	}
	return http.ProxyFromEnvironment(req)
}

// variables is the environment that names the proxy. Programs differ in which of the names, and in which case, they read.
func variables(proxy *url.URL, bypass []string) map[string]string {
	address, direct := proxy.String(), strings.Join(append(append([]string(nil), local...), bypass...), ",")
	// Node's own fetch ignores the variables without this one.
	env := map[string]string{"NODE_USE_ENV_PROXY": "1"}
	for name, value := range map[string]string{"HTTP_PROXY": address, "HTTPS_PROXY": address, "ALL_PROXY": address, "NO_PROXY": direct} {
		env[name], env[strings.ToLower(name)] = value, value
	}
	return env
}

// Set makes proxy the one in use, except for the hosts in bypass; a nil proxy brings back the environment the process started with. It reports whether anything changed: programs that already run keep what they started with.
func Set(proxy *url.URL, bypass []string) bool {
	mu.Lock()
	defer mu.Unlock()
	if proxy == nil {
		if applied == "" {
			return false
		}
		for name, was := range inherited {
			if was == nil {
				_ = os.Unsetenv(name)
			} else {
				_ = os.Setenv(name, *was)
			}
		}
		current.Store(nil)
		inherited, applied = nil, ""
		return true
	}
	env := variables(proxy, bypass)
	key := env["HTTP_PROXY"] + "\n" + env["NO_PROXY"]
	if key == applied {
		return false
	}
	if applied == "" {
		inherited = make(map[string]*string, len(env))
		for name := range env {
			inherited[name] = nil
			if was, ok := os.LookupEnv(name); ok {
				inherited[name] = &was
			}
		}
	}
	for name, value := range env {
		_ = os.Setenv(name, value)
	}
	// httpproxy decides which hosts go direct. It knows fewer kinds of proxies than the transport, so it is asked with a stand-in.
	through := (&httpproxy.Config{HTTPProxy: "http://proxy", HTTPSProxy: "http://proxy", NoProxy: env["NO_PROXY"]}).ProxyFunc()
	address := *proxy
	pick := func(target *url.URL) (*url.URL, error) {
		if via, err := through(target); via == nil || err != nil {
			return nil, err
		}
		return &address, nil
	}
	current.Store(&pick)
	applied = key
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
	return true
}
