package state

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
)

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
			}
		}
		s.Hosts.Set(hosts)
		s.persistRemoteHosts(hosts)
	})
}
