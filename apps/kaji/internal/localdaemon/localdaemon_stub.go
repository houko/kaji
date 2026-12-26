//go:build js || ios || android

package localdaemon

import (
	"errors"
	"time"
)

// Mode says how the app runs the local daemon.
type Mode string

const (
	ModeManaged  Mode = "managed"
	ModeExternal Mode = "external"
)

// LaunchOptions configures Launch.
type LaunchOptions struct {
	Home          string
	Listen        string
	PreferManaged bool
	OwnHome       bool
	ConnectOnly   bool
	AppVersion    string
	StartTimeout  time.Duration
}

func Launch(LaunchOptions) (*Handle, error) { return nil, errUnsupported }

type Handle struct{}

var errUnsupported = errors.New("local daemon is only available on desktop targets")

func StartManaged(homeDir, listenAddr string, timeout time.Duration) (*Handle, error) {
	return nil, errUnsupported
}

func ActiveCLI(home string) string                { return "" }
func ActiveVersion(home string) string            { return "" }
func BundledCLI() string                          { return "" }
func (h *Handle) Mode() Mode                      { return "" }
func (h *Handle) Home() string                    { return "" }
func (h *Handle) Foreign() bool                   { return false }
func (h *Handle) PID() int                        { return 0 }
func (h *Handle) WSURL() string                   { return "" }
func (h *Handle) Addr() string                    { return "" }
func (h *Handle) Refresh() error                  { return errUnsupported }
func (h *Handle) SetKeepRunning(bool)             {}
func (h *Handle) PreserveForUpdate()              {}
func (h *Handle) Close()                          {}
func (h *Handle) Stop() error                     { return nil }
func (h *Handle) PendingUpdate() *PendingUpdate   { return nil }
func (h *Handle) Replace() (ReplaceResult, error) { return ReplaceResult{}, errUnsupported }
func (h *Handle) ReplaceWith(string, string) (ReplaceResult, error) {
	return ReplaceResult{}, errUnsupported
}
func Supported() bool        { return false }
func ManagedSupported() bool { return false }

func Running(homeDir string) string                 { return "" }
func LocalCredential(homeDir, target string) string { return "" }
func HasOwnHome() bool                              { return false }
func PublishShown(h *Handle)                        {}
func Elsewhere(attached string) string              { return "" }
func ServiceElsewhere(home string) bool             { return false }
