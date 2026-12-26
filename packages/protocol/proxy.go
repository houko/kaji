package protocol

import (
	"errors"
	"net/url"
	"slices"
	"strings"
)

// ProxyConfig is the proxy the daemon and everything it starts reach the internet through.
type ProxyConfig struct {
	// URL is scheme://[user@]host:port with http, https, socks5 or socks5h as scheme; empty leaves the environment the daemon was started with. A client may send it with a password, which the daemon keeps sealed apart from its config.
	URL string `json:"url" yaml:"url,omitempty"`
	// Bypass lists hosts, domains and networks reached directly, separated by commas. The host itself always is.
	Bypass string `json:"bypass" yaml:"bypass,omitempty"`
	// PasswordSet means the daemon keeps a password for URL.
	PasswordSet bool `json:"passwordSet,omitempty" yaml:"-"`
}

const (
	MsgProxyTestReq  = "proxy.test.request"
	MsgProxyTestResp = "proxy.test.response"
)

// ProxyTestResponse is what the daemon found when it asked a host it talks to anyway through its proxy.
type ProxyTestResponse struct {
	// Proxy is the ProxyConfig.URL that was tested.
	Proxy string `json:"proxy"`
	// Host is the one that was asked.
	Host string `json:"host"`
	// Milliseconds is how long its answer took, with signing in to the proxy.
	Milliseconds int64 `json:"milliseconds"`
	// ExitAddress is where the host saw the request come from and ExitCountry the two-letter code of its country. Both are empty when it does not tell.
	ExitAddress string `json:"exitAddress,omitempty"`
	ExitCountry string `json:"exitCountry,omitempty"`
	// Error says why the proxy does not work.
	Error string `json:"error,omitempty"`
}

var proxySchemes = []string{"http", "https", "socks5", "socks5h"}

// Parse reads the address, nil when there is none. Its error leaves the address out, which may hold a password.
func (c ProxyConfig) Parse() (*url.URL, error) {
	raw := strings.TrimSpace(c.URL)
	if raw == "" {
		return nil, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || !slices.Contains(proxySchemes, u.Scheme) {
		return nil, errors.New("the proxy must be an address such as http://127.0.0.1:7890 or socks5://proxy.example.com:1080")
	}
	u.Path = ""
	return u, nil
}

// Validate refuses an address the daemon cannot use.
func (c ProxyConfig) Validate() error {
	_, err := c.Parse()
	return err
}

// BypassList is Bypass as a list.
func (c ProxyConfig) BypassList() []string {
	return strings.FieldsFunc(c.Bypass, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' })
}

// WithoutPassword is u as it may be shown and written down.
func WithoutPassword(u *url.URL) *url.URL {
	if _, has := u.User.Password(); !has {
		return u
	}
	plain := *u
	plain.User = url.User(u.User.Username())
	if u.User.Username() == "" {
		plain.User = nil
	}
	return &plain
}

// URLWithoutPassword is raw as WithoutPassword has it. What does not parse as a URL is returned as it is.
func URLWithoutPassword(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	return WithoutPassword(u).String()
}
