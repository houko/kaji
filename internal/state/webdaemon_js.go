//go:build js

package state

import "syscall/js"

// sameOriginDaemonURL is the WebSocket endpoint of the daemon that served this page, when the page carries the daemon's same-origin hint (pkg/daemon/webui.SameOriginMeta); "" when a static host served it.
func sameOriginDaemonURL() string {
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		return ""
	}
	meta := doc.Call("querySelector", `meta[name="kaji-daemon"]`)
	if !meta.Truthy() || meta.Call("getAttribute", "content").String() != "same-origin" {
		return ""
	}
	loc := js.Global().Get("location")
	scheme := "ws://"
	if loc.Get("protocol").String() == "https:" {
		scheme = "wss://"
	}
	return scheme + loc.Get("host").String() + "/ws"
}
