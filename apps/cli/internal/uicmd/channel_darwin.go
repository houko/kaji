//go:build darwin && !ios

package uicmd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// bundleCLI is the kaji-cli in an app bundle.
func bundleCLI(bundle string) string {
	return filepath.Join(bundle, "Contents", "MacOS", "kaji-cli")
}

// bundleBuild reads the build of an app bundle from its own kaji-cli. Builds that predate the channel are told apart by their signature: releases are signed with a Developer ID.
func bundleBuild(bundle string) daemoncmd.Build {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bundleCLI(bundle), "version", "--json")
	cmd.Env = append(os.Environ(), daemoncmd.NoForwardEnv+"=1")
	out, err := cmd.Output()
	var b daemoncmd.Build
	if err == nil && json.Unmarshal(out, &b) == nil && b.Channel != "" {
		return b
	}
	// codesign prints the details on stderr and fails for an unsigned bundle, which is a development build.
	details, _ := exec.CommandContext(ctx, "/usr/bin/codesign", "-dvv", bundle).CombinedOutput()
	b.Channel = signatureChannel(string(details))
	return b
}

func signatureChannel(details string) string {
	for line := range strings.Lines(details) {
		if strings.HasPrefix(line, "Authority=Developer ID Application:") {
			return server.ChannelRelease
		}
	}
	return server.ChannelDev
}
