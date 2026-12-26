package protocol

import (
	"errors"
	"net"
	"net/netip"
	"strconv"
)

// The control and status pages: read-only web pages of a daemon, which a phone on the LAN or the tailnet can open with a link that carries its own credential.

const (
	// ControlPath is the page of the control center, and ControlDataPath the ControlStatus it shows.
	ControlPath     = "/control"
	ControlDataPath = "/control.json"
	// ControlLinkFragment precedes the token in a link. A browser never sends the fragment, so the token stays out of logs.
	ControlLinkFragment = "#token="
)

const (
	// MsgControlPagesReq asks where the pages can be opened.
	MsgControlPagesReq  = "control.pages.request"
	MsgControlPagesResp = "control.pages.response"
	// MsgControlLinkCreateReq creates a credential that can read the pages and nothing else.
	MsgControlLinkCreateReq  = "control.link.create.request"
	MsgControlLinkCreateResp = "control.link.create.response"
)

// PrincipalKindWebLink marks a principal created for a link to the pages. Its credential opens no socket.
const PrincipalKindWebLink = "web_link"

const (
	// DefaultControlLinkDays is how long a link works unless its issuer picks another lifetime.
	DefaultControlLinkDays = 90
	// MaxControlLinkDays caps the lifetime of a link.
	MaxControlLinkDays = 365
)

// Networks an address of the pages belongs to.
const (
	PageNetworkLocal     = "local"     // this computer only
	PageNetworkTailscale = "tailscale" // encrypted by Tailscale
	PageNetworkLAN       = "lan"
	PageNetworkPublic    = "public" // reachable from the internet unless a firewall is in front
)

// ControlPageURL is one address of the control page; the status page is beside it at FleetPath.
type ControlPageURL struct {
	URL     string `json:"url"`
	Network string `json:"network"`
}

// ControlPages says where the pages can be opened.
type ControlPages struct {
	// Listen is control_center.listen, empty when the pages are only on the daemon's own port.
	Listen string `json:"listen,omitempty"`
	// Error says why Listen is not open.
	Error string `json:"error,omitempty"`
	// URLs lists the addresses other devices can use, Tailscale first; when there are none, the one for this computer.
	URLs []ControlPageURL `json:"urls"`
}

// Reachable says whether another device can open the pages.
func (p ControlPages) Reachable() bool {
	return len(p.URLs) > 0 && p.URLs[0].Network != PageNetworkLocal
}

// CreateControlLinkRequest creates a link.
type CreateControlLinkRequest struct {
	// Name is shown in the list of devices.
	Name          string `json:"name,omitempty"`
	ExpiresInDays int    `json:"expiresInDays,omitempty"`
}

// CreateControlLinkResponse carries the token, which is never shown again.
type CreateControlLinkResponse struct {
	Principal AccessPrincipal `json:"principal"`
	Token     string          `json:"token"`
	Pages     ControlPages    `json:"pages"`
}

// validateListen accepts an IP address or localhost with a port for the setting name. A host name could resolve to another address than the one that was meant.
func validateListen(name, addr string) error {
	if addr == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err == nil && host != "localhost" {
		_, err = netip.ParseAddr(host)
	}
	if n, perr := strconv.Atoi(port); err != nil || perr != nil || n < 1 || n > 65535 {
		return errors.New(name + " must be an IP address and a port, such as 0.0.0.0:6768")
	}
	return nil
}
