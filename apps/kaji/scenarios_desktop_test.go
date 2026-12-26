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
func TestDesktopPetOpensRemoteSession(t *testing.T) {
	navigation.DesktopPetOpensRemoteSession(t)
}

func TestKajiServiceDaemonFound(t *testing.T) { hosts.ServiceDaemonFound(t) }

func TestKajiDaemonHomeSwitch(t *testing.T) { hosts.DaemonHomeSwitch(t) }

func TestKajiDaemonComesUpLater(t *testing.T) { hosts.DaemonComesUpLater(t) }

func TestSSHHostUpgradeVisualAcceptance(t *testing.T) { hosts.SSHHostUpgradeVisualAcceptance(t) }

func TestKajiRepositoryViewVisualAcceptance(t *testing.T) { gitops.RepositoryViewVisualAcceptance(t) }

func TestKajiRepositoryViewHoldsBackBesideSession(t *testing.T) {
	gitops.RepositoryViewHoldsBackBesideSession(t)
}

func TestKajiRepositoryViewKeepsUpWithEdits(t *testing.T) { gitops.RepositoryViewKeepsUpWithEdits(t) }

func TestKajiRepositoryViewAsksBeforeWritingBesideSession(t *testing.T) {
	gitops.RepositoryViewAsksBeforeWritingBesideSession(t)
}

func TestKajiRepositoryViewFinishesWriteAfterItsTabCloses(t *testing.T) {
	gitops.RepositoryViewFinishesWriteAfterItsTabCloses(t)
}

func TestKajiRepositoryViewFinishesWriteAfterReconnect(t *testing.T) {
	gitops.RepositoryViewFinishesWriteAfterReconnect(t)
}
