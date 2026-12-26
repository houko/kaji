//go:build js || ios || android

package state

import (
	"errors"

	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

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

// ErrRemoteEditorUnsupported is returned for editors that cannot open a folder on an SSH host.
var ErrRemoteEditorUnsupported = errors.New("this editor cannot open folders on SSH hosts")

func (ed ExternalEditor) SupportsRemoteSSH() bool { return false }

func (ed ExternalEditor) OpensFiles(remote bool) bool { return false }

func OpenFileInExternalEditor(ed ExternalEditor, file string, line, column int) error {
	return errors.New("external editors unavailable on this platform")
}

func OpenRemoteFileInExternalEditor(ed ExternalEditor, t sshtunnel.Target, file string, line, column int) error {
	return ErrRemoteEditorUnsupported
}

func OpenRemoteInExternalEditor(ed ExternalEditor, t sshtunnel.Target, remotePath string) error {
	return ErrRemoteEditorUnsupported
}
