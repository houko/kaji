//go:build !js

package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/yldm-ai/kaji/packages/daemon/proxyenv"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// proxySecret is the sealed address of the proxy with its password.
const proxySecret = "proxy.url"

// takeProxyPassword leaves cfg with the address as it may be written to config.yaml and shown, and returns the full one when it had a password.
func takeProxyPassword(cfg *protocol.ProxyConfig) (*url.URL, error) {
	cfg.PasswordSet = false
	u, err := cfg.Parse()
	if err != nil {
		return nil, err
	}
	if u == nil {
		cfg.URL = ""
		return nil, nil
	}
	cfg.URL = protocol.WithoutPassword(u).String()
	if _, has := u.User.Password(); !has {
		return nil, nil
	}
	return u, nil
}

// useProxy puts the configured proxy to use. given is its address with a password just entered, nil to go on with the one that is kept. A password found in config.yaml moves out of it.
func (d *Daemon) useProxy(given *url.URL) error {
	cfg := d.cfgMgr.Config().Proxy
	written, err := takeProxyPassword(&cfg)
	if err != nil {
		return err
	}
	if given == nil {
		given = written
	}
	if given != nil {
		if err := d.secrets.SetInternal(proxySecret, given.String()); err != nil {
			return fmt.Errorf("keep the password of the proxy: %w", err)
		}
	}
	if written != nil {
		if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.Proxy.URL = cfg.URL }); err != nil {
			return err
		}
	}
	proxy, err := d.keptProxy(cfg)
	if err != nil {
		return err
	}
	password := ""
	if proxy != nil {
		password, _ = proxy.User.Password()
	}
	d.secrets.Mask("PROXY_PASSWORD", password)
	if proxyenv.Set(proxy, cfg.BypassList()) && d.agentWorkers != nil {
		d.agentWorkers.Outdate()
	}
	return nil
}

// keptProxy is the configured proxy, with the password kept for exactly this address. One kept for another address is dropped.
func (d *Daemon) keptProxy(cfg protocol.ProxyConfig) (*url.URL, error) {
	u, err := cfg.Parse()
	if err != nil {
		return nil, err
	}
	raw, ok, err := d.secrets.GetInternal(proxySecret)
	if err != nil {
		return nil, fmt.Errorf("read the password of the proxy: %w", err)
	}
	if !ok {
		return u, nil
	}
	kept, err := protocol.ProxyConfig{URL: raw}.Parse()
	if err == nil && u != nil && protocol.WithoutPassword(kept).String() == u.String() {
		return kept, nil
	}
	return u, d.secrets.DeleteInternal(proxySecret)
}

// clientConfig is cfg as clients see it, without credentials.
func (d *Daemon) clientConfig(cfg protocol.DaemonConfig) protocol.DaemonConfig {
	cfg = publicDaemonConfig(cfg)
	if u, err := cfg.Proxy.Parse(); err == nil && u != nil {
		cfg.Proxy.URL = protocol.WithoutPassword(u).String()
		_, cfg.Proxy.PasswordSet, _ = d.secrets.GetInternal(proxySecret)
	}
	return cfg
}

// proxyHost names the proxy in the diagnostic report, which people post.
func proxyHost(cfg protocol.ProxyConfig) string {
	u, err := cfg.Parse()
	switch {
	case err != nil:
		return "not usable"
	case u == nil:
		return "as in the environment"
	}
	return u.Scheme + "://" + u.Host
}

// proxyTestPages are asked through the proxy by who uses the provider, which talks to that host anyway. Both hosts tell a client its own address, so nobody else has to be asked for it.
var proxyTestPages = map[string]string{
	"claude": "https://api.anthropic.com/cdn-cgi/trace",
	"codex":  "https://chatgpt.com/cdn-cgi/trace",
}

// testProxy asks a host through the configured proxy.
func (d *Daemon) testProxy(ctx context.Context) (protocol.ProxyTestResponse, error) {
	cfg := d.cfgMgr.Config().Proxy
	proxy, err := d.keptProxy(cfg)
	if err != nil {
		return protocol.ProxyTestResponse{}, err
	}
	if proxy == nil {
		return protocol.ProxyTestResponse{}, errors.New("no proxy is set")
	}
	page := ""
	for _, p := range d.providers.Snapshots(ctx) {
		if p.Enabled && p.Status == protocol.ProviderStatusReady {
			page = cmp.Or(page, proxyTestPages[p.Provider])
		}
	}
	page = cmp.Or(page, "https://api.github.com/")
	target, err := url.Parse(page)
	if err != nil {
		return protocol.ProxyTestResponse{}, err
	}
	res := protocol.ProxyTestResponse{Proxy: protocol.WithoutPassword(proxy).String(), Host: target.Host}
	took, exit, err := proxyenv.Test(ctx, proxy, page)
	if err != nil {
		res.Error = d.secretRedactor("").Redact(err.Error())
		return res, nil
	}
	res.Milliseconds, res.ExitAddress, res.ExitCountry = took.Milliseconds(), exit.Address, exit.Country
	return res, nil
}
