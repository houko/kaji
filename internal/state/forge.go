package state

import (
	"context"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/pkg/protocol"
)

// forgeAutoAttachDebounce matches Paseo's AUTO_ATTACH_DEBOUNCE_MS (packages/app/src/composer/forge-auto-attach.ts).
const forgeAutoAttachDebounce = 300 * time.Millisecond

// ForgeComposerState backs the composer's forge picker and the auto-attachment of pasted issue / change request URLs. Fields without signals are only touched on the UI thread.
type ForgeComposerState struct {
	Items   *core.Signal[[]protocol.ForgeItem]
	Loading *core.Signal[bool]

	cwd      string
	itemsCwd string
	removed  map[string]bool // refs the user detached; not re-attached while their URL stays in the draft
	inflight map[string]bool
	timer    *time.Timer
}

func newForgeComposerState(cx *core.Scope) *ForgeComposerState {
	return &ForgeComposerState{
		Items:    core.NewSignalFunc(cx, []protocol.ForgeItem(nil), nil),
		Loading:  core.NewSignal(cx, false),
		removed:  map[string]bool{},
		inflight: map[string]bool{},
	}
}

func forgeRefKey(kind string, number int) string {
	return kind + ":" + strconv.Itoa(number)
}

func forgeAttachmentRefKey(a protocol.AgentAttachment) string {
	kind := protocol.ForgeItemIssue
	if a.Type == protocol.AttachmentForgeChangeRequest {
		kind = protocol.ForgeItemChangeRequest
	}
	return forgeRefKey(kind, a.Number)
}

// AttachmentKey identifies a pending attachment: forge items by kind and number, files by path.
func AttachmentKey(a protocol.AgentAttachment) string {
	if protocol.IsForgeAttachment(a) {
		return "forge:" + forgeAttachmentRefKey(a)
	}
	return a.Path
}

// ForgeAttachmentLabel is the chip text for a forge attachment, e.g. "!9 Cool the engine".
func ForgeAttachmentLabel(a protocol.AgentAttachment) string {
	def := protocol.LookupForgeDefinition(a.Forge)
	prefix := def.IssuePrefix
	if a.Type == protocol.AttachmentForgeChangeRequest {
		prefix = def.ChangeRequestPrefix
	}
	return prefix + strconv.Itoa(a.Number) + " " + a.Name
}

// ForgeItemLabel is the picker row text for a forge item, e.g. "!9 Cool the engine".
func ForgeItemLabel(it protocol.ForgeItem) string {
	return ForgeAttachmentLabel(it.Attachment())
}

// CurrentForge returns the forge of the selected workspace's checkout, or nil.
func (s *AppState) CurrentForge() *protocol.ForgeInfo {
	if st := s.CheckoutStatus.Get(); st != nil {
		return st.Forge
	}
	return nil
}

// AttachForgeItem adds an issue or change request to the pending prompt attachments, once.
func (s *AppState) AttachForgeItem(it protocol.ForgeItem) {
	att := it.Attachment()
	key := AttachmentKey(att)
	cur := s.PendingAttachments.GetUntracked()
	for _, a := range cur {
		if AttachmentKey(a) == key {
			return
		}
	}
	delete(s.ForgeComposer.removed, forgeAttachmentRefKey(att))
	next := append(append([]protocol.AgentAttachment(nil), cur...), att)
	s.PendingAttachments.Set(next)
}

// RemovePendingAttachment detaches one pending attachment. A detached forge item is remembered so auto-attachment does not bring it back while its URL is still in the draft.
func (s *AppState) RemovePendingAttachment(att protocol.AgentAttachment) {
	key := AttachmentKey(att)
	cur := s.PendingAttachments.GetUntracked()
	next := make([]protocol.AgentAttachment, 0, len(cur))
	for _, a := range cur {
		if AttachmentKey(a) != key {
			next = append(next, a)
		}
	}
	s.PendingAttachments.Set(next)
	if protocol.IsForgeAttachment(att) {
		s.ForgeComposer.removed[forgeAttachmentRefKey(att)] = true
	}
}

