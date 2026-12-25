package screens

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// daemonClusterSection shows the daemons behind the active host's load balancer: which one it sends everything to, what each still runs, and the last change of version, with the actions to update, drain and roll back.
func daemonClusterSection(cx *core.Scope, app *state.AppState) core.Node {
	app.WatchDaemonCluster(cx)
	c := app.Lifecycle.Cluster
	status := func() protocol.ClusterStatus {
		if st := c.Status.Get(); st != nil {
			return *st
		}
		return protocol.ClusterStatus{}
	}
	// A daemon without a balancer is replaced by whoever started it.
	managed := func() bool { return status().BalancerPID != 0 }
	canAct := func() bool {
		return managed() && app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage)
	}
	rolling := func() bool {
		r := status().Rollout
		return r != nil && r.State == protocol.RolloutRunning
	}
	blocked := func() bool { return app.ConnStatus.Get() != "connected" || c.Sending.Get() || rolling() }
	member := func(cx *core.Scope, item func() protocol.ClusterMember, _ func() int) core.Node {
		pid := strconv.Itoa(item().PID)
		return motion.FormRow{
			TestID:     "cluster-member-" + pid,
			TitleFunc:  func() string { return "v" + item().Version },
			DetailFunc: func() string { return clusterMemberDetail(cx, item(), managed()) },
			Control: core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					motion.Badge{
						TestID:   "cluster-state-" + pid,
						TextFunc: func() string { return clusterStateName(cx, item().State) },
						VariantFunc: func() ui.BadgeVariant {
							switch item().State {
							case protocol.ClusterActive:
								return ui.BadgeSuccess
							case protocol.ClusterStandby:
								return ui.BadgeAccent
							}
							return ui.BadgeNeutral
						},
					},
					core.Show{
						When: func() bool { return canAct() && item().State != protocol.ClusterStandby },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TestID:   "cluster-drain-" + pid,
								TextFunc: func() string { return locales.ClusterDrain(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								Disabled: blocked,
								OnPress:  func() { c.Confirm.Set(&protocol.ClusterActionRequest{Action: protocol.ClusterDrain, PID: item().PID}) },
							}
						},
					},
				},
			},
		}
	}
	return core.Show{
		When: func() bool { return c.Status.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			return core.Group{
				motion.FormSection{
					TitleFunc: func() string { return locales.ClusterTitle(cx) },
					Children: []core.Node{
						core.Show{
							When: managed,
							Then: func(cx *core.Scope) core.Node {
								return motion.FormRow{
									TestID:     "cluster-balancer",
									TitleFunc:  func() string { return locales.ClusterBalancer(cx) },
									DetailFunc: func() string { return locales.ClusterBalancerDetail(cx) },
								}
							},
						},
						core.Each(func() []protocol.ClusterMember { return status().Members }, func(m protocol.ClusterMember) int { return m.PID }, member),
						core.Show{
							When: func() bool { return status().Rollout != nil },
							Then: func(cx *core.Scope) core.Node {
								return motion.FormRow{
									TestID:     "cluster-rollout",
									TitleFunc:  func() string { return locales.ClusterLastChange(cx) },
									DetailFunc: func() string { return clusterRolloutText(cx, status().Rollout) },
									Control: core.Show{
										When: func() bool { r := status().Rollout; return r != nil && r.State != protocol.RolloutDone },
										Then: func(cx *core.Scope) core.Node {
											return motion.Badge{
												TestID: "cluster-rollout-state",
												TextFunc: func() string {
													switch r := status().Rollout; {
													case r != nil && r.State == protocol.RolloutFailed:
														return locales.ClusterFailed(cx)
													case r != nil && r.State == protocol.RolloutWaiting:
														return locales.ClusterWaiting(cx)
													}
													return locales.ClusterUpdating(cx)
												},
												VariantFunc: func() ui.BadgeVariant {
													if r := status().Rollout; r != nil && r.State == protocol.RolloutFailed {
														return ui.BadgeDanger
													}
													return ui.BadgeAccent
												},
											}
										},
									},
								}
							},
						},
						settingItem(cx, app, "daemon.cluster", motion.FormRow{
							TestID:    "cluster-updates",
							TitleFunc: func() string { return locales.ClusterUpdates(cx) },
							DetailFunc: func() string {
								if !managed() {
									return locales.ClusterUnmanaged(cx)
								}
								return clusterUpdateText(cx, status().Update)
							},
							Control: core.Show{
								When: canAct,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, Gap: 6},
										Children: []core.Node{
											core.Show{
												When: func() bool { return status().Previous != "" },
												Then: func(cx *core.Scope) core.Node {
													return motion.Action{
														TestID:   "cluster-rollback",
														TextFunc: func() string { return locales.ClusterRollBack(cx) },
														Variant:  ui.ButtonOutline,
														Size:     ui.SizeSmall,
														Disabled: blocked,
														OnPress:  func() { c.Confirm.Set(&protocol.ClusterActionRequest{Action: protocol.ClusterRollBack}) },
													}
												},
											},
											core.Show{
												When: func() bool { return status().Update != nil },
												Then: func(cx *core.Scope) core.Node {
													return motion.Action{
														TestID:   "cluster-update",
														TextFunc: func() string { return locales.ClusterUpdateNow(cx) },
														Icon:     lucide.RefreshCw,
														Variant:  ui.ButtonOutline,
														Size:     ui.SizeSmall,
														Disabled: func() bool { return blocked() || clusterChecking(status().Update) },
														OnPress:  func() { app.RunClusterAction(protocol.ClusterActionRequest{Action: protocol.ClusterUpdate}) },
													}
												},
											},
										},
									}
								},
							},
						}),
					},
				},
				clusterConfirmDialog(cx, app, status),
			}
		},
	}
}

