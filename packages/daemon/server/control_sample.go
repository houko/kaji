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
		default:
			ev.State, ev.PreviousState = protocol.HookStateDone, protocol.HookStateRunning
		}
	case "host":
		switch eventType {
		case protocol.HookHostOffline:
			ev.Error = "a sample error"
		case protocol.HookHostGC:
			ev.GC = &protocol.GCSummary{Trigger: protocol.GCTriggerScheduled, At: now, FreedBytes: 1 << 30, Freed: map[protocol.GCKind]int64{protocol.GCDaemonBuild: 1 << 30}, DiskFree: 100 << 30}
		case protocol.HookHostPressure:
			ev.Host = &protocol.HookHost{Level: protocol.PressureWarning, Pressure: &protocol.HostPressure{Kind: protocol.PressureDisk, Severity: protocol.PressureWarning, Since: now}}
		}
	case "worktree":
		ev.Cleanup = &protocol.HookCleanup{WorkspaceID: session.WorkspaceID, Title: session.Title, Path: "/sample/app-feat-sample", Branch: session.Branch, PullRequest: "https://github.com/example/app/pull/1", Outcome: protocol.CleanupKept, Keep: protocol.KeepUncommitted, Why: protocol.KeepUncommitted.Text()}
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
		case protocol.HookPRChecksFailed:
			ev.PullRequest.FailedChecks = []protocol.HookCheck{{Name: "test", URL: url + "/checks"}}
		}
	case "rollout":
		node := protocol.HookRolloutNode{Name: "this computer", Outcome: "rolled", Version: "0.0.0.1"}
		ev.Rollout = &protocol.HookRollout{Commit: strings.Repeat("0", 40), Version: node.Version, StartedAt: now.Add(-time.Minute), FinishedAt: now}
		if eventType == protocol.HookRolloutFailed {
			node.Outcome, node.Detail, ev.Rollout.Error = "failed", "a sample error", "this computer: a sample error"
		}
		ev.Rollout.Nodes = []protocol.HookRolloutNode{node}
	}
	return ev
}
