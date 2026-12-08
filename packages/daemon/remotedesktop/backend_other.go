//go:build !(darwin && !ios) && !windows && !(linux && !android)

package remotedesktop

// NewBackend returns a backend that reports remote desktop unsupported on this platform.
func NewBackend() Backend { return unsupported{reason: "this platform has no screen capture"} }
