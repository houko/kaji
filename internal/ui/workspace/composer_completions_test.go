package workspace

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/protocol"
)

func TestCompletions(t *testing.T) {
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
	var skills []protocol.AgentSkill
	for i := range 15 {
		skills = append(skills, protocol.AgentSkill{Name: fmt.Sprintf("main-skill-%02d", i)})
	}
	skills = append(skills, protocol.AgentSkill{Name: "pdf"})
	src := completionSources{
		Files: files,
		Agents: func(q string) []state.AgentRefCandidate {
			return []state.AgentRefCandidate{{Ref: "a1", Title: "Main audit " + q}}
		},
		Commands: commands,
		Prompts: func(q string) []protocol.SavedPrompt {
			return []protocol.SavedPrompt{{Name: "release-notes"}, {Name: "status-check"}}
		},
		Skills: skills,
	}
	kinds := func(cs []completion) map[completionKind]int {
		out := map[completionKind]int{}
		for _, c := range cs {
			out[c.Kind]++
		}
		return out
	}

	tests := []struct {
		name  string
		query string
		src   completionSources
		want  map[completionKind]int
	}{
		{name: "each kind up to its own cap, files never crowded out by 20 commands", query: "main", src: src, want: map[completionKind]int{completionFile: completionFiles, completionAgent: 1, completionCommand: completionCommands, completionPrompt: 2, completionSkill: completionSkills}},
		{name: "files match their path", query: "readme", src: completionSources{Files: files}, want: map[completionKind]int{completionFile: 1}},
		{name: "a command matches without its slash and is listed once", query: "rev", src: completionSources{Commands: commands}, want: map[completionKind]int{completionCommand: 1}},
		{name: "skills match their name", query: "pd", src: completionSources{Skills: skills}, want: map[completionKind]int{completionSkill: 1}},
		{name: "nothing to complete from", query: "", src: completionSources{}, want: map[completionKind]int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := completions(tt.query, tt.src)
			if k := kinds(got); !maps.Equal(k, tt.want) {
				t.Fatalf("completions(%q) kinds = %v, want %v", tt.query, k, tt.want)
			}
			// Files come first, then agents, commands, saved prompts and skills.
			if !slices.IsSortedFunc(got, func(a, b completion) int { return int(a.Kind) - int(b.Kind) }) {
				t.Fatalf("completions(%q) out of order: %v", tt.query, kinds(got))
			}
		})
	}
	if got := completions("main", src); len(got) < 8 || got[0].File.Name != "main_00.go" {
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
