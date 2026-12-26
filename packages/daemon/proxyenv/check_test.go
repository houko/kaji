//go:build !js

package proxyenv

import (
	"context"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The test goes through the proxy to a host that is reached directly otherwise, and says where it left.
func TestTest(t *testing.T) {
	t.Cleanup(func() { Set(nil, nil) })
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/trace" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "h=example.com\nip=203.0.113.5\nloc=JP\ntls=TLSv1.3\n")
	}))
	defer site.Close()
	transport := http.DefaultTransport.(*http.Transport)
	was := transport.TLSClientConfig
	trusted := site.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	trusted.RootCAs = x509.NewCertPool()
	trusted.RootCAs.AddCert(site.Certificate())
	transport.TLSClientConfig = trusted
	defer func() { transport.TLSClientConfig = was }()

	const password = "let me/out"
	var asked string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		signIn := &http.Request{Header: http.Header{"Authorization": r.Header.Values("Proxy-Authorization")}}
		if _, given, _ := signIn.BasicAuth(); given != password {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		asked = r.Method + " " + r.Host
		to, err := net.Dial("tcp", site.Listener.Addr().String())
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer to.Close()
		from, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer from.Close()
		_, _ = io.WriteString(from, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(to, from) }()
		_, _ = io.Copy(from, to)
	}))
	defer proxy.Close()

	address, _ := url.Parse(proxy.URL)
	address.User = url.UserPassword("me", password)
	Set(address, []string{"example.com"})
	took, exit, err := Test(context.Background(), address, "https://example.com/trace")
	if err != nil || took <= 0 || exit != (Exit{"203.0.113.5", "JP"}) || asked != "CONNECT example.com:443" {
		t.Fatalf("took %v, left at %+v, asked for %q: %v", took, exit, asked, err)
	}
	// A host that says nothing about the connection still shows that the proxy works.
	if _, exit, err := Test(context.Background(), address, "https://example.com/"); err != nil || exit != (Exit{}) {
		t.Errorf("another answer: %+v, %v", exit, err)
	}

	address.User = url.UserPassword("me", "wrong-one")
	if _, _, err := Test(context.Background(), address, "https://example.com/trace"); err == nil || strings.Contains(err.Error(), "wrong-one") {
		t.Errorf("a wrong password: %v", err)
	}
	proxy.Close()
	if _, _, err := Test(context.Background(), address, "https://example.com/trace"); err == nil || strings.Contains(err.Error(), "wrong-one") {
		t.Errorf("no proxy there: %v", err)
	}
}

func TestExitFrom(t *testing.T) {
	for trace, want := range map[string]Exit{
		"ip=2001:db8::1\r\nloc=XX\r\n": {Address: "2001:db8::1"},
		"ip=<b>no</b>\nloc=JP":         {},
		"<html>sign in</html>":         {},
	} {
		if got := exitFrom(trace); got != want {
			t.Errorf("%q: %+v", trace, got)
		}
	}
}
