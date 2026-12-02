//go:build webui

package main

import (
	"embed"
	"io/fs"
)

// webuiAssets is the NSGo web build copied into cmd/kaji/webui before building with -tags webui (see docker/Dockerfile).
//
//go:embed all:webui
var webuiAssets embed.FS

// embeddedWebUI returns the web build compiled into this binary.
func embeddedWebUI() (fs.FS, bool) {
	sub, err := fs.Sub(webuiAssets, "webui")
	if err != nil {
		return nil, false
	}
	return sub, true
}
