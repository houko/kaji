//go:build js || ios || android

package state

// DaemonServiceStatus describes the user service that can run the local daemon; only desktop builds have one.
type DaemonServiceStatus struct {
	Supported bool
	Installed bool
	Running   bool
	Manager   string
	Elsewhere bool
}

// RefreshDaemonService has no service to read on this platform.
func (s *AppState) RefreshDaemonService() {}

// SetDaemonService has no service to manage on this platform.
func (s *AppState) SetDaemonService(bool) {}
