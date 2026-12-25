package state

import (
	"cmp"
	"errors"
	"net"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// HostTransportAnyTLS marks a host on a private network reached through an AnyTLS server. The app speaks the protocol itself, so no VPN or other app is involved.
const HostTransportAnyTLS = "anytls"

// AnyTLSHost is what the user enters to add a computer behind an AnyTLS server.
type AnyTLSHost struct {
	Name string
	// Server is the host:port of the AnyTLS server, or an anytls:// link, whose parts the fields below replace when they are set.
	Server, Password string
	// Daemon is the address of the computer on its own network. A pairing link in Credential can supply it.
	Daemon string
	// Fingerprint is the SHA-256 of the server's certificate, needed when no known authority signed it.
	Fingerprint string
	// Credential is the daemon's password or a pairing link made on the computer.
	Credential string
}

// useAnyTLS makes h reach its daemon through t's server.
func (h *HostEntry) useAnyTLS(t anytls.Target) error {
	t, err := t.Normalize()
	if err != nil {
		return err
	}
	if err := t.Check(); err != nil {
		return err
	}
	if !anytls.Supported {
		return errors.New("AnyTLS requires the native Kaji app")
	}
	h.Transport, h.TunnelPassword = HostTransportAnyTLS, t.Password
	t.Password = ""
	h.URL = t.URI()
	return nil
}

// dialURL is the URL the client dials: for an AnyTLS host the one with the password, which must not be shown or saved.
func (h HostEntry) dialURL() (string, error) {
	if h.Transport != HostTransportAnyTLS {
		return h.URL, nil
	}
	t, err := anytls.ParseURI(h.URL)
	if err != nil {
		return "", err
	}
	t.Password = h.TunnelPassword
	if err := t.Check(); err != nil {
		return "", err
	}
	return t.URI(), nil
}

// AddAnyTLSHost saves a computer behind an AnyTLS server and connects to it.
func (s *AppState) AddAnyTLSHost(in AnyTLSHost) error {
	host, err := in.entry()
	if err != nil {
		return err
	}
	s.saveAndConnectHost(host)
	return nil
}

func (in AnyTLSHost) entry() (HostEntry, error) {
	t := anytls.Target{Server: strings.TrimSpace(in.Server)}
	if anytls.IsURI(t.Server) {
		var err error
		if t, err = anytls.ParseURI(t.Server); err != nil {
			return HostEntry{}, err
		}
	}
	t.Password = cmp.Or(in.Password, t.Password)
	t.Daemon = cmp.Or(strings.TrimSpace(in.Daemon), t.Daemon)
	t.PinSHA256 = cmp.Or(strings.TrimSpace(in.Fingerprint), t.PinSHA256)
	host := HostEntry{ID: "host-" + uuid.NewString()[:8], Name: strings.TrimSpace(in.Name), Token: in.Credential, Color: "violet"}
	if offer, err := relay.DecodePairingURL(strings.TrimSpace(in.Credential)); err == nil {
		host.ID = cmp.Or(offer.ServerID, host.ID)
		host.Name = cmp.Or(host.Name, offer.Hostname)
		host.Token, host.PubKey = offer.AuthToken, offer.DaemonPublicKey
		t.Daemon = cmp.Or(t.Daemon, anytls.DaemonAddress(offer.DirectURL))
	}
	t, err := t.Normalize()
	if err != nil {
		return HostEntry{}, err
	}
	if err := host.useAnyTLS(t); err != nil {
		return HostEntry{}, err
	}
	if host.Name == "" {
		host.Name, _, _ = net.SplitHostPort(t.Daemon)
	}
	return host, nil
}

// Address is where h is, as shown to the user: for an AnyTLS host the computer and the server in front of it.
func (h HostEntry) Address() string {
	if h.Transport == HostTransportAnyTLS {
		if t, err := anytls.ParseURI(h.URL); err == nil {
			return t.Daemon + " · AnyTLS " + t.Server
		}
	}
	return h.URL
}

// anyTLSHelp says what brings an AnyTLS host back when the server refused the connection, or "".
func (s *AppState) anyTLSHelp(host HostEntry, cause error) string {
	if host.Transport != HostTransportAnyTLS {
		return ""
	}
	var cert *anytls.CertificateError
	switch {
	case errors.Is(cause, anytls.ErrRefused):
		return locales.ConnAnyTLSRefused(s.Scope)
	case errors.As(cause, &cert):
		return locales.ConnAnyTLSCertificate(s.Scope, cert.Fingerprint)
	}
	return ""
}
