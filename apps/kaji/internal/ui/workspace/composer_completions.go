package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// How many rows of each kind a composer list offers, each kind up to its own cap so that no kind crowds out another; sessions follow sessionRefSuggestions.
const (
	completionFiles = 12
	// completionCommands leaves room after the daemon's ten built-in commands for the provider's and plugins' own on a bare "/".
	completionCommands = 14
	completionPrompts  = 8
	completionSkills   = 12
	completionForge    = 12
	// completionSlashKaji caps each of the forge items and board cards "/" lists after the commands; "#" lists all the forge's items.
	completionSlashKaji = 5
)

// completionKind is what a composer completion row stands for, in the order a list shows them.
type completionKind uint8

const (
	completionFile completionKind = iota
	completionSession
	completionCommand
	completionPrompt
	completionSkill
	completionForgeItem
	completionBoardCard
)

// completion is one composer completion row; the field of its Kind holds it.
type completion struct {
	Kind    completionKind
	File    protocol.FileEntry
	Session state.SessionRefCandidate
	Command protocol.SlashCommand
	Prompt  protocol.SavedPrompt
	Skill   protocol.AgentSkill
	Forge   protocol.ForgeItem
	Card    protocol.BoardCard
}

// completionSources is what the composer completes from. Prompts and Sessions match the query themselves, as the state does for its other pickers.
type completionSources struct {
	Files    []protocol.FileEntry
	Sessions func(query string) []state.SessionRefCandidate
	Commands []protocol.SlashCommand
	Prompts  func(query string) []protocol.SavedPrompt
	Skills   []protocol.AgentSkill
	Forge    []protocol.ForgeItem
	Cards    []protocol.BoardCard
}

// Each trigger lists one family of rows: "@" files and sessions, "/" slash commands and saved prompts, then the forge's items to attach and the board cards to run, "$" skills, "#" the forge's issues and change requests.
const (
	triggerMention = "@"
	triggerSlash   = "/"
	triggerSkill   = "$"
	triggerForge   = "#"
)

// completionByteFreqRank ranks ASCII bytes by typical frequency in workspace paths (lower = rarer = better IndexByte anchor).
var completionByteFreqRank = [128]uint8{
	'e': 26, 't': 25, 'a': 24, 'o': 23, 'i': 22, 'n': 21, 's': 20, 'r': 19,
	'l': 18, 'd': 17, 'c': 16, 'u': 15, 'm': 14, 'p': 13, 'h': 12, 'g': 11,
	'b': 10, 'f': 9, 'y': 8, 'w': 7, 'k': 6, 'v': 5, 'x': 4, 'z': 3, 'j': 2, 'q': 1,
	'/': 27, '-': 18, '_': 18, '.': 15, '0': 14, '1': 13, '2': 12,
}

// foldQuery precomputes ASCII case-insensitive search metadata for an already-lowercased query so matching across thousands of workspace files avoids repeating per-query work.
type foldQuery struct {
	q                  string
	ascii              bool
	anchorOff          int
	anchorLo, anchorHi byte
}

func newFoldQuery(lowerQuery string) foldQuery {
	fq := foldQuery{q: lowerQuery}
	if lowerQuery == "" {
		fq.ascii = true
		return fq
	}
	if !isASCIIString(lowerQuery) {
		return fq
	}
	fq.ascii = true
	bestOff := 0
	bestRank := uint8(255)
	for i := 0; i < len(lowerQuery); i++ {
		r := completionByteFreqRank[lowerQuery[i]]
		if r < bestRank {
			bestRank = r
			bestOff = i
			if r == 0 {
				break
			}
		}
	}
	lo := lowerQuery[bestOff]
	hi := lo
	if lo >= 'a' && lo <= 'z' {
		hi = lo - ('a' - 'A')
	}
	fq.anchorOff = bestOff
	fq.anchorLo = lo
	fq.anchorHi = hi
	return fq
}

