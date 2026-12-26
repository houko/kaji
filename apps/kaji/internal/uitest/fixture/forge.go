//go:build !js

package fixture

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeGlab answers the glab calls the forge layer makes with demo GitLab data, so the forge UI can be exercised without a real account.
const fakeGlab = `#!/bin/sh
case "$*" in
  "issue list"*) echo '[{"iid":4,"title":"Engine overheats on ascent","web_url":"https://gitlab.com/acme/rocket/-/issues/4","state":"opened","updated_at":"2026-11-03T00:00:00Z","author":{"username":"ada"}},{"iid":6,"title":"Telemetry drops packets","web_url":"https://gitlab.com/acme/rocket/-/issues/6","state":"opened","updated_at":"2026-11-01T00:00:00Z","author":{"username":"lin"}}]' ;;
  "mr list"*) echo '[{"iid":9,"title":"Cool the engine with regenerative channels","web_url":"https://gitlab.com/acme/rocket/-/merge_requests/9","state":"opened","source_branch":"cooling","target_branch":"main","updated_at":"2026-11-02T00:00:00Z","references":{"full":"acme/rocket!9"}}]' ;;
  "mr view 9"*) echo '{"iid":9,"title":"Cool the engine with regenerative channels","description":"Routes fuel through the nozzle walls.","web_url":"https://gitlab.com/acme/rocket/-/merge_requests/9","state":"opened","source_branch":"cooling","target_branch":"main","references":{"full":"acme/rocket!9"}}' ;;
  "issue view 4"*) echo '{"iid":4,"title":"Engine overheats on ascent","description":"Chamber temperature exceeds limits after 40 s.","web_url":"https://gitlab.com/acme/rocket/-/issues/4","state":"opened"}' ;;
  *) echo "unexpected glab call: $*" >&2; exit 1 ;;
esac
`

// UseDemoGitLabForge puts a fake glab on PATH and gives every repository created by `git init` an origin on a demo gitlab.com project, through a git template directory whose config git copies into the new repository.
func UseDemoGitLabForge(t *testing.T) {
	t.Helper()
	useDemoForge(t, "glab", fakeGlab, "https://gitlab.com/acme/rocket.git")
}

// useDemoForge puts script on PATH as the forge program name and origin into every new repository.
func useDemoForge(t *testing.T, name, script, origin string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	tpl := t.TempDir()
	if err := os.WriteFile(filepath.Join(tpl, "config"), []byte("[remote \"origin\"]\n\turl = "+origin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_TEMPLATE_DIR", tpl)
	// Keep screenshots free of the machine's per-user temp path: the demo workspace is created under TMPDIR.
	demoRoot, err := os.MkdirTemp("/tmp", "kaji-forge-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(demoRoot) })
	t.Setenv("TMPDIR", demoRoot)
}
