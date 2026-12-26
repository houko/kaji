//go:build !js

package fixture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeProjectGh is a gh with one GitHub project. The file named for an item in $KAJI_DEMO_PROJECT holds its status and when it was set; an item without a file is not in the project.
const fakeProjectGh = `#!/bin/sh
dir=$KAJI_DEMO_PROJECT
case "$1 $2" in
"api graphql") in=$(cat) ;;
"auth token") echo "no oauth token found for github.com" >&2; exit 1 ;;
*) echo "[]"; exit ;;
esac
[ -e "$dir/unreachable" ] && { echo "error connecting to api.github.com" >&2; exit 1; }
item() {
	[ -e "$dir/$1" ] || return
	IFS='|' read -r status at < "$dir/$1"
	value=null
	[ -n "$status" ] && value="{\"name\":\"$status\",\"updatedAt\":\"$at\"}"
	printf '%s{"id":"%s","fieldValueByName":%s,"content":%s}' "$comma" "$1" "$value" "$2"
	comma=,
}
issue() {
	printf '{"__typename":"Issue","number":%s,"title":"%s","body":"%s","url":"https://github.com/acme/rocket/issues/%s","state":"OPEN","authorAssociation":"%s","author":{"login":"%s"}}' "$1" "$2" "$3" "$1" "$4" "$5"
}
case "$in" in
*projectsV2*) echo '{"data":{"repositoryOwner":{"projectsV2":{"nodes":[{"number":7,"title":"Rocket roadmap","url":"https://github.com/orgs/acme/projects/7"},{"number":9,"title":"Website","url":"https://github.com/orgs/acme/projects/9"}]}}}}' ;;
*addProjectV2DraftIssue*)
	echo '|' > "$dir/refuel"
	echo '{"data":{"addProjectV2DraftIssue":{"projectItem":{"id":"refuel"}}}}' ;;
*updateProjectV2ItemFieldValue*)
	for i in overheat paint stranger refuel; do case "$in" in *"\"item\":\"$i\""*) id=$i ;; esac; done
	case "$in" in *'"option":"o1"'*) s=Todo ;; *'"option":"o2"'*) s="In Progress" ;; *'"option":"o3"'*) s="In Review" ;; *) s=Done ;; esac
	echo "$s|$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$dir/$id"
	echo '{"data":{"updateProjectV2ItemFieldValue":{"projectV2Item":{"id":"i"}}}}' ;;
*)
	comma=
	printf '{"data":{"repositoryOwner":{"projectV2":{"id":"P","title":"Rocket roadmap","url":"https://github.com/orgs/acme/projects/7","field":{"id":"F","options":[{"id":"o1","name":"Todo"},{"id":"o2","name":"In Progress"},{"id":"o3","name":"In Review"},{"id":"o4","name":"Done"}]},"items":{"pageInfo":{"hasNextPage":false},"nodes":['
	item overheat "$(issue 4 'Engine overheats on ascent' 'Chamber temperature exceeds limits after 40 s.' MEMBER ada)"
	item stranger "$(issue 6 'Support my own rocket' 'It would be great.' NONE visitor)"
	item paint '{"__typename":"DraftIssue","title":"Paint the fins","body":"Orange, as in the sketch."}'
	item refuel '{"__typename":"DraftIssue","title":"Refuel the tank","body":""}'
	echo ']}}}}}' ;;
esac
`

// DemoGitHubProject is the project that UseDemoGitHubProject sets up. Its items are overheat (an issue by a member), stranger (one by somebody outside the repository) and paint (a draft); refuel is the draft that Kaji adds.
type DemoGitHubProject string

// UseDemoGitHubProject is UseDemoGitLabForge for a repository on github.com whose owner has a project.
func UseDemoGitHubProject(t *testing.T) DemoGitHubProject {
	t.Helper()
	p := DemoGitHubProject(t.TempDir())
	t.Setenv("KAJI_DEMO_PROJECT", string(p))
	useDemoForge(t, "gh", fakeProjectGh, "https://github.com/acme/rocket.git")
	for item, status := range map[string]string{"overheat": "Todo", "stranger": "Todo", "paint": "In Progress"} {
		p.SetStatus(t, item, status)
	}
	return p
}

// SetStatus moves an item as somebody on GitHub does.
func (p DemoGitHubProject) SetStatus(t *testing.T, item, status string) {
	t.Helper()
	// Written beside it first, as the fake may read it at any moment.
	tmp := filepath.Join(string(p), item+".new")
	if err := os.WriteFile(tmp, []byte(status+"|"+time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(string(p), item)); err != nil {
		t.Fatal(err)
	}
}

// SetReachable makes GitHub answer or not.
func (p DemoGitHubProject) SetReachable(t *testing.T, reachable bool) {
	t.Helper()
	file := filepath.Join(string(p), "unreachable")
	if reachable {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Status is where an item is, empty for one that has none or is not in the project.
func (p DemoGitHubProject) Status(item string) string {
	b, _ := os.ReadFile(filepath.Join(string(p), item))
	status, _, _ := strings.Cut(string(b), "|")
	return status
}
