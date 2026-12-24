//go:build !js && !ios && !android

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/gitops"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/hosts"
)

func TestSSHHostUpgradeVisualAcceptance(t *testing.T) { hosts.SSHHostUpgradeVisualAcceptance(t) }

func TestKajiRepositoryViewVisualAcceptance(t *testing.T) { gitops.RepositoryViewVisualAcceptance(t) }

func TestKajiRepositoryViewHoldsBackBesideAgent(t *testing.T) {
	gitops.RepositoryViewHoldsBackBesideAgent(t)
}
