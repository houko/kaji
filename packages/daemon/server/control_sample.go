//go:build !js

package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// test posts a sample of the event type to the webhook, past the events that wait, and says what the receiver answered.
func (c *controlCenter) test(ctx context.Context, eventType string) (protocol.ControlTestResponse, error) {
	if eventType == "" {
		eventType = protocol.HookControlTest
	}
	if !slices.Contains(protocol.ControlTestTypes, eventType) {
		return protocol.ControlTestResponse{}, fmt.Errorf("there is no sample of the event %q (expected %s)", eventType, strings.Join(protocol.ControlTestTypes, ", "))
	}
	if c.config().Webhook().URL == "" {
		return protocol.ControlTestResponse{}, errNoControlWebhook
	}
	ev := sampleEvent(eventType, time.Now().UTC())
	ev.HostName = c.local.name
	start := time.Now()
	sent, code, err := c.sender.Test(ctx, ev)
	res := protocol.ControlTestResponse{Event: sent, Status: code, DurationMillis: time.Since(start).Milliseconds(), LeftOut: eventType != protocol.HookControlTest && !c.sender.Wants(eventType)}
	if err != nil {
		res.Error = err.Error()
	}
	return res, nil
}

// sampleEvent makes an event of the type up, with the fields that a real one has.
func sampleEvent(eventType string, now time.Time) protocol.HookEvent {
	ev := protocol.HookEvent{Type: eventType}
	session := &protocol.HookSession{ID: "se-sample", Title: "Sample session", WorkspaceID: "ws-sample", Provider: "demo", Repository: "example/app", Branch: "feat/sample"}
	kind, name, _ := strings.Cut(eventType, ".")
	switch kind {
	case "session":
		ev.Session = session
		switch eventType {
		case protocol.HookSessionStarted:
			ev.Turn = &protocol.HookTurn{ID: "turn-sample"}
		case protocol.HookSessionFinished:
			ev.Turn = &protocol.HookTurn{ID: "turn-sample", Outcome: protocol.HookTurnCompleted}
		case protocol.HookSessionFailed:
			ev.Turn = &protocol.HookTurn{ID: "turn-sample", Outcome: protocol.HookTurnFailed, Error: "a sample error"}
		case protocol.HookSessionQuestion, protocol.HookSessionStuck:
			ev.State, ev.PreviousState, ev.NeedsInputSince = protocol.HookStateNeedsInput, protocol.HookStateRunning, &now
			ev.Needs = []protocol.ControlNeed{{SessionNeed: protocol.SessionNeed{Kind: protocol.NeedInput, Text: "A sample question?", Since: now}}}
		case protocol.HookSessionPermission:
			ev.State, ev.NeedsInputSince = protocol.HookStateNeedsInput, &now
			ev.Needs = []protocol.ControlNeed{{SessionNeed: protocol.SessionNeed{Kind: protocol.NeedApproval, Text: "a sample command", Since: now}, RequestID: "request-sample"}}
		case protocol.HookSessionPromptCut:
			ev.State, ev.Cut = protocol.HookStateWaitingInput, &protocol.HookPromptCut{At: now, Queued: 1}
		case protocol.HookSessionCreated:
			ev.State = protocol.HookStateRunning
		case protocol.HookSessionArchived:
			ev.State, ev.PreviousState = protocol.HookStateArchived, protocol.HookStateDone
		case protocol.HookSessionPhase:
			ev.State, ev.PreviousPhase = protocol.HookStateRunning, protocol.PhaseImplementing
			ev.Progress = &protocol.SessionProgress{Phase: protocol.PhaseTesting, ReportedAt: &now}
		case protocol.HookSessionProgress:
			ev.State, ev.Progress = protocol.HookStateRunning, &protocol.SessionProgress{Phase: protocol.PhaseTesting, Activity: "A sample activity", Step: 1, Steps: 2, ReportedAt: &now}
		default:
			ev.State, ev.PreviousState = protocol.HookStateDone, protocol.HookStateRunning
		}
	case "host":
		switch eventType {
		case protocol.HookProviderLost:
			ev.Provider = &protocol.HookProvider{ID: "demo", Name: "Sample agent", Error: "a sample error"}
		case protocol.HookProviderReady:
			ev.Provider = &protocol.HookProvider{ID: "demo", Name: "Sample agent", Ready: true}
		case protocol.HookHostOffline:
			ev.Error = "a sample error"
		case protocol.HookHostGC:
			ev.GC = &protocol.GCSummary{Trigger: protocol.GCTriggerManual, At: now, FreedBytes: 2e9, Freed: map[protocol.GCKind]int64{}, DiskFree: 50e9}
		case protocol.HookHostPressure:
			ev.Host = &protocol.HookHost{Level: protocol.PressureWarning, Pressure: &protocol.HostPressure{Kind: protocol.PressureDisk, Severity: protocol.PressureWarning, Since: now}, Machine: protocol.MachineStatus{Disks: []protocol.DiskStatus{{Role: protocol.DiskRoleHome, Path: "/", Free: 4e9, Total: 500e9}}}}
		}
	case "pr":
		ev.Session = session
		const url = "https://github.com/example/app/pull/1"
		ref, _ := protocol.ParseChangeRequestURL(url)
		ev.PullRequest = &protocol.HookPullRequest{ChangeRequestRef: ref, Title: "Sample pull request", State: "open", Author: "octocat", Branch: session.Branch, BaseBranch: "main"}
		switch eventType {
		case protocol.HookPRMerged, protocol.HookPRClosed:
			ev.PullRequest.State = name
		case protocol.HookPRReviewRequested:
			ev.PullRequest.Reviewers = []string{"octocat"}
		case protocol.HookPRReviewComment:
			ev.PullRequest.Comments = []protocol.HookReviewComment{{Author: "octocat", Verdict: "changes_requested", Text: "A sample review", URL: url, At: now}}
		case protocol.HookPRBehind:
			ev.PullRequest.BehindBy = 2
		case protocol.HookPRChecksFailed:
			ev.PullRequest.FailedChecks = []protocol.HookCheck{{Name: "test", URL: url + "/checks"}}
		}
	case "swarm":
		ev.Swarm = &protocol.HookSwarm{SwarmID: "sw-sample", LeadSessionID: session.ID}
		switch eventType {
		case protocol.HookSwarmBudgetHit:
			ev.Swarm.Budget = &protocol.TurnLimit{StopID: "stop-sample", Kind: protocol.LimitSwarmCost, Measure: protocol.LimitMeasureUSD, Limit: 10, Used: 10}
			ev.Swarm.Detail = ev.Swarm.Budget.Text()
		default:
			ev.Swarm.TaskID, ev.Swarm.Title, ev.Swarm.WorkerSessionID = "task-sample", "Sample task", "se-worker"
			if eventType == protocol.HookSwarmWorkerFinished {
				ev.Swarm.Outcome = protocol.SwarmTaskFinished
			}
		}
	case "placement":
		ev.Placement = &protocol.HookPlacement{Key: "SAMPLE-1", Title: "Sample task", Provider: "demo", QueuedAt: &now}
		switch eventType {
		case protocol.HookPlacementQueued:
			ev.Placement.Reasons = []string{"this computer: a sample reason"}
		case protocol.HookPlacementDispatched:
			ev.Placement.ChosenHost, ev.Placement.Why, ev.Placement.SessionID = "this computer", "a sample reason", session.ID
		default:
			ev.Placement.Error = "a sample error"
		}
	case "cloud":
		ev.Cloud = &protocol.HookCloud{Provider: "demo"}
		if eventType == protocol.HookCloudBudget {
			ev.Cloud.Percent, ev.Cloud.Budget = 80, &protocol.CloudBudget{DailyUSD: 10, SpentUSD: 8, ReservedUSD: 9, HourlyUSD: 0.1}
			ev.Budget = &protocol.HookBudget{SpentUSD: 8, HourlyUSD: 0.1, DailyUSD: 10}
			break
		}
		ev.Cloud.NodeID, ev.Cloud.Name, ev.Cloud.Region, ev.Cloud.InstanceType = "node-sample", "sample", "sample-region", "sample-type"
		ev.Cloud.Price = &protocol.CloudPrice{Known: true, Hourly: 0.1, Currency: "USD"}
		if eventType == protocol.HookCloudStepFailed {
			ev.Cloud.Step = "run the setup script"
		}
		if eventType == protocol.HookCloudStepFailed || eventType == protocol.HookCloudDestroyFailed {
			ev.Cloud.Error = "a sample error"
		}
	case "daemon":
		ev.Daemon = &protocol.HookDaemon{Version: "0.0.0.1"}
		switch eventType {
		case protocol.HookDaemonUpdateStarted:
			ev.Daemon.NextVersion = "0.0.0.2"
		case protocol.HookDaemonUpdateFailed:
			ev.Daemon.NextVersion, ev.Daemon.Error = "0.0.0.2", "a sample error"
		case protocol.HookDaemonConfigError:
			ev.Daemon.Error = "a sample error"
		}
	case "auth":
		ev.Auth = &protocol.HookAuth{Kind: protocol.AuthDevice, ID: "sample", Name: "the access of a sample device", ExpiresAt: &now}
		if eventType == protocol.HookAuthExpiring {
			ev.Auth.ExpiresAt = new(now.Add(72 * time.Hour))
		}
	case "rollout":
		ev.Rollout = sampleRollout(eventType, now)
	case "release":
		ev.Rollout = sampleRollout(eventType, now)
		ev.Rollout.URL = "https://github.com/example/app/releases/tag/v" + ev.Rollout.Version
	}
	return ev
}

