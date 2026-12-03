package workspace

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/protocol"
)

func TestCompletionsByTrigger(t *testing.T) {
	var commands []protocol.SlashCommand
	for i := range 20 {
		commands = append(commands, protocol.SlashCommand{Name: fmt.Sprintf("/main-command-%02d", i)})
	}
	commands = append(commands, protocol.SlashCommand{Name: "review", Source: "builtin"}, protocol.SlashCommand{Name: "/review", Source: "provider"})
	var files []protocol.FileEntry
	for i := range 15 {
		name := fmt.Sprintf("main_%02d.go", i)
		files = append(files, protocol.FileEntry{Name: name, Path: "cmd/" + name})
	}
	files = append(files, protocol.FileEntry{Name: "README.md", Path: "README.md"})
	src := completionSources{
		Files: files,
		Agents: func(q string) []state.AgentRefCandidate {
			return []state.AgentRefCandidate{{Ref: "a1", Title: "Main audit " + q}}
		},
		Commands: commands,
		Prompts: func(q string) []protocol.SavedPrompt {
			return []protocol.SavedPrompt{{Name: "release-notes"}, {Name: "status-check"}}
		},
		Skills: []protocol.AgentSkill{{Name: "pdf"}, {Name: "main-skill"}},
		Forge: []protocol.ForgeItem{
			{Kind: protocol.ForgeItemIssue, Number: 12, Title: "Main crashes on start"},
			{Kind: protocol.ForgeItemChangeRequest, Number: 91, Title: "Fix the crash"},
		},
	}
	kinds := func(cs []completion) map[completionKind]int {
		out := map[completionKind]int{}
		for _, c := range cs {
			out[c.Kind]++
		}
		return out
	}

	tests := []struct {
		name    string
		trigger rune
		query   string
		src     completionSources
		want    map[completionKind]int
	}{
		{name: "@ offers files then agents, even with 20 matching commands", trigger: triggerMention, query: "main", src: src, want: map[completionKind]int{completionFile: completionFiles, completionAgent: 1}},
		{name: "@ matches file paths", trigger: triggerMention, query: "readme", src: completionSources{Files: files}, want: map[completionKind]int{completionFile: 1}},
		{name: "/ offers commands and saved prompts", trigger: triggerCommand, query: "", src: src, want: map[completionKind]int{completionCommand: completionCommands, completionPrompt: 2}},
		{name: "/ matches a command without its slash, listed once", trigger: triggerCommand, query: "rev", src: src, want: map[completionKind]int{completionCommand: 1, completionPrompt: 2}},
		{name: "$ offers skills only", trigger: triggerSkill, query: "", src: src, want: map[completionKind]int{completionSkill: 2}},
		{name: "$ filters skills", trigger: triggerSkill, query: "pd", src: src, want: map[completionKind]int{completionSkill: 1}},
		{name: "# offers issues and pull requests", trigger: triggerForge, query: "", src: src, want: map[completionKind]int{completionForgeItem: 2}},
		{name: "# matches a number's start", trigger: triggerForge, query: "9", src: src, want: map[completionKind]int{completionForgeItem: 1}},
		{name: "# matches a title", trigger: triggerForge, query: "crash", src: src, want: map[completionKind]int{completionForgeItem: 2}},
		{name: "# without a forge offers nothing", trigger: triggerForge, query: "", src: completionSources{Files: files, Commands: commands}, want: map[completionKind]int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := completions(tt.trigger, tt.query, tt.src)
			if k := kinds(got); !maps.Equal(k, tt.want) {
				t.Fatalf("completions(%q, %q) kinds = %v, want %v", tt.trigger, tt.query, k, tt.want)
			}
			// Each prefix's rows come in its order: files before agents, commands before prompts.
			if !slices.IsSortedFunc(got, func(a, b completion) int { return int(a.Kind) - int(b.Kind) }) {
				t.Fatalf("completions(%q, %q) out of order: %v", tt.trigger, tt.query, kinds(got))
			}
		})
	}
	if got := completions(triggerMention, "main", src); len(got) < 8 || got[0].File.Name != "main_00.go" {
		t.Fatalf("@main = %d rows starting %q, want at least 8 files first", len(got), got[0].File.Name)
	}
}

func TestSlashCommandText(t *testing.T) {
	for name, want := range map[string]string{"review": "/review", "/compact": "/compact"} {
		if got := slashCommandText(name); got != want {
			t.Errorf("slashCommandText(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestTrailingTrigger(t *testing.T) {
	tests := []struct {
		draft string
		want  draftTrigger
		ok    bool
	}{
		{draft: "/", want: draftTrigger{Trigger: '/', At: 0}, ok: true},
		{draft: "/rev", want: draftTrigger{Trigger: '/', Query: "rev", At: 0}, ok: true},
		{draft: "fix it then $pd", want: draftTrigger{Trigger: '$', Query: "pd", At: 12}, ok: true},
		{draft: "see\n#12", want: draftTrigger{Trigger: '#', Query: "12", At: 4}, ok: true},
		{draft: "/review the error handling", ok: false},
		{draft: "open /usr/bin", ok: false},
		{draft: "## Heading", ok: false},
		{draft: "##", ok: false},
		{draft: "a/b", ok: false},
		{draft: "@main", ok: false},
		{draft: "trailing ", ok: false},
		{draft: "", ok: false},
	}
	for _, tt := range tests {
		got, ok := trailingTrigger(tt.draft)
		if ok != tt.ok || ok && got != tt.want {
			t.Errorf("trailingTrigger(%q) = %+v, %v; want %+v, %v", tt.draft, got, ok, tt.want, tt.ok)
		}
	}
}

func TestForgeCompletionItems(t *testing.T) {
	github := &protocol.ForgeInfo{ID: "github"}
	items := []protocol.ForgeItem{
		{Kind: protocol.ForgeItemIssue, Forge: "github", Number: 12, Title: "Crash"},
		{Kind: protocol.ForgeItemChangeRequest, Forge: "github", Number: 14, Title: "Fix crash"},
	}
	drawer := []protocol.ForgeIssue{
		{Provider: "github", Number: 12, Title: "Crash"},
		{Provider: "github", Number: 14, Title: "Slow start"},
		{Provider: "jira", Identifier: "OPS-3", Title: "Rotate keys"},
		{Provider: "gitlab", Number: 7, Title: "Other forge"},
	}
	label := func(list []protocol.ForgeItem) string {
		var parts []string
		for _, it := range list {
			parts = append(parts, it.Kind+":"+strconv.Itoa(it.Number))
		}
		return strings.Join(parts, ",")
	}
	if got := forgeCompletionItems(nil, items, drawer); got != nil {
		t.Fatalf("without a forge = %v, want none", got)
	}
	// Issue 14 of the drawer is not change request 14; the drawer's issue 12 is the forge's.
	if got, want := label(forgeCompletionItems(github, items, drawer)), "issue:12,change_request:14,issue:14"; got != want {
		t.Fatalf("items = %s, want %s", got, want)
	}
}
