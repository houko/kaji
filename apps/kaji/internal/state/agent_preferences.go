package state

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A preference queue belongs to a single socket. Never replay one host's edits on the next host.
func (u *ChatUXState) resetPreferences() {
	u.preferenceClient = nil
	u.pending = nil
	u.confirmed = ComposerPreferences{}
	u.Preferences.Set(u.confirmed)
	u.app.ComposerProvider.Set("demo")
	u.app.ComposerModel.Set("")
	u.app.ComposerMode.Set("default")
	u.app.ComposerThinking.Set("medium")
	u.app.SelectedProfileID.Set("")
}

func (u *ChatUXState) connectPreferences(cl *client.Client) {
	u.preferenceClient = cl
	u.pending = nil
	u.confirmed = ComposerPreferences{}
	if !u.app.ServerInfo.GetUntracked().Access.Allows(protocol.PermDaemonRead) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		prefs, err := cl.AgentPreferences(ctx)
		u.app.Scope.Post(func() {
			if u.app.Client() != cl {
				return
			}
			if err != nil {
				u.app.NotifyError(err.Error())
				return
			}
			u.receivePreferences(cl, prefs)
		})
	}()
}

// Show local selections immediately. A restricted client may choose settings for its own task but cannot change the host defaults.
func (u *ChatUXState) changePreferences(change protocol.AgentPreferenceChange) {
	u.Preferences.Set(u.Preferences.GetUntracked().With(change))
	cl := u.preferenceClient
	if cl == nil || u.app.Client() != cl || !u.app.ServerInfo.GetUntracked().Access.Allows(protocol.PermDaemonManage) {
		return
	}
	u.pending = append(u.pending, change)
	if len(u.pending) == 1 {
		u.sendPreference(cl)
	}
}

func (u *ChatUXState) sendPreference(cl *client.Client) {
	change := u.pending[0]
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := cl.UpdateAgentPreferences(ctx, change)
		u.app.Scope.Post(func() {
			if u.app.Client() != cl || cl != u.preferenceClient {
				return
			}
			u.pending = u.pending[1:]
			if err != nil {
				u.app.NotifyError(err.Error())
				saved = u.confirmed
			}
			u.receivePreferences(cl, saved)
			if len(u.pending) > 0 {
				u.sendPreference(cl)
			}
		})
	}()
}

func (u *ChatUXState) receivePreferences(cl *client.Client, prefs ComposerPreferences) {
	if u.app.Client() != cl || u.preferenceClient != cl {
		return
	}
	if prefs.Revision >= u.confirmed.Revision {
		u.confirmed = prefs
	}
	shown := u.confirmed
	for _, change := range u.pending {
		shown = shown.With(change)
	}
	u.Preferences.Set(shown)
	s := u.app
	if s.SelectedAgentID.GetUntracked() == "" && s.ComposerDraft.GetUntracked() == "" && len(u.pending) == 0 {
		id := s.DefaultNewAgentProvider()
		if id != s.ComposerProvider.GetUntracked() {
			s.SelectedProfileID.Set("")
		}
		s.ComposerProvider.Set(id)
		s.ComposerModel.Set("")
		s.ComposerMode.Set("default")
		s.ComposerThinking.Set("medium")
		u.applyProviderPreference(id)
	}
}

// Reload only the inventory and settings after a provider edit on another device.
func (s *AppState) refreshProviderSettings(cl *client.Client) {
	s.providerPushes++
	since, refreshesSince := s.providerPushes, s.providerRefreshes
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cfg, err := cl.GetDaemonConfig(ctx)
		providers, listErr := cl.ListProviders(ctx)
		s.Scope.Post(func() {
			if s.Client() != cl || since != s.providerPushes {
				return
			}
			if err == nil {
				s.applyDaemonConfigRead(cfg)
			}
			if listErr == nil {
				s.setProviders(providers, refreshesSince)
			}
		})
	}()
}
