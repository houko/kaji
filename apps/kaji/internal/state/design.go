package state

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/design"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DesignDraft survives pane changes, but never carries the selected file or brief into a different workspace.
type DesignDraft struct {
	briefs                                      map[string]designInputs
	Last                                        design.Brief // what Pending was asked for
	Text, Kind, Style, Source, Element, Pending *core.Signal[string]
}

type designInputs struct {
	text, style, element string
	pending              string
	last                 design.Brief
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

// DesignStopped reports whether the turn that was to write target is over (tracked). A turn is found by its prompt, which names the file at its start, so it does not matter which session is selected or whether the pane was open.
func (s *AppState) DesignStopped(target string) bool {
	if target == "" {
		return false
	}
	for _, a := range s.Sessions.Get() {
		if strings.Contains(a.LastUserText, target) {
			return (a.Status == protocol.SessionStatusIdle || a.Status == protocol.SessionStatusError || a.Status == protocol.SessionStatusClosed) &&
				a.WaitingOn == nil && len(a.QueuedMessages) == 0 && len(a.PendingPermissions) == 0 && len(a.PendingQuestions) == 0
		}
	}
	return false
}

// ChangeSource keeps unfinished requests attached to the file they describe.
func (d *DesignDraft) ChangeSource(path string) {
	from := d.Source.GetUntracked()
	if from == path {
		return
	}
	if d.briefs == nil {
		d.briefs = make(map[string]designInputs)
	}
	current := designInputs{
		text: d.Text.GetUntracked(), style: d.Style.GetUntracked(), element: d.Element.GetUntracked(),
		pending: d.Pending.GetUntracked(), last: d.Last,
	}
	// Following a completed generation consumes the pending request. Returning to its source must not reopen the output.
	if current.pending == path {
		current.pending, current.last = "", design.Brief{}
	}
	if current != (designInputs{}) {
		d.briefs[from] = current
	} else {
		delete(d.briefs, from)
	}
	next := d.briefs[path]
	delete(d.briefs, path)
	d.Text.Set(next.text)
	d.Style.Set(next.style)
	d.Element.Set(next.element)
	d.Last = next.last
	d.Pending.Set(next.pending)
	d.Source.Set(path)
}
