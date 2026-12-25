package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// primaryPRRef is the change request a session's badge names: the newest one the session opened, else the newest one it mentioned.
func primaryPRRef(refs []protocol.SessionPRRef) protocol.SessionPRRef {
	for i := len(refs) - 1; i >= 0; i-- {
		if refs[i].Origin == protocol.SessionPRRefCreated {
			return refs[i]
		}
	}
	return refs[len(refs)-1]
}

// sessionPRRefSummary is one tooltip line: the change request, its state, and why it needs attention or could not be read.
func sessionPRRefSummary(cx *core.Scope, ref protocol.SessionPRRef) string {
	parts := []string{ref.Label()}
	if st := ref.Status; st != nil {
		parts = append(parts, st.State)
		if st.State == "open" {
			if st.ChecksState == "failed" {
				parts = append(parts, locales.SessionPRChecksFailed(cx))
			}
			if st.UnresolvedThreads > 0 {
				parts = append(parts, locales.SessionPRUnresolvedThreads(cx, st.UnresolvedThreads))
			}
			if st.HasConflict() {
				parts = append(parts, locales.SessionPRConflict(cx))
			} else if st.BehindBase() {
				parts = append(parts, locales.SessionPRBehind(cx))
			}
		}
	}
	if ref.Origin == protocol.SessionPRRefCreated {
		parts = append(parts, locales.SessionPRCreated(cx))
	}
	def := protocol.LookupForgeDefinition(ref.Forge)
	switch ref.Failure {
	case protocol.ForgeFailureCLIMissing:
		parts = append(parts, locales.SessionPRFailureCLIMissing(cx, def.CLI))
	case protocol.ForgeFailureNotAuthenticated:
		parts = append(parts, locales.SessionPRFailureNotAuthenticated(cx, def.SignInCommand))
	case protocol.ForgeFailureNotFound:
		parts = append(parts, locales.SessionPRFailureNotFound(cx))
	case protocol.ForgeFailureRateLimited:
		parts = append(parts, locales.SessionPRFailureRateLimited(cx))
	case protocol.ForgeFailureError:
		parts = append(parts, locales.SessionPRFailureError(cx))
	}
	return strings.Join(parts, " · ")
}

// sessionPRBadge marks a session tab with the change requests linked from its output, as Cindy's session PR badge does: the primary one's number, a count of the others, and an attention dot when any open one has failed checks, unresolved threads or a merge conflict. The tooltip lists each with its state and, after a failed read, how to fix access.
func sessionPRBadge(cx *core.Scope, app *state.AppState, sessionID string) core.Node {
	colors := ui.ColorsOf(cx)
	refs := func() []protocol.SessionPRRef { return app.SessionPRRefsFor(sessionID) }
	attention := func() bool {
		for _, r := range refs() {
			if r.NeedsAttention() {
				return true
			}
		}
		return false
	}
	label := func() string {
		list := refs()
		if len(list) == 0 {
			return ""
		}
		p := primaryPRRef(list)
		text := protocol.LookupForgeDefinition(p.Forge).ChangeRequestPrefix + strconv.Itoa(p.Number)
		if len(list) > 1 {
			text += " +" + strconv.Itoa(len(list)-1)
		}
		return text
	}
	iconColor := func() core.Color {
		list := refs()
		if len(list) == 0 {
			return colors.Muted()
		}
		st := primaryPRRef(list).Status
		switch {
		case st == nil:
			return colors.Muted()
		case st.State == "merged":
			return theme.StatusMerged(cx.Dark())
		case st.State == "open":
			return theme.StatusSuccess(cx.Dark())
		}
		return colors.Muted()
	}
	return ui.Tooltip{
		TestID: "session-pr-badge-" + sessionID,
		TextFunc: func() string {
			var lines []string
			for _, r := range refs() {
				lines = append(lines, sessionPRRefSummary(cx, r))
			}
			return strings.Join(lines, "\n")
		},
		Trigger: core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3},
			Children: []core.Node{
				theme.Icon(lucide.GitPullRequest, 11, iconColor),
				theme.Textf(label, 11, ui.Medium, colors.Muted),
				core.Show{
					When: attention,
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "session-pr-attention-" + sessionID,
							Style:  core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
							StyleFunc: func() core.Style {
								return core.Style{Background: theme.DotDanger(cx.Dark())}
							},
						}
					},
				},
			},
		},
	}
}
