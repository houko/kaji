//go:build !js

package proxyenv

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
)

func TestSet(t *testing.T) {
	t.Setenv("https_proxy", "http://before:1")
	t.Setenv("NO_PROXY", "before.example")
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "ALL_PROXY", "NODE_USE_ENV_PROXY"} {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
	t.Cleanup(func() { Set(nil, nil) })

	var asked, signIn string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked, signIn = r.URL.String(), r.Header.Get("Proxy-Authorization")
	}))
	defer proxy.Close()
	direct := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer direct.Close()

	address, _ := url.Parse(proxy.URL)
	address.User = url.UserPassword("me", "let me/out")
	if !Set(address, []string{"direct.example", "10.0.0.0/8"}) || Set(address, []string{"direct.example", "10.0.0.0/8"}) {
		t.Fatal("only the first of two equal settings is a change")
	}
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY"} {
		if got := os.Getenv(name); got != address.String() {
			t.Errorf("%s = %q", name, got)
		}
	}
	if got := os.Getenv("NO_PROXY"); got != "localhost,127.0.0.1,::1,direct.example,10.0.0.0/8" {
		t.Errorf("NO_PROXY = %q", got)
	}
	resp, err := http.Get("http://elsewhere.example/path")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if asked != "http://elsewhere.example/path" || signIn == "" {
		t.Errorf("the proxy was asked for %q, signed in with %q", asked, signIn)
	}
	asked = ""
	if resp, err = http.Get(direct.URL); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if asked != "" {
		t.Errorf("this machine was reached through the proxy: %q", asked)
	}
	for target, want := range map[string]bool{"https://api.example": true, "https://direct.example": false, "http://10.1.2.3": false} {
		u, _ := url.Parse(target)
		via, err := ForRequest(&http.Request{URL: u})
		if err != nil || (via != nil) != want {
			t.Errorf("%s goes through %v, %v", target, via, err)
		}
	}

	if !Set(nil, nil) || Set(nil, nil) {
		t.Fatal("removing the proxy is one change")
	}
	if _, set := os.LookupEnv("HTTP_PROXY"); set || os.Getenv("https_proxy") != "http://before:1" || os.Getenv("NO_PROXY") != "before.example" {
		t.Errorf("the environment from before is not back: %q %q", os.Getenv("https_proxy"), os.Getenv("NO_PROXY"))
	}
}
