//go:build !js && (!darwin || ios)

package iossim

import (
	"errors"
	"io"
)

// Serve reports that only a Mac has iOS simulators.
func Serve(io.Reader, io.Writer, string, string) error {
	return errors.New("only a Mac has iOS simulators")
}
