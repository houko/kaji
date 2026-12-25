package state

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// Bind the keychain entry to the endpoint as well as the host ID. Editing a saved address must not redirect a credential.
func (h HostEntry) credentialAccount() string {
	h.Token = ""
	return fmt.Sprintf("host-%x", sha256.Sum256([]byte(h.ID+"\x00"+hostKey(h))))
}

// tunnelAccount is the keychain entry of the host's AnyTLS password, bound to the endpoint the same way.
func (h HostEntry) tunnelAccount() string { return h.credentialAccount() + "-tunnel" }

func (s *AppState) saveHostCredential(h *HostEntry) {
	h.HasCredential = false
	if h.TunnelPassword != "" {
		if err := s.Scope.Secrets().Set(h.tunnelAccount(), h.TunnelPassword); err != nil {
			s.NotifyError(err.Error())
			return
		}
	}
	if h.IsLocal || h.Token == "" {
		return
	}
	if err := s.Scope.Secrets().Set(h.credentialAccount(), h.Token); err != nil {
		s.NotifyError(err.Error())
		return
	}
	h.HasCredential = true
}

func (s *AppState) restoreHostCredential(h *HostEntry) {
	if h.Transport == HostTransportAnyTLS {
		password, _, err := s.Scope.Secrets().Get(h.tunnelAccount())
		if err != nil {
			s.NotifyError(err.Error())
			return
		}
		h.TunnelPassword = password
	}
	if !h.HasCredential {
		return
	}
	token, ok, err := s.Scope.Secrets().Get(h.credentialAccount())
	if err != nil {
		s.NotifyError(err.Error())
		return
	}
	if ok {
		h.Token = token
	}
}

func (s *AppState) forgetHostCredential(host HostEntry) {
	s.mu.Lock()
	delete(s.issuedTokens, host.ID)
	if s.repairing != nil && s.repairing.ID == host.ID {
		s.repairing = nil
	}
	s.mu.Unlock()
	s.deleteHostCredential(host)
}

func (s *AppState) deleteHostCredential(host HostEntry) {
	if host.Transport == HostTransportAnyTLS {
		if err := s.Scope.Secrets().Delete(host.tunnelAccount()); err != nil {
			s.NotifyError(err.Error())
		}
	}
	if host.HasCredential {
		if err := s.Scope.Secrets().Delete(host.credentialAccount()); err != nil {
			s.NotifyError(err.Error())
		}
	}
}

// saveAndConnectHost adds host and dials it. A computer that is paired already keeps its entry and credential until it has taken the new code (adoptIssuedCredential), which can be used up or expired.
func (s *AppState) saveAndConnectHost(host HostEntry) {
	s.dialed.Set(host)
	hosts := slices.Clone(s.Hosts.GetUntracked())
	if slices.ContainsFunc(hosts, func(h HostEntry) bool {
		return h.ID == host.ID && !h.IsLocal && h.canReconnect() && !strings.HasPrefix(h.Token, protocol.InvitationTokenPrefix)
	}) {
		s.mu.Lock()
		s.repairing = &host
		// The saved entry holds the credential too, and here it would go before the new code.
		delete(s.issuedTokens, host.ID)
		s.mu.Unlock()
		go s.ConnectHost(host)
		return
	}
	hosts = slices.DeleteFunc(hosts, func(previous HostEntry) bool {
		if previous.IsLocal || previous.ID != host.ID {
			return false
		}
		s.forgetHostCredential(previous)
		return true
	})
	s.saveHostCredential(&host)
	hosts = append(hosts, host)
	s.Hosts.Set(hosts)
	s.persistRemoteHosts(hosts)
	go s.ConnectHost(host)
}

// authTokenFor picks the hello token for a host: a device credential issued during this run, the stored token, or (for the local daemon) the 0600 local credential that daemon published in its home directory.
func (s *AppState) authTokenFor(host HostEntry, dialURL string) string {
	s.mu.Lock()
	issued := s.issuedTokens[host.ID]
	s.mu.Unlock()
	if issued != "" {
		return issued
	}
	if host.Token != "" {
		return host.Token
	}
	if host.IsLocal {
		return localdaemon.LocalCredential(s.opts.LocalHomeDir, dialURL)
	}
	return ""
}

