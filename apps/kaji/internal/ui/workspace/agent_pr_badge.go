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

// primaryPRRef is the change request an agent's badge names: the newest one the agent opened, else the newest one it mentioned.
func primaryPRRef(refs []protocol.AgentPRRef) protocol.AgentPRRef {
	for i := len(refs) - 1; i >= 0; i-- {
		if refs[i].Origin == protocol.AgentPRRefCreated {
			return refs[i]
		}
	}
	return refs[len(refs)-1]
}

// agentPRRefSummary is one tooltip line: the change request, its state, and why it needs attention or could not be read.
func agentPRRefSummary(cx *core.Scope, ref protocol.AgentPRRef) string {
	parts := []string{ref.Label()}
	if st := ref.Status; st != nil {
		parts = append(parts, st.State)
		if st.State == "open" {
			if st.ChecksState == "failed" {
				parts = append(parts, locales.AgentPRChecksFailed(cx))
			}
			if st.UnresolvedThreads > 0 {
				parts = append(parts, locales.AgentPRUnresolvedThreads(cx, st.UnresolvedThreads))
			}
			if st.HasConflict() {
				parts = append(parts, locales.AgentPRConflict(cx))
			} else if st.BehindBase() {
				parts = append(parts, locales.AgentPRBehind(cx))
			}
		}
	}
	if ref.Origin == protocol.AgentPRRefCreated {
		parts = append(parts, locales.AgentPRCreated(cx))
	}
	def := protocol.LookupForgeDefinition(ref.Forge)
	switch ref.Failure {
	case protocol.ForgeFailureCLIMissing:
		parts = append(parts, locales.AgentPRFailureCLIMissing(cx, def.CLI))
	case protocol.ForgeFailureNotAuthenticated:
		parts = append(parts, locales.AgentPRFailureNotAuthenticated(cx, def.SignInCommand))
	case protocol.ForgeFailureNotFound:
		parts = append(parts, locales.AgentPRFailureNotFound(cx))
	case protocol.ForgeFailureRateLimited:
		parts = append(parts, locales.AgentPRFailureRateLimited(cx))
	case protocol.ForgeFailureError:
		parts = append(parts, locales.AgentPRFailureError(cx))
	}
	return strings.Join(parts, " · ")
}

// agentPRBadge marks an agent tab with the change requests linked from its output, as Cindy's session PR badge does: the primary one's number, a count of the others, and an attention dot when any open one has failed checks, unresolved threads or a merge conflict. The tooltip lists each with its state and, after a failed read, how to fix access.
func agentPRBadge(cx *core.Scope, app *state.AppState, agentID string) core.Node {
	colors := ui.ColorsOf(cx)
	refs := func() []protocol.AgentPRRef { return app.AgentPRRefsFor(agentID) }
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
		TestID: "agent-pr-badge-" + agentID,
		TextFunc: func() string {
			var lines []string
			for _, r := range refs() {
				lines = append(lines, agentPRRefSummary(cx, r))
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
							TestID: "agent-pr-attention-" + agentID,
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
