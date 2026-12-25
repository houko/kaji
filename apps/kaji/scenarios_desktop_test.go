//go:build !js && !ios && !android

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/gitops"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/hosts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/navigation"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/settings"
)

func TestDesktopPet(t *testing.T)      { settings.DesktopPet(t) }
func TestDesktopPetMoves(t *testing.T) { settings.DesktopPetMoves(t) }
func TestDesktopPetRests(t *testing.T) { settings.DesktopPetRests(t) }
func TestDesktopPetLooks(t *testing.T) { settings.DesktopPetLooks(t) }
func TestDesktopPetOpensRemoteAgent(t *testing.T) {
	navigation.DesktopPetOpensRemoteAgent(t)
}

func TestSSHHostUpgradeVisualAcceptance(t *testing.T) { hosts.SSHHostUpgradeVisualAcceptance(t) }

func TestKajiRepositoryViewVisualAcceptance(t *testing.T) { gitops.RepositoryViewVisualAcceptance(t) }

func TestKajiRepositoryViewHoldsBackBesideAgent(t *testing.T) {
	gitops.RepositoryViewHoldsBackBesideAgent(t)
}

func TestKajiRepositoryViewKeepsUpWithEdits(t *testing.T) { gitops.RepositoryViewKeepsUpWithEdits(t) }

func TestKajiRepositoryViewAsksBeforeWritingBesideAgent(t *testing.T) {
	gitops.RepositoryViewAsksBeforeWritingBesideAgent(t)
}

func TestKajiRepositoryViewFinishesWriteAfterItsTabCloses(t *testing.T) {
	gitops.RepositoryViewFinishesWriteAfterItsTabCloses(t)
}

func TestKajiRepositoryViewFinishesWriteAfterReconnect(t *testing.T) {
	gitops.RepositoryViewFinishesWriteAfterReconnect(t)
}
