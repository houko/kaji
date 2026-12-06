//go:build !js

package state

// sameOriginDaemonURL is empty outside the browser: native apps connect to a local or configured daemon.
func sameOriginDaemonURL() string { return "" }
