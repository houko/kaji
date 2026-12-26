//go:build (linux && !android) || windows

package toolcmd

import "github.com/nsgo-dev/nsgo-remote/host"

func privacyText() host.PrivacyText { return host.PrivacyText{} }
