//go:build js || ios || android

package localdaemon

import "errors"

type Handle struct{}

func Start(homeDir, listenAddr string) (*Handle, error) {
	return nil, errors.New("embedded local daemon is only available on desktop targets")
}

func (h *Handle) WSURL() string { return "" }
func (h *Handle) Addr() string  { return "" }
func (h *Handle) Close()        {}
func Supported() bool           { return false }

func Running(homeDir string) string                 { return "" }
func LocalCredential(homeDir, target string) string { return "" }
