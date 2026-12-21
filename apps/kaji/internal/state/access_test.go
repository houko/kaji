package state

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

func TestHostCredentialsOutsideDevicePreferences(t *testing.T) {
	var s *AppState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = &AppState{Scope: cx, Toasts: ui.NewToaster(cx), RemoteHostsPref: core.NewPersisted(cx, "kaji.remoteHosts", "", core.PersistOptions{})}
		return core.View{}
	}, nsgotest.Secrets(map[string]string{}))
	const credential = "private-device-credential"
	host := HostEntry{ID: "paired", URL: "wss://one.example/ws", Token: credential}
	s.saveHostCredential(&host)
	s.persistRemoteHosts([]HostEntry{host})
	raw := s.RemoteHostsPref.GetUntracked()
	if strings.Contains(raw, credential) {
		t.Fatal("plain credential in host metadata")
	}
	var saved []HostEntry
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || len(saved) != 1 || !saved[0].HasCredential {
		t.Fatalf("missing host metadata: %v", err)
	}
	redirected := saved[0]
	redirected.URL = "wss://two.example/ws"
	s.restoreHostCredential(&redirected)
	if redirected.Token != "" {
		t.Fatal("credential followed a different endpoint")
	}
	s.restoreHostCredential(&saved[0])
	if saved[0].Token != credential {
		t.Fatal("could not restore pairing")
	}
	s.forgetHostCredential(host)
	if _, ok, err := s.Scope.Secrets().Get(host.credentialAccount()); err != nil || ok {
		t.Fatal("forgotten host still has a credential")
	}
}
