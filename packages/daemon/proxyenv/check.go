//go:build !js

package proxyenv

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// testTimeout is how long a proxy has to bring an answer.
const testTimeout = 15 * time.Second

// Exit is where requests through a proxy leave to the internet, as far as the host asked tells.
type Exit struct {
	Address string
	// Country is the two-letter code of the country the address counts as.
	Country string
}

// Test asks target through proxy, whichever hosts are reached directly otherwise, and returns how long the answer took. Any answer of the target will do. Its error does not name the proxy with its password.
func Test(ctx context.Context, proxy *url.URL, target string) (time.Duration, Exit, error) {
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, Exit{}, err
	}
	transport := &http.Transport{}
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = t.Clone()
	}
	// A connection of its own, so the time includes signing in to the proxy.
	transport.Proxy, transport.DisableKeepAlives = http.ProxyURL(proxy), true
	start := time.Now()
	resp, err := transport.RoundTrip(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = errors.New("no answer within " + testTimeout.String())
		}
		return 0, Exit{}, err
	}
	took := time.Since(start)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return took, Exit{}, nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return took, exitFrom(string(body)), nil
}

// exitFrom reads the name=value lines with which hosts behind Cloudflare tell a client about its connection.
func exitFrom(trace string) Exit {
	var exit Exit
	for line := range strings.Lines(trace) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch name {
		case "ip":
			if addr, err := netip.ParseAddr(value); err == nil {
				exit.Address = addr.String()
			}
		case "loc":
			// XX stands for an unknown country.
			if len(value) == 2 && value != "XX" {
				exit.Country = value
			}
		}
	}
	if exit.Address == "" {
		return Exit{}
	}
	return exit
}
