//go:build js || ios || android

package state

import "errors"

// ExternalEditor describes a detected local IDE or file manager.
type ExternalEditor struct {
	ID      string
	Label   string
	Command string
	AppName string
}

func DetectExternalEditors() []ExternalEditor { return nil }

func OpenInExternalEditor(ed ExternalEditor, targetPath string) error {
	return errors.New("external editors unavailable on this platform")
}
