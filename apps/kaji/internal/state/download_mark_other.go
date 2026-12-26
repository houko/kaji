//go:build !windows

package state

// markDownloaded does nothing: WebKit marks a download for Gatekeeper itself, and the other systems have no such mark.
func markDownloaded(string) {}
