//go:build !js

package projectcmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
)

// The daemon runs in a directory of its own, so it must not get a relative one.
func TestNewFolderParent(t *testing.T) {
	t.Chdir(t.TempDir())
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{".": here, "sub": filepath.Join(here, "sub"), here: here, "~": "~", "~/code": "~/code"} {
		if got, err := newFolderParent(in); err != nil || got != want {
			t.Errorf("newFolderParent(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	if got, err := newFolderParent(" "); err == nil {
		t.Errorf("an empty parent became %q", got)
	}
	cmdutil.FlagOn = "studio"
	defer func() { cmdutil.FlagOn = "" }()
	if got, err := newFolderParent("/srv/code"); err != nil || got != "/srv/code" {
		t.Errorf("on another host = %q, %v", got, err)
	}
	if got, err := newFolderParent("code"); err == nil {
		t.Errorf("a relative parent on another host became %q", got)
	}
}