// RefreshForgeItems loads open issues and change requests of the selected workspace's forge for the composer picker.
func (s *AppState) RefreshForgeItems() {
	cl := s.Client()
	ws := s.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	cwd := ws.Cwd
	if s.ForgeComposer.itemsCwd != cwd {
		s.ForgeComposer.itemsCwd = cwd
		s.ForgeComposer.Items.Set(nil)
	}
	s.ForgeComposer.Loading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		items, err := cl.SearchForgeItems(ctx, protocol.ForgeSearchRequest{Cwd: cwd, Limit: 30})
		s.Scope.Post(func() {
			s.ForgeComposer.Loading.Set(false)
			if ws := s.SelectedWorkspace(); ws == nil || ws.Cwd != cwd {
				return
			}
			if err != nil {
				s.ForgeComposer.Items.Set(nil)
				return
			}
			s.ForgeComposer.Items.Set(items)
		})
	}()
}

// UpdateComposerDraft stores an edited draft and schedules forge URL auto-attachment.
func (s *AppState) UpdateComposerDraft(v string) {
	s.ComposerDraft.Set(v)
	s.ScheduleForgeAutoAttach()
}

// ScheduleForgeAutoAttach debounces draft edits, then attaches every issue / change request URL of the workspace's repository found in the draft, as Paseo's composer does for pasted forge URLs.
func (s *AppState) ScheduleForgeAutoAttach() {
	fc := s.ForgeComposer
	if fc.timer != nil {
		fc.timer.Stop()
	}
	fc.timer = time.AfterFunc(forgeAutoAttachDebounce, func() {
		s.Scope.Post(s.runForgeAutoAttach)
	})
}

func (s *AppState) runForgeAutoAttach() {
	fc := s.ForgeComposer
	ws := s.SelectedWorkspace()
	cl := s.Client()
	if ws == nil || cl == nil {
		return
	}
	if fc.cwd != ws.Cwd {
		// Refs carried over from another workspace's draft are not attached to this one.
		fc.cwd = ws.Cwd
		fc.removed = map[string]bool{}
		fc.inflight = map[string]bool{}
	}
	forge := s.CheckoutStatus.GetUntracked()
	if forge == nil || forge.Forge == nil || forge.Cwd != ws.Cwd {
		return
	}
	refs := protocol.ExtractForgeRefs(s.ComposerDraft.GetUntracked(), forge.Forge)
	present := map[string]bool{}
	for _, r := range refs {
		present[forgeRefKey(r.Kind, r.Number)] = true
	}
	// A detached ref whose URL left the draft can be auto-attached again if pasted later.
	for key := range fc.removed {
		if !present[key] {
			delete(fc.removed, key)
		}
	}
	attached := map[string]bool{}
	for _, a := range s.PendingAttachments.GetUntracked() {
		if protocol.IsForgeAttachment(a) {
			attached[forgeAttachmentRefKey(a)] = true
		}
	}
	cwd := ws.Cwd
	for _, r := range refs {
		key := forgeRefKey(r.Kind, r.Number)
		if fc.removed[key] || attached[key] || fc.inflight[key] {
			continue
		}
		fc.inflight[key] = true
		go func(r protocol.ForgeRef, key string) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			item, err := cl.GetForgeItem(ctx, cwd, r.Kind, r.Number)
			s.Scope.Post(func() {
				delete(fc.inflight, key)
				// fc.cwd only moves on the next draft edit, so also check the selection: a workspace switch clears the pending attachments and the result must not land in the new workspace.
				if err != nil || item == nil || fc.cwd != cwd || fc.removed[key] {
					return
				}
				if ws := s.SelectedWorkspace(); ws == nil || ws.Cwd != cwd {
					return
				}
				// Only attach refs still in the draft when the lookup returns.
				for _, cur := range protocol.ExtractForgeRefs(s.ComposerDraft.GetUntracked(), forge.Forge) {
					if forgeRefKey(cur.Kind, cur.Number) == key {
						s.AttachForgeItem(*item)
						return
					}
				}
			})
		}(r, key)
	}
}
