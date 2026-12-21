//go:build !js && !ios && !android

package state

import (
	"errors"
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func TestRemoteEditorArgs(t *testing.T) {
	ed := func(id string) ExternalEditor { return ExternalEditor{ID: id, Label: id, Command: id} }
	box := sshtunnel.Target{Host: "dev@build-box"}
	cases := []struct {
		editor string
		target sshtunnel.Target
		want   []string
	}{
		{"vscode", box, []string{"--remote", "ssh-remote+dev@build-box", "/srv/app"}},
		{"windsurf", sshtunnel.Target{Host: "build-box", SSHPort: 22}, []string{"--remote", "ssh-remote+build-box", "/srv/app"}},
		{"cursor", box, []string{"--new-window", "--remote", "ssh-remote+dev@build-box", "/srv/app"}},
		{"zed", box, []string{"ssh://dev@build-box/srv/app"}},
		{"zed", sshtunnel.Target{Host: "dev@build-box", SSHPort: 2222}, []string{"ssh://dev@build-box:2222/srv/app"}},
		{"zed", sshtunnel.Target{Host: "fe80::1"}, []string{"ssh://[fe80::1]/srv/app"}},
	}
	for _, c := range cases {
		got, err := RemoteEditorArgs(ed(c.editor), c.target, "/srv/app")
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Fatalf("%s %+v: got %q, %v; want %q", c.editor, c.target, got, err, c.want)
		}
	}
	if _, err := RemoteEditorArgs(ed("goland"), box, "/srv/app"); !errors.Is(err, ErrRemoteEditorUnsupported) {
		t.Fatalf("goland: %v", err)
	}
	if _, err := RemoteEditorArgs(ed("vscode"), sshtunnel.Target{Host: "box", SSHPort: 2222}, "/srv/app"); err == nil {
		t.Fatal("a custom port needs an ssh config alias for Remote-SSH")
	}
	if _, err := RemoteEditorArgs(ed("zed"), box, "relative/path"); err == nil {
		t.Fatal("relative remote paths must be rejected")
	}
}
