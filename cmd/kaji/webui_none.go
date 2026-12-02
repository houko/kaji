//go:build !webui

package main

import "io/fs"

// embeddedWebUI reports that this binary was built without -tags webui and carries no web build.
func embeddedWebUI() (fs.FS, bool) { return nil, false }
