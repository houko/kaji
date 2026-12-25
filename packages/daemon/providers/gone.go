//go:build !js

package providers

import (
	"errors"
	"io"
	"syscall"
)

// agentGone reports whether a request failed because the process it was for had exited: before it answered (EOF) or before the request was written (EPIPE).
func agentGone(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.EPIPE)
}