func clusterChecking(up *protocol.AutoUpdateStatus) bool {
	return up != nil && (up.State == protocol.AutoUpdateChecking || up.State == protocol.AutoUpdateInstalling)
}

func clusterStateName(cx *core.Scope, st string) string {
	switch st {
	case protocol.ClusterActive:
		return locales.ClusterActive(cx)
	case protocol.ClusterDraining:
		return locales.ClusterDraining(cx)
	}
	return locales.ClusterUpdating(cx)
}

// clusterMemberDetail says what the load balancer sends a daemon, how long it runs and what it holds, with its PID among several. Sessions and terminals belong to the active daemon; a draining one only has scripts.
func clusterMemberDetail(cx *core.Scope, m protocol.ClusterMember, managed bool) string {
	uptime := locales.ClusterUptime(cx, shellkit.ShortDuration(time.Since(m.StartedAt)))
	pid := ""
	if managed {
		pid = " · PID " + strconv.Itoa(m.PID)
	}
	switch m.State {
	case protocol.ClusterActive:
		work := []string{uptime, locales.ClusterWorkers(cx, m.Workers), locales.DaemonBusyTurns(cx, m.RunningSessions), locales.ClusterTerminals(cx, m.Terminals)}
		if m.Scripts > 0 {
			work = append(work, locales.ClusterScripts(cx, m.Scripts))
		}
		target := locales.ClusterNewWork(cx)
		if !managed {
			target = locales.ClusterAlone(cx)
		}
		return target + pid + "\n" + strings.Join(work, " · ")
	case protocol.ClusterDraining:
		return locales.ClusterDrainingDetail(cx) + pid + "\n" + strings.Join([]string{uptime, locales.ClusterScripts(cx, m.Scripts)}, " · ")
	}
	return locales.ClusterStandbyDetail(cx) + pid
}

func clusterRolloutText(cx *core.Scope, r *protocol.ClusterRollout) string {
	if r == nil {
		return ""
	}
	switch r.State {
	case protocol.RolloutRunning:
		return locales.ClusterRolloutRunning(cx, r.From, r.To)
	case protocol.RolloutWaiting:
		return locales.ClusterRolloutWaiting(cx, r.To, r.Error)
	case protocol.RolloutFailed:
		return locales.ClusterRolloutFailed(cx, r.To, r.Error)
	}
	return locales.ClusterRolloutDone(cx, r.From, r.To)
}

func clusterUpdateText(cx *core.Scope, up *protocol.AutoUpdateStatus) string {
	if up == nil {
		return locales.ClusterUpdateOwnBuild(cx)
	}
	switch up.State {
	case protocol.AutoUpdateChecking:
		return locales.ClusterUpdateChecking(cx)
	case protocol.AutoUpdateInstalling:
		return locales.ClusterUpdateInstalling(cx, up.Latest)
	case protocol.AutoUpdateCurrent:
		return locales.ClusterUpdateCurrent(cx)
	case protocol.AutoUpdateWaiting:
		return locales.ClusterUpdateWaiting(cx, up.Latest)
	case protocol.AutoUpdateFailed:
		return locales.ClusterUpdateSkipped(cx, up.Latest)
	case protocol.AutoUpdateError:
		return locales.ClusterUpdateError(cx, up.Detail)
	case protocol.AutoUpdateOff:
		return locales.ClusterUpdateOff(cx)
	case protocol.AutoUpdatePinned:
		return locales.ClusterUpdatePinned(cx)
	}
	return locales.ClusterUpdateSoon(cx)
}

// clusterConfirmDialog asks before a drain or a rollback and says what it does to the work that runs.
func clusterConfirmDialog(cx *core.Scope, app *state.AppState, status func() protocol.ClusterStatus) core.Node {
	c := app.Lifecycle.Cluster
	rollback := func() bool {
		req := c.Confirm.Get()
		return req != nil && req.Action == protocol.ClusterRollBack
	}
	// draining is the daemon whose scripts the drain would stop.
	draining := func() (protocol.ClusterMember, bool) {
		if req := c.Confirm.Get(); req != nil {
			for _, m := range status().Members {
				if m.PID == req.PID && m.State == protocol.ClusterDraining {
					return m, true
				}
			}
		}
		return protocol.ClusterMember{}, false
	}
	destructive := func() bool { _, ends := draining(); return ends || rollback() }
	return motion.AlertDialog{
		TestID: "cluster-confirm",
		Open:   func() bool { return c.Confirm.Get() != nil },
		TitleFunc: func() string {
			if rollback() {
				return locales.ClusterRollBackTitle(cx, status().Previous)
			}
			return locales.ClusterDrainTitle(cx)
		},
		DescriptionFunc: func() string {
			if rollback() {
				return locales.ClusterRollBackText(cx)
			}
			if m, ends := draining(); ends {
				return locales.ClusterDrainScriptsText(cx, m.Scripts)
			}
			return locales.ClusterDrainActiveText(cx)
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				c.Confirm.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TestID:   "cluster-confirm-cancel",
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { c.Confirm.Set(nil) },
			},
			{
				TestID: "cluster-confirm-go",
				TextFunc: func() string {
					switch {
					case rollback():
						return locales.ClusterRollBack(cx)
					case destructive():
						return locales.ClusterStopScripts(cx)
					}
					return locales.ClusterDrain(cx)
				},
				Role:    core.AlertDestructive,
				Variant: ui.ButtonDanger,
				OnPress: func() {
					if req := c.Confirm.GetUntracked(); req != nil {
						app.RunClusterAction(*req)
					}
				},
			},
		},
	}
}
