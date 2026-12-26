//go:build !js

package fixture

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeIssuesGh is a gh with the issues of a repository, one file of JSON for each in $KAJI_DEMO_ISSUES.
const fakeIssuesGh = `#!/bin/sh
case "$1 $2" in
"auth token") echo "no oauth token found for github.com" >&2; exit 1 ;;
esac
cd "$KAJI_DEMO_ISSUES" || exit 1
now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
case "$*" in
"api repos/acme/rocket/issues?"*)
	[ -e unreachable ] && { echo "error connecting to api.github.com" >&2; exit 1; }
	out=
	for f in *.json; do
		case "$*" in *state=open*) grep -q '"state":"open"' "$f" || continue ;; esac
		out="$out${out:+,}$(cat "$f")"
	done
	echo "[$out]" ;;
"api --method PATCH repos/acme/rocket/issues/"*)
	n=${4##*/}
	cat > /dev/null
	sed -e 's/"state":"open"/"state":"closed"/' "$n.json" > "$n.new" && mv "$n.new" "$n.json"
	cat "$n.json" ;;
"api --method POST repos/acme/rocket/issues "*)
	cat > /dev/null
	echo '{"number":9,"title":"Refuel the tank","body":"","html_url":"https://github.com/acme/rocket/issues/9","state":"open","updated_at":"'"$now"'","author_association":"OWNER"}' > 9.new && mv 9.new 9.json
	cat 9.json ;;
"api repos/acme/rocket/issues/"*) cat "${2##*/}.json" ;;
*) echo "[]" ;;
esac
`

// DemoGitHubIssues is the repository that UseDemoGitHubIssues sets up. Issue 4 is by a member and issue 6 by somebody outside; 9 is the one that Kaji opens.
type DemoGitHubIssues string

// UseDemoGitHubIssues is UseDemoGitLabForge for a repository on github.com with issues.
func UseDemoGitHubIssues(t *testing.T) DemoGitHubIssues {
	t.Helper()
	r := DemoGitHubIssues(t.TempDir())
	t.Setenv("KAJI_DEMO_ISSUES", string(r))
	useDemoForge(t, "gh", fakeIssuesGh, "https://github.com/acme/rocket.git")
	r.write(t, 4, "Engine overheats on ascent", "MEMBER", "open")
	r.write(t, 6, "Support my own rocket", "NONE", "open")
	return r
}

func (r DemoGitHubIssues) write(t *testing.T, number int, title, association, state string) {
	t.Helper()
	text := fmt.Sprintf(`{"number":%d,"title":%q,"body":"","html_url":"https://github.com/acme/rocket/issues/%d","state":%q,"updated_at":%q,"author_association":%q}`, number, title, number, state, time.Now().UTC().Format(time.RFC3339), association)
	// Written beside it first, as the fake may read it at any moment.
	file := filepath.Join(string(r), fmt.Sprintf("%d.json", number))
	if err := os.WriteFile(file+".tmp", []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file+".tmp", file); err != nil {
		t.Fatal(err)
	}
}

// Reopen opens the issue by a member again.
func (r DemoGitHubIssues) Reopen(t *testing.T) {
	t.Helper()
	r.write(t, 4, "Engine overheats on ascent", "MEMBER", "open")
}

// Closed reports whether an issue is closed.
func (r DemoGitHubIssues) Closed(number int) bool {
	b, _ := os.ReadFile(filepath.Join(string(r), fmt.Sprintf("%d.json", number)))
	return strings.Contains(string(b), `"state":"closed"`)
}

// Exists reports whether an issue was opened.
func (r DemoGitHubIssues) Exists(number int) bool {
	_, err := os.Stat(filepath.Join(string(r), fmt.Sprintf("%d.json", number)))
	return err == nil
}

// SetReachable makes GitHub answer or not.
func (r DemoGitHubIssues) SetReachable(t *testing.T, reachable bool) {
	t.Helper()
	DemoGitHubProject(r).SetReachable(t, reachable)
}