// adoptIssuedCredential replaces a host's one-time pairing invitation with the device credential the daemon issued for it, so reconnects and later launches authenticate as the paired device. A host that was paired again takes the place of its former entry.
func (s *AppState) adoptIssuedCredential(host HostEntry, credential string) {
	s.mu.Lock()
	replaces := s.repairing != nil && *s.repairing == host
	if replaces {
		s.repairing = nil
	}
	if credential != "" {
		if s.issuedTokens == nil {
			s.issuedTokens = make(map[string]string)
		}
		s.issuedTokens[host.ID] = credential
		host.Token = credential
	}
	s.mu.Unlock()
	if credential == "" && !replaces {
		return
	}
	s.Scope.Post(func() {
		hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
		for i := range hosts {
			if hosts[i].ID != host.ID {
				continue
			}
			if replaces {
				if hosts[i].credentialAccount() != host.credentialAccount() {
					s.deleteHostCredential(hosts[i])
				}
				hosts[i] = host
			}
			hosts[i].Token = host.Token
			s.saveHostCredential(&hosts[i])
		}
		s.Hosts.Set(hosts)
		s.persistRemoteHosts(hosts)
	})
}

// helloRefused reports whether err says that the daemon answered and does not take the credential.
func helloRefused(err error) bool {
	text := strings.ToLower(err.Error())
	return slices.ContainsFunc([]string{"authentication", "password required", "device credential", "invitation"}, func(s string) bool { return strings.Contains(text, s) })
}

// dialNeedsUser reports whether dialing host again cannot help before the user does something: the computer does not take the credential, or ssh, whose words cause carries, cannot sign in or verify the host's key. The credential of this computer's own daemon is read again for each dial, so a refusal there can pass by itself.
func dialNeedsUser(host HostEntry, err, cause error) bool {
	var mismatch *protocol.ProtocolMismatchError
	if host.IsLocal || errors.As(err, &mismatch) {
		return false
	}
	if helloRefused(err) {
		return true
	}
	if host.Transport != HostTransportSSH {
		return false
	}
	code, _ := sshtunnel.ClassifySSHFailure(cause.Error())
	return code == sshtunnel.ErrAuthFailed || code == sshtunnel.ErrHostKeyChanged || code == sshtunnel.ErrHostKeyUnverified
}

// sshHelp says what brings an SSH host back when ssh itself failed for a reason the user can fix, or "".
func (s *AppState) sshHelp(host HostEntry, cause error) string {
	if host.Transport != HostTransportSSH {
		return ""
	}
	switch code, _ := sshtunnel.ClassifySSHFailure(cause.Error()); code {
	case sshtunnel.ErrAuthFailed:
		return locales.HostSetupErrAuth(s.Scope)
	case sshtunnel.ErrHostKeyChanged:
		return locales.HostSetupErrHostKey(s.Scope)
	case sshtunnel.ErrHostKeyUnverified:
		return locales.HostSetupErrHostKeyUnverified(s.Scope)
	}
	return ""
}

// abandonPairing gives up pairing host again after its computer refused the code of dial seq, and reports whether there was such a pairing.
func (s *AppState) abandonPairing(host HostEntry, seq uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.repairing == nil || *s.repairing != host || s.reconnectSeq != seq {
		return false
	}
	s.repairing = nil
	return true
}

func (s *AppState) savedHost(id string) (HostEntry, bool) {
	hosts := s.Hosts.GetUntracked()
	i := slices.IndexFunc(hosts, func(h HostEntry) bool { return h.ID == id })
	if i < 0 {
		return HostEntry{}, false
	}
	return hosts[i], true
}

// DialedHost is the computer dialed last, as it is dialed (tracked). It is not among Hosts when it is only linked to another computer, and differs from its entry there while it is paired again.
func (s *AppState) DialedHost() HostEntry { return s.dialed.Get() }

// Reconnect dials the current computer again.
func (s *AppState) Reconnect() { s.redial(0) }

// redial dials the current computer again; attempt is 0 when the user asks for it.
func (s *AppState) redial(attempt int) {
	id := s.ActiveHostID.GetUntracked()
	host, saved := s.savedHost(id)
	s.mu.Lock()
	repairing := s.repairing != nil && s.repairing.ID == id
	s.mu.Unlock()
	if !saved || repairing {
		host = s.dialed.GetUntracked()
	}
	if id != "" && host.ID == id {
		go s.connectHostAttempt(host, attempt)
	}
}
