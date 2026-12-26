package workspace

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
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
		Sessions: func(q string) []state.SessionRefCandidate {
			return []state.SessionRefCandidate{{Ref: "a1", Title: "Main audit " + q}}
		},
		Commands: commands,
		Prompts: func(q string) []protocol.SavedPrompt {
			return []protocol.SavedPrompt{{Name: "release-notes"}, {Name: "status-check"}}
		},
		Skills: skills,
	}
	var subagents []protocol.SubagentDefinition
	for i := range 10 {
		subagents = append(subagents, protocol.SubagentDefinition{Name: fmt.Sprintf("main-agent-%02d", i)})
	}
	kinds := func(cs []completion) map[completionKind]int {
		out := map[completionKind]int{}
		for _, c := range cs {
			out[c.Kind]++
		}
		return out
	}

	src.Forge = []protocol.ForgeItem{
		{Kind: protocol.ForgeItemIssue, Forge: "github", Number: 12, Title: "Main menu flickers"},
		{Kind: protocol.ForgeItemChangeRequest, Forge: "github", Number: 120, Title: "Cool the engine"},
		{Kind: protocol.ForgeItemIssue, Forge: "github", Number: 7, Title: "Crash on start"},
	}

	var manyForge []protocol.ForgeItem
	for i := range 9 {
		manyForge = append(manyForge, protocol.ForgeItem{Kind: protocol.ForgeItemIssue, Forge: "github", Number: 100 + i, Title: fmt.Sprintf("Issue %d", i)})
	}
	cards := []protocol.BoardCard{{ID: "c1", Title: "Fix login redirect"}, {ID: "c2", Title: "Write release notes"}}

	tests := []struct {
		name    string
		trigger string
		query   string
		src     completionSources
		want    map[completionKind]int
	}{
		{name: "@ lists files and sessions only, files never crowded out by 20 commands", trigger: triggerMention, query: "main", src: src, want: map[completionKind]int{completionFile: completionFiles, completionSession: 1}},
		{name: "@ files match their path", trigger: triggerMention, query: "readme", src: completionSources{Files: files}, want: map[completionKind]int{completionFile: 1}},
		{name: "@ lists the provider's subagents between files and sessions, up to their cap", trigger: triggerMention, query: "main", src: completionSources{Files: files[:2], Subagents: subagents, Sessions: src.Sessions}, want: map[completionKind]int{completionFile: 2, completionSubagent: completionAgents, completionSession: 1}},
		{name: "/ lists commands, saved prompts and the forge items its words find", trigger: triggerSlash, query: "main", src: src, want: map[completionKind]int{completionCommand: completionCommands, completionPrompt: 2, completionForgeItem: 1}},
		{name: "/issue leads to the forge's items, up to their cap", trigger: triggerSlash, query: "iss", src: completionSources{Forge: manyForge}, want: map[completionKind]int{completionForgeItem: completionSlashKaji}},
		{name: "/board leads to the board cards", trigger: triggerSlash, query: "board", src: completionSources{Forge: src.Forge, Cards: cards}, want: map[completionKind]int{completionBoardCard: 2}},
		{name: "/ words find board cards by title", trigger: triggerSlash, query: "login", src: completionSources{Cards: cards}, want: map[completionKind]int{completionBoardCard: 1}},
		{name: "/ lists commands, prompts, forge items and cards in that order", trigger: triggerSlash, query: "", src: completionSources{Commands: commands[:2], Prompts: src.Prompts, Forge: src.Forge, Cards: cards}, want: map[completionKind]int{completionCommand: 2, completionPrompt: 2, completionForgeItem: 3, completionBoardCard: 2}},
		{name: "/ a command matches without its slash and is listed once", trigger: triggerSlash, query: "rev", src: completionSources{Commands: commands}, want: map[completionKind]int{completionCommand: 1}},
		{name: "/ a built-in saved prompt named like a listed command is not listed again", trigger: triggerSlash, query: "rev", src: completionSources{Commands: commands, Prompts: func(string) []protocol.SavedPrompt {
			return []protocol.SavedPrompt{{Name: "review", Scope: protocol.PromptScopeBuiltin}, {Name: "review-tests"}}
		}}, want: map[completionKind]int{completionCommand: 1, completionPrompt: 1}},
		{name: "/ an edited copy of a built-in prompt named like a listed command is not listed again", trigger: triggerSlash, query: "rev", src: completionSources{Commands: commands, Prompts: func(string) []protocol.SavedPrompt {
			return []protocol.SavedPrompt{{Name: "review", Scope: protocol.PromptScopeDaemon, Shadows: []protocol.PromptScope{protocol.PromptScopeBuiltin}}}
		}}, want: map[completionKind]int{completionCommand: 1}},
		{name: "/ the user's own saved prompt named like a listed command stays listed", trigger: triggerSlash, query: "rev", src: completionSources{Commands: commands, Prompts: func(string) []protocol.SavedPrompt {
			return []protocol.SavedPrompt{{Name: "review", Scope: protocol.PromptScopeDaemon}}
		}}, want: map[completionKind]int{completionCommand: 1, completionPrompt: 1}},
		{name: "$ lists skills only, up to their cap", trigger: triggerSkill, query: "main", src: src, want: map[completionKind]int{completionSkill: completionSkills}},
		{name: "$ skills match their name", trigger: triggerSkill, query: "pd", src: src, want: map[completionKind]int{completionSkill: 1}},
		{name: "# a number finds the items it starts", trigger: triggerForge, query: "12", src: src, want: map[completionKind]int{completionForgeItem: 2}},
		{name: "# words find titles", trigger: triggerForge, query: "crash", src: src, want: map[completionKind]int{completionForgeItem: 1}},
		{name: "# lists nothing without forge items", trigger: triggerForge, query: "", src: completionSources{Files: files}, want: map[completionKind]int{}},
		{name: "nothing to complete from", trigger: triggerMention, query: "", src: completionSources{}, want: map[completionKind]int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := completions(tt.trigger, tt.query, tt.src)
			if k := kinds(got); !maps.Equal(k, tt.want) {
				t.Fatalf("completions(%q, %q) kinds = %v, want %v", tt.trigger, tt.query, k, tt.want)
			}
			// Each list keeps its kinds in order: files before sessions, commands before saved prompts.
			if !slices.IsSortedFunc(got, func(a, b completion) int { return int(a.Kind) - int(b.Kind) }) {
				t.Fatalf("completions(%q, %q) out of order: %v", tt.trigger, tt.query, kinds(got))
			}
		})
	}
	if got := completions(triggerMention, "main", src); len(got) < 8 || got[0].File.Name != "main_00.go" {
		t.Fatalf("@main = %d rows, want at least 8 files first", len(got))
	}
}