func (fq foldQuery) matches(s string) bool {
	n := len(fq.q)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	if !fq.ascii {
		return strings.Contains(strings.ToLower(s), fq.q)
	}
	off := fq.anchorOff
	aLo, aHi := fq.anchorLo, fq.anchorHi
	q := fq.q
	limit := len(s) - n
	for i := 0; i <= limit; {
		rem := s[i+off : limit+off+1]
		var idx int
		if aLo == aHi {
			idx = strings.IndexByte(rem, aLo)
		} else {
			iLo := strings.IndexByte(rem, aLo)
			switch {
			case iLo == 0:
				idx = 0
			case iLo > 0:
				if iHi := strings.IndexByte(rem[:iLo], aHi); iHi >= 0 {
					idx = iHi
				} else {
					idx = iLo
				}
			default:
				idx = strings.IndexByte(rem, aHi)
			}
		}
		if idx < 0 {
			return false
		}
		i += idx
		if n == 1 {
			return true
		}
		matched := true
		for j := 0; j < n; j++ {
			if j == off {
				continue
			}
			if asciiLowerByte(s[i+j]) != q[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
		i++
	}
	return false
}

// containsFold reports whether s contains lowerQuery (already lowercased) case-insensitively without allocating for ASCII queries.
func containsFold(s, lowerQuery string) bool {
	return newFoldQuery(lowerQuery).matches(s)
}

// completions lists the rows the trigger offers for the query typed after it.
func completions(trigger, query string, src completionSources) []completion {
	q := strings.ToLower(query)
	fq := newFoldQuery(q)
	var out []completion
	switch trigger {
	case triggerMention:
		n := 0
		for i := range src.Files {
			if n == completionFiles {
				break
			}
			f := &src.Files[i]
			if q == "" || fq.matches(f.Path) {
				out = append(out, completion{Kind: completionFile, File: *f})
				n++
			}
		}
		if src.Sessions != nil {
			for i, a := range src.Sessions(query) {
				if i == sessionRefSuggestions {
					break
				}
				out = append(out, completion{Kind: completionSession, Session: a})
			}
		}
	case triggerSlash:
		// A provider can list a command the daemon lists too; the first one stands.
		seen := map[string]bool{}
		for _, cmd := range src.Commands {
			if len(seen) == completionCommands {
				break
			}
			name := strings.TrimPrefix(cmd.Name, "/")
			if seen[name] || q != "" && !fq.matches(name) {
				continue
			}
			seen[name] = true
			out = append(out, completion{Kind: completionCommand, Command: cmd})
		}
		// A built-in saved prompt named like a listed command (the review prompt behind /review) would show a second row of the same name, so the command stands for it; the user's own prompts stay listed, as their row inserts the prompt where the command would run instead.
		if src.Prompts != nil {
			n := 0
			for _, sp := range src.Prompts(query) {
				if n == completionPrompts {
					break
				}
				if seen[sp.Name] && (sp.Scope == protocol.PromptScopeBuiltin || sp.ShadowsBuiltin()) {
					continue
				}
				out = append(out, completion{Kind: completionPrompt, Prompt: sp})
				n++
			}
		}
		// "/issue" and "/board" lead to the forge's items and the board cards, as words find their titles.
		n := 0
		for _, it := range src.Forge {
			if n == completionSlashKaji {
				break
			}
			if strings.HasPrefix("issue", q) || forgeItemMatchesFold(it, fq) {
				out = append(out, completion{Kind: completionForgeItem, Forge: it})
				n++
			}
		}
		n = 0
		for _, c := range src.Cards {
			if n == completionSlashKaji {
				break
			}
			if strings.HasPrefix("board", q) || fq.matches(c.Title) {
				out = append(out, completion{Kind: completionBoardCard, Card: c})
				n++
			}
		}
	case triggerSkill:
		for _, sk := range src.Skills {
			if len(out) == completionSkills {
				break
			}
			if q == "" || fq.matches(sk.Name) {
				out = append(out, completion{Kind: completionSkill, Skill: sk})
			}
		}
	case triggerForge:
		for _, it := range src.Forge {
			if len(out) == completionForge {
				break
			}
			if forgeItemMatchesFold(it, fq) {
				out = append(out, completion{Kind: completionForgeItem, Forge: it})
			}
		}
	}
	return out
}

func forgeItemMatchesFold(it protocol.ForgeItem, fq foldQuery) bool {
	return fq.q == "" || strings.HasPrefix(strconv.Itoa(it.Number), fq.q) || fq.matches(it.Title)
}

// forgeItemMatches reports whether a forge item answers lowercase query q: "12" finds issue or change request 12 and the items whose number starts with it, words find titles.
func forgeItemMatches(it protocol.ForgeItem, q string) bool {
	return q == "" || strings.HasPrefix(strconv.Itoa(it.Number), q) || containsFold(it.Title, q)
}

// slashCommandText is a command as the composer sends it: the daemon lists its own commands without the slash, providers with it.
func slashCommandText(name string) string { return "/" + strings.TrimPrefix(name, "/") }

// suggestion is the row a completion shows, and the text that replaces the trigger and the query when it is chosen; a forge row inserts nothing, as choosing it attaches the item, nor does a board card's, which puts the card's prompt in the draft (see composerTriggers).
func (c completion) suggestion(cx *core.Scope) chat.Suggestion {
	switch c.Kind {
	case completionFile:
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: c.File.Path, Label: c.File.Name, Detail: c.File.Path, Insert: "@" + c.File.Path + " "}, Icon: lucide.FileText}
	case completionSession:
		return sessionRefSuggestion(cx, c.Session)
	case completionCommand:
		name := slashCommandText(c.Command.Name)
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "cmd:" + name, Label: name, Detail: c.Command.Description, Insert: name + " "}, Icon: lucide.Terminal}
	case completionPrompt:
		// Saved prompts, picked by a token that marks where the prompt goes while the daemon renders it, or while its field form is open (see state.PromptsState).
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "prompt:" + c.Prompt.Name, Label: "/" + c.Prompt.Name, Detail: savedPromptDetail(cx, c.Prompt), Insert: state.PromptMention(c.Prompt.Name) + " "}, Icon: lucide.ScrollText}
	case completionSkill:
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "skill:" + c.Skill.Name, Label: "$" + c.Skill.Name, Detail: c.Skill.Description, Insert: "Use skill `" + c.Skill.Name + "`: "}, Icon: lucide.Sparkles}
	case completionForgeItem:
		icon := lucide.CircleDot
		if c.Forge.Kind == protocol.ForgeItemChangeRequest {
			icon = lucide.GitPullRequest
		}
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "forge:" + c.Forge.Kind + ":" + strconv.Itoa(c.Forge.Number), Label: state.ForgeItemLabel(c.Forge), Detail: c.Forge.State}, Icon: icon}
	case completionBoardCard:
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "board:" + c.Card.ID, Label: c.Card.Title, Detail: locales.ComposerBoards(cx)}, Icon: lucide.SquareKanban}
	}
	return chat.Suggestion{}
}

