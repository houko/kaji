package state

import (
	"crypto/sha256"
	"fmt"
	"slices"

	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
)

// Bind the keychain entry to the endpoint as well as the host ID. Editing a saved address must not redirect a credential.
func (h HostEntry) credentialAccount() string {
	h.Token = ""
	return fmt.Sprintf("host-%x", sha256.Sum256([]byte(h.ID+"\x00"+hostKey(h))))
}

func (s *AppState) saveHostCredential(h *HostEntry) {
	h.HasCredential = false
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
	s.mu.Unlock()
	if host.HasCredential {
		if err := s.Scope.Secrets().Delete(host.credentialAccount()); err != nil {
			s.NotifyError(err.Error())
		}
	}
}

func (s *AppState) saveAndConnectHost(host HostEntry) {
	hosts := slices.Clone(s.Hosts.GetUntracked())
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

// adoptIssuedCredential replaces a host's one-time pairing invitation with the device credential the daemon issued for it, so reconnects and later launches authenticate as the paired device.
func (s *AppState) adoptIssuedCredential(hostID, credential string) {
	if credential == "" {
		return
	}
	s.mu.Lock()
	if s.issuedTokens == nil {
		s.issuedTokens = make(map[string]string)
	}
	s.issuedTokens[hostID] = credential
	s.mu.Unlock()
	s.Scope.Post(func() {
		hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
		for i := range hosts {
			if hosts[i].ID == hostID {
				hosts[i].Token = credential
				s.saveHostCredential(&hosts[i])
			}
		}
		s.Hosts.Set(hosts)
		s.persistRemoteHosts(hosts)
	})
}
