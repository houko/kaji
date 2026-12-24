//go:build !js && !ios && !android

package main

import (
	"testing"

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