func sampleRollout(eventType string, now time.Time) *protocol.HookRollout {
	const url = "https://github.com/example/app/pull/1"
	host := protocol.RolloutHost{Name: "this computer", State: protocol.RolloutHostLive, Version: "0.0.0.1"}
	node := protocol.HookRolloutNode{Name: host.Name, Outcome: "rolled", Version: host.Version}
	r := &protocol.HookRollout{Repository: "example/app", Commit: strings.Repeat("0", 40), Version: host.Version, PullRequests: []protocol.RolloutPullRequest{{Number: 1, Title: "Sample pull request", URL: url}}, Commits: 1, StartedAt: new(now.Add(-time.Minute))}
	switch eventType {
	case protocol.HookRolloutBuildStarted, protocol.HookRolloutWaiting:
		host.State, host.Version = protocol.RolloutHostWaiting, ""
	case protocol.HookRolloutBuildFailed:
		host.State, host.Version, r.Error = protocol.RolloutHostWaiting, "", "a sample error"
	case protocol.HookRolloutHostFailed, protocol.HookRolloutFailed:
		host.State, host.Version, host.Reason, r.Error = protocol.RolloutHostFailed, "", "a sample error", "a sample error"
		node.Outcome, node.Version, node.Detail = "failed", "", "a sample error"
	}
	if eventType == protocol.HookRolloutHostRolled || eventType == protocol.HookRolloutHostFailed || eventType == protocol.HookRolloutFailed {
		r.Host = &host
	}
	if eventType == protocol.HookRolloutDone || eventType == protocol.HookRolloutFailed {
		r.FinishedAt, r.Nodes = &now, []protocol.HookRolloutNode{node}
	}
	r.Hosts = []protocol.RolloutHost{host}
	r.Describe(eventType)
	return r
}
