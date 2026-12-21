package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CanManageSecrets reports whether this session may add, replace and delete secrets of the scope: daemon secrets need daemon.manage, project and workspace secrets workspace.manage.
func (s *AppState) CanManageSecrets(scope protocol.SecretScope) bool {
	perm := protocol.PermWorkspaceManage
	if scope == protocol.SecretScopeDaemon {
		perm = protocol.PermDaemonManage
	}
	return s.ServerInfo.Get().Access.Allows(perm)
}

// ListSecrets names the secrets of one scope and hands them to done on the UI thread.
func (s *AppState) ListSecrets(scope protocol.SecretScope, scopeID string, done func([]protocol.SecretInfo)) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		list, err := cl.ListSecrets(ctx, scope, scopeID)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			done(list)
		})
	}()
}

// SaveSecret adds a secret or replaces its value, warns when the value is short, refreshes the selected workspace's secret names and calls done on success.
func (s *AppState) SaveSecret(req protocol.SecretSetRequest, done func()) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		info, err := cl.SetSecret(ctx, req)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			if info.Short {
				s.Toasts.Show(ui.ToastContent{Title: locales.SecretsSaved(s.Scope, info.Name), Description: locales.SecretsShortWarning(s.Scope), Type: ui.ToastWarning})
			} else {
				s.NotifyInfo(locales.SecretsSaved(s.Scope, info.Name))
			}
			s.RefreshWorkspaceEnv(s.SelectedWorkspaceID.GetUntracked())
			done()
		})
	}()
}

// DeleteSecret removes a secret, refreshes the selected workspace's secret names and calls done on success.
func (s *AppState) DeleteSecret(scope protocol.SecretScope, scopeID, name string, done func()) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.DeleteSecret(ctx, scope, scopeID, name)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.RefreshWorkspaceEnv(s.SelectedWorkspaceID.GetUntracked())
			done()
		})
	}()
}
