//go:build !js && !ios && !android

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/hosts"
)

func TestSSHHostUpgradeVisualAcceptance(t *testing.T) { hosts.SSHHostUpgradeVisualAcceptance(t) }
