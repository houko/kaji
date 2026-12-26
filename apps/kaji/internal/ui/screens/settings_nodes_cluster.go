package screens

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// nodeDaemons lists the daemons behind a node's load balancer, each with its state, and the last change of version, with the actions to drain, update and roll back.
func nodeDaemons(cx *core.Scope, app *state.AppState, id string, item func() state.Node, compact bool) core.Node {
	colors := ui.ColorsOf(cx)
	status := func() protocol.ClusterStatus {
		if c := item().Cluster; c != nil {
			return *c
		}
		return protocol.ClusterStatus{}
	}
	blocked := func() bool {
		r := status().Rollout
		return app.Nodes.Sending(item().ID) || r != nil && r.State == protocol.RolloutRunning
	}
	action := func(id string, text func(*core.Scope) string, icon phone.Icon, disabled func() bool, req func() protocol.ClusterActionRequest) core.Node {
		return motion.Action{
			TestID:   id,
			TextFunc: func() string { return text(cx) },
			Icon:     icon,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			Disabled: disabled,
			OnPress:  func() { app.Nodes.Ask(item(), req()) },
		}
	}
	// A phone puts the buttons under the words.
	row := func(testID string, words, control core.Node) core.Node {
		style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}
		if compact {
			style = core.Style{AlignItems: core.AlignStart, Gap: 8}
			return core.View{TestID: testID, Style: style, Children: []core.Node{words, control}}
		}
		return core.View{TestID: testID, Style: style, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{words}}, control,
		}}
	}
	head := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}
	title := core.Style{FontSize: 13, LineHeight: 18, FontWeight: ui.Medium, FontVariant: core.FontTabularNums}
	member := func(cx *core.Scope, m func() protocol.ClusterMember, _ func() int) core.Node {
		pid := strconv.Itoa(core.Untracked(cx, m).PID)
		return row(id+"-member-"+pid, core.View{Style: core.Style{Gap: 2}, Children: []core.Node{
			core.View{Style: head, Children: []core.Node{
				core.Text{ContentFunc: func() string { return "v" + m().Version }, MaxLines: 1, Style: title, StyleFunc: theme.Colored(colors.Text)},
				clusterStateBadge(cx, id+"-state-"+pid, func() string { return m().State }),
			}},
			nodeText(func() string { return clusterMemberDetail(cx, m(), true) }, colors.Muted, 4, 16),
		}}, core.Show{
			When: func() bool { return item().CanManage && m().State != protocol.ClusterStandby },
			Then: func(cx *core.Scope) core.Node {
				return action(id+"-drain-"+pid, locales.ClusterDrain, nil, blocked, func() protocol.ClusterActionRequest {
					return protocol.ClusterActionRequest{Action: protocol.ClusterDrain, PID: m().PID}
				})
			},
		})
	}
	return core.View{TestID: id, Style: core.Style{Gap: 12}, Children: []core.Node{
		core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: theme.Filled(colors.Line)},
		core.Each(func() []protocol.ClusterMember { return status().Members }, func(m protocol.ClusterMember) int { return m.PID }, member),
		row(id+"-updates", core.View{Style: core.Style{Gap: 2}, Children: []core.Node{
			core.View{Style: head, Children: []core.Node{
				core.Text{ContentFunc: func() string { return locales.ClusterUpdates(cx) }, MaxLines: 1, Style: title, StyleFunc: theme.Colored(colors.Text)},
				clusterRolloutBadge(cx, id+"-rollout-state", func() *protocol.ClusterRollout { return status().Rollout }),
			}},
			core.Show{When: func() bool { return status().Rollout != nil }, Then: func(cx *core.Scope) core.Node {
				return nodeText(func() string { return clusterRolloutText(cx, status().Rollout) }, colors.Muted, 4, 16)
			}},
			nodeText(func() string { return clusterUpdateText(cx, status().Update) }, colors.Muted, 3, 16),
		}}, core.Show{When: func() bool { return item().CanManage }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: []core.Node{
				core.Show{When: func() bool { return status().Previous != "" }, Then: func(cx *core.Scope) core.Node {
					return action(id+"-rollback", locales.ClusterRollBack, nil, blocked, func() protocol.ClusterActionRequest {
						return protocol.ClusterActionRequest{Action: protocol.ClusterRollBack}
					})
				}},
				core.Show{When: func() bool { return status().Update != nil }, Then: func(cx *core.Scope) core.Node {
					return action(id+"-update", locales.ClusterUpdateNow, lucide.RefreshCw, func() bool { return blocked() || clusterChecking(status().Update) }, func() protocol.ClusterActionRequest {
						return protocol.ClusterActionRequest{Action: protocol.ClusterUpdate}
					})
				}},
			}}
		}}),
	}}
}

// nodeConfirmDialog asks before an action on the daemons of any of the nodes: an update when harmless, and what stops or takes back work otherwise.
func nodeConfirmDialog(cx *core.Scope, app *state.AppState, harmless bool) core.Node {
	asked := func() *state.NodeAction {
		if a := app.Nodes.Confirming(); a != nil && (a.Req.Action == protocol.ClusterUpdate) == harmless {
			return a
		}
		return nil
	}
	// The host stays named while the dialog closes.
	var last state.NodeAction
	current := func() state.NodeAction {
		if a := asked(); a != nil {
			last = *a
		}
		return last
	}
	return clusterConfirmDialog(cx, clusterConfirm{
		TestID: "settings-nodes-confirm",
		Request: func() *protocol.ClusterActionRequest {
			if a := asked(); a != nil {
				return &a.Req
			}
			return nil
		},
		Status:   func(protocol.ClusterActionRequest) protocol.ClusterStatus { return app.Nodes.Cluster(current().NodeID) },
		Host:     func() string { return current().Name },
		Harmless: harmless,
		Close:    app.Nodes.Dismiss,
		Run:      app.Nodes.RunConfirmed,
	})
}