func TestCompletionsPutTheBestMatchFirst(t *testing.T) {
	file := func(path string) protocol.FileEntry { return protocol.FileEntry{Name: filepath.Base(path), Path: path} }
	src := completionSources{
		Files:    []protocol.FileEntry{file("chat/view.go"), file("ui/snapchat.go"), file("ui/phoneChat.go"), file("ui/chat_reply.go"), file("ui/chat.go"), file("ui/group-chat.go"), file("docs/other.md")},
		Commands: []protocol.SlashCommand{{Name: "autoreview"}, {Name: "code-review"}, {Name: "reviewers"}, {Name: "/review"}},
		Skills:   []protocol.AgentSkill{{Name: "make-pdf"}, {Name: "pdf-forms"}, {Name: "pdf"}},
		Forge:    []protocol.ForgeItem{{Number: 1200, Title: "One"}, {Number: 7, Title: "Take 12 of them"}, {Number: 12, Title: "Two"}},
	}
	for _, tt := range []struct {
		trigger, query string
		want           []string
	}{
		{triggerMention, "chat", []string{"ui/chat.go", "ui/chat_reply.go", "ui/phoneChat.go", "ui/group-chat.go", "ui/snapchat.go", "chat/view.go"}},
		{triggerMention, "ui/ch", []string{"ui/chat_reply.go", "ui/chat.go"}},
		{triggerSlash, "Review", []string{"/review", "reviewers", "code-review", "autoreview"}},
		{triggerSkill, "pdf", []string{"pdf", "pdf-forms", "make-pdf"}},
		{triggerForge, "12", []string{"12", "1200", "7"}},
		{triggerSkill, "", []string{"make-pdf", "pdf-forms", "pdf"}},
	} {
		var got []string
		for _, c := range completions(tt.trigger, tt.query, src) {
			switch c.Kind {
			case completionFile:
				got = append(got, c.File.Path)
			case completionCommand:
				got = append(got, c.Command.Name)
			case completionSkill:
				got = append(got, c.Skill.Name)
			case completionForgeItem:
				got = append(got, strconv.Itoa(c.Forge.Number))
			}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s%s lists %q, want %q", tt.trigger, tt.query, got, tt.want)
		}
	}

	// A good match far down a long list is not lost behind the many before it.
	var many []protocol.FileEntry
	for i := range 500 {
		many = append(many, file(fmt.Sprintf("main/part_%03d.go", i)))
	}
	got := completions(triggerMention, "main", completionSources{Files: append(many, file("cmd/main.go"))})
	if len(got) != completionFiles || got[0].File.Path != "cmd/main.go" {
		t.Errorf("%d rows begin with %q", len(got), got[0].File.Path)
	}
}

func TestSlashCommandText(t *testing.T) {
	for name, want := range map[string]string{"review": "/review", "/compact": "/compact"} {
		if got := slashCommandText(name); got != want {
			t.Errorf("slashCommandText(%q) = %q, want %q", name, got, want)
		}
	}
}
