//go:build darwin && !ios

package uicmd

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// bundleChannel tells whether an app bundle is a published release or a development build by asking its own kaji-cli. Builds that predate the channel are told apart by their signature: releases are signed with a Developer ID.
func bundleChannel(bundle string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, filepath.Join(bundle, "Contents", "MacOS", "kaji-cli"), "version", "--json").Output()
	if err == nil {
		if channel := versionChannel(out); channel != "" {
			return channel
		}
	}
	// codesign prints the details on stderr and fails for an unsigned bundle, which is a development build.
	details, _ := exec.CommandContext(ctx, "/usr/bin/codesign", "-dvv", bundle).CombinedOutput()
	return signatureChannel(string(details))
}

func versionChannel(out []byte) string {
	var v struct{ Channel string }
	if json.Unmarshal(out, &v) != nil {
		return ""
	}
	return v.Channel
}

func signatureChannel(details string) string {
	for line := range strings.Lines(details) {
		if strings.HasPrefix(line, "Authority=Developer ID Application:") {
			return server.ChannelRelease
		}
	}
	return server.ChannelDev
}