// composerTriggers is the composer's "@" list and its lists after "/", "$" and "#". "#" lists nothing without a forge for the workspace's checkout, and choosing one of its rows attaches the item to the prompt instead of inserting text; "/" lists those items too, and the To do cards of the workspace's project boards while a session is on screen, one of which runs in its chat.
func composerTriggers(cx *core.Scope, app *state.AppState) (func(query string) []chat.Suggestion, []chat.Trigger) {
	// shown is what each trigger last listed, so that an accepted row's index finds its item.
	shown := map[string][]completion{}
	rows := func(trigger string) func(query string) []chat.Suggestion {
		return func(query string) []chat.Suggestion {
			src := completionSources{
				Files:    app.WorkspaceFiles.GetUntracked(),
				Sessions: app.SessionRefCandidates,
				Commands: app.Commands.GetUntracked(),
				Prompts:  app.Prompts.Candidates,
				Skills:   app.Skills.GetUntracked(),
			}
			if (trigger == triggerForge || trigger == triggerSlash) && app.CurrentForge() != nil {
				src.Forge = app.ForgeComposer.Items.Get()
			}
			if trigger == triggerSlash && app.SelectedSessionID.Get() != "" {
				src.Cards = app.Boards.TodoCardsForComposer()
			}
			list := completions(trigger, query, src)
			shown[trigger] = list
			out := make([]chat.Suggestion, 0, len(list))
			for _, c := range list {
				out = append(out, c.suggestion(cx))
			}
			return out
		}
	}
	// accept attaches a forge item, or runs a board card once the composer has taken its query out of the draft that the card's prompt joins, and inserts any other row.
	accept := func(trigger string) func(row chat.Suggestion, i int) string {
		return func(row chat.Suggestion, i int) string {
			list := shown[trigger]
			if i >= len(list) {
				return row.Text()
			}
			switch c := list[i]; c.Kind {
			case completionForgeItem:
				app.AttachForgeItem(c.Forge)
				return ""
			case completionBoardCard:
				app.Scope.Post(func() { app.Boards.RunInChat(c.Card) })
				return ""
			}
			return row.Text()
		}
	}
	return rows(triggerMention), []chat.Trigger{
		{Text: triggerSlash, Label: locales.ComposerSuggestCommands(cx), Suggest: rows(triggerSlash), OnAccept: accept(triggerSlash)},
		{Text: triggerSkill, Label: locales.ComposerSuggestSkills(cx), Suggest: rows(triggerSkill)},
		{Text: triggerForge, Label: locales.ComposerSuggestForge(cx), Suggest: rows(triggerForge), OnAccept: accept(triggerForge)},
	}
}
