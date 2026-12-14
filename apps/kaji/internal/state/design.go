package state

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/apps/kaji/internal/design"
)

// DesignDraft survives pane changes, but never carries the selected file or brief into a different workspace.
type DesignDraft struct {
	briefs                                      map[string]string
	LastBrief                                   string
	Text, Kind, Style, Source, Element, Pending *core.Signal[string]
}

type designKey struct{ host, workspace string }

func (s *AppState) DesignDraft() *DesignDraft {
	key := designKey{s.ActiveHostID.Get(), s.SelectedWorkspaceID.Get()}
	if s.designs == nil {
		s.designs = make(map[designKey]*DesignDraft)
	}
	if s.designs[key] == nil {
		s.designs[key] = &DesignDraft{
			Text:    core.NewSignal(s.Scope, ""),
			Kind:    core.NewSignal(s.Scope, design.Web),
			Style:   core.NewSignal(s.Scope, ""),
			Source:  core.NewSignal(s.Scope, ""),
			Element: core.NewSignal(s.Scope, ""),
			Pending: core.NewSignal(s.Scope, ""),
		}
	}
	return s.designs[key]
}

// SendDesignPrompt bypasses the chat composer so its draft and attachments stay private.
func (s *AppState) SendDesignPrompt(prompt string) {
	s.dispatchPrompt(prompt, nil, false, sendForeground)
}

// ChangeSource keeps unfinished requests attached to the file they describe.
func (d *DesignDraft) ChangeSource(path string) {
	if d.briefs == nil {
		d.briefs = make(map[string]string)
	}
	from := d.Source.GetUntracked()
	if text := d.Text.GetUntracked(); text != "" {
		d.briefs[from] = text
	} else {
		delete(d.briefs, from)
	}
	d.Text.Set(d.briefs[path])
	d.Source.Set(path)
	d.Style.Set("")
	d.Element.Set("")
	d.Pending.Set("")
	d.LastBrief = ""
}
