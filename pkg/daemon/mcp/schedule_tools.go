//go:build !js

package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm/kaji/pkg/daemon/schedule"
	"github.com/yldm/kaji/pkg/protocol"
)

type scheduleCadenceInput struct {
	Cron     string `json:"cron,omitempty" jsonschema:"Five-field cron expression (e.g. '0 9 * * 1-5'); set exactly one of cron or every"`
	Every    string `json:"every,omitempty" jsonschema:"Fixed interval such as 30m, 2h or 1d; set exactly one of cron or every"`
	Timezone string `json:"timezone,omitempty" jsonschema:"IANA time zone for the cron expression (default: daemon local time)"`
}

type createScheduleInput struct {
	Cron            string `json:"cron,omitempty" jsonschema:"Five-field cron expression (e.g. '0 9 * * 1-5'); set exactly one of cron or every"`
	Every           string `json:"every,omitempty" jsonschema:"Fixed interval such as 30m, 2h or 1d; set exactly one of cron or every"`
	Timezone        string `json:"timezone,omitempty" jsonschema:"IANA time zone for the cron expression (default: daemon local time)"`
	Prompt          string `json:"prompt" jsonschema:"Prompt each run starts the new agent with"`
	Name            string `json:"name,omitempty" jsonschema:"Optional schedule name"`
	Cwd             string `json:"cwd" jsonschema:"Working directory for each run"`
	WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"Workspace to attach runs to when isolation is not set"`
	Provider        string `json:"provider,omitempty" jsonschema:"Provider ID (default claude)"`
	Model           string `json:"model,omitempty" jsonschema:"Optional model ID"`
	Mode            string `json:"mode,omitempty" jsonschema:"Optional provider mode"`
	Thinking        string `json:"thinking,omitempty" jsonschema:"Optional thinking option ID"`
	Isolation       string `json:"isolation,omitempty" jsonschema:"local or worktree to create a fresh workspace per run"`
	ArchiveOnFinish bool   `json:"archive_on_finish,omitempty" jsonschema:"Archive each run's agent and workspace when it ends"`
	MaxRuns         int    `json:"max_runs,omitempty" jsonschema:"Complete the schedule after this many runs"`
	ExpiresIn       string `json:"expires_in,omitempty" jsonschema:"Complete the schedule after this duration (e.g. 7d)"`
	RunNow          bool   `json:"run_now,omitempty" jsonschema:"Fire one run immediately"`
}

type createHeartbeatInput struct {
	Cron      string `json:"cron,omitempty" jsonschema:"Five-field cron expression (e.g. '0 9 * * 1-5'); set exactly one of cron or every"`
	Every     string `json:"every,omitempty" jsonschema:"Fixed interval such as 30m, 2h or 1d; set exactly one of cron or every"`
	Timezone  string `json:"timezone,omitempty" jsonschema:"IANA time zone for the cron expression (default: daemon local time)"`
	AgentID   string `json:"agent_id" jsonschema:"Agent that receives the recurring prompt (usually your own agent ID)"`
	Prompt    string `json:"prompt" jsonschema:"Prompt sent to the agent on each heartbeat"`
	Name      string `json:"name,omitempty" jsonschema:"Optional heartbeat name"`
	MaxRuns   int    `json:"max_runs,omitempty" jsonschema:"Complete the heartbeat after this many runs"`
	ExpiresIn string `json:"expires_in,omitempty" jsonschema:"Complete the heartbeat after this duration (e.g. 2h)"`
}

type deleteHeartbeatInput struct {
	ID      string `json:"id" jsonschema:"Heartbeat schedule ID"`
	AgentID string `json:"agent_id" jsonschema:"Agent that owns the heartbeat"`
}

type scheduleIDInput struct {
	ID string `json:"id" jsonschema:"Schedule ID"`
}

type listSchedulesInput struct{}

type updateScheduleInput struct {
	Cron      string `json:"cron,omitempty" jsonschema:"Five-field cron expression (e.g. '0 9 * * 1-5'); set exactly one of cron or every"`
	Every     string `json:"every,omitempty" jsonschema:"Fixed interval such as 30m, 2h or 1d; set exactly one of cron or every"`
	Timezone  string `json:"timezone,omitempty" jsonschema:"IANA time zone for the cron expression (default: daemon local time)"`
	ID        string `json:"id" jsonschema:"Schedule ID"`
	Name      string `json:"name,omitempty" jsonschema:"New name"`
	Prompt    string `json:"prompt,omitempty" jsonschema:"New prompt"`
	MaxRuns   *int   `json:"max_runs,omitempty" jsonschema:"New run limit (0 clears it)"`
	ExpiresIn string `json:"expires_in,omitempty" jsonschema:"New time to live from now; 'none' clears it"`
}

// applyCadence sets EveryMs/Cron/Timezone from tool input; exactly one of cron or every is required unless allowEmpty.
func applyCadence(sc *protocol.Schedule, in scheduleCadenceInput, allowEmpty bool) error {
	cronExpr, every := strings.TrimSpace(in.Cron), strings.TrimSpace(in.Every)
	switch {
	case cronExpr != "" && every != "":
		return fmt.Errorf("set only one of cron or every")
	case every != "":
		d, err := protocol.ParseEveryDuration(every)
		if err != nil {
			return err
		}
		if in.Timezone != "" {
			return fmt.Errorf("timezone can only be used with cron")
		}
		sc.EveryMs, sc.Cron, sc.Timezone = d.Milliseconds(), "", ""
	case cronExpr != "":
		sc.EveryMs, sc.Cron, sc.Timezone = 0, cronExpr, strings.TrimSpace(in.Timezone)
	case !allowEmpty:
		return fmt.Errorf("cron or every is required")
	case in.Timezone != "":
		return fmt.Errorf("timezone can only be used with cron")
	}
	return nil
}

func expiresFromNow(raw string) (*time.Time, error) {
	d, err := protocol.ParseEveryDuration(raw)
	if err != nil {
		return nil, err
	}
	t := time.Now().UTC().Add(d)
	return &t, nil
}

// registerScheduleTools exposes Paseo's schedule/heartbeat MCP tools so agents can manage their own recurring work.
func registerScheduleTools(srv *sdkmcp.Server, runner *schedule.Runner) {
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "create_schedule",
		Description: "Create a recurring schedule that starts a new agent on a cron or interval cadence",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createScheduleInput) (*sdkmcp.CallToolResult, any, error) {
		sc := protocol.Schedule{
			Name: in.Name, Prompt: in.Prompt, Cwd: in.Cwd, WorkspaceID: in.WorkspaceID,
			Provider: in.Provider, Model: in.Model, Mode: in.Mode, ThinkingOption: in.Thinking,
			Isolation: in.Isolation, ArchiveOnFinish: in.ArchiveOnFinish, MaxRuns: in.MaxRuns,
		}
		if sc.Provider == "" {
			sc.Provider = "claude"
		}
		if err := applyCadence(&sc, scheduleCadenceInput{Cron: in.Cron, Every: in.Every, Timezone: in.Timezone}, false); err != nil {
			return nil, nil, err
		}
		if in.ExpiresIn != "" {
			exp, err := expiresFromNow(in.ExpiresIn)
			if err != nil {
				return nil, nil, err
			}
			sc.ExpiresAt = exp
		}
		saved, err := runner.Create(sc)
		if err != nil {
			return nil, nil, err
		}
		if in.RunNow {
			if _, err := runner.RunOnce(saved.ID); err != nil {
				return nil, nil, err
			}
		}
		return jsonTextResult(saved), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "create_heartbeat",
		Description: "Create a recurring heartbeat that sends an existing agent (usually yourself) a prompt on a cron or interval cadence",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createHeartbeatInput) (*sdkmcp.CallToolResult, any, error) {
		sc := protocol.Schedule{Name: in.Name, Prompt: in.Prompt, TargetAgentID: in.AgentID, MaxRuns: in.MaxRuns}
		if strings.TrimSpace(sc.TargetAgentID) == "" {
			return nil, nil, fmt.Errorf("agent_id is required")
		}
		if sc.Name == "" {
			sc.Name = "Heartbeat"
		}
		if err := applyCadence(&sc, scheduleCadenceInput{Cron: in.Cron, Every: in.Every, Timezone: in.Timezone}, false); err != nil {
			return nil, nil, err
		}
		if in.ExpiresIn != "" {
			exp, err := expiresFromNow(in.ExpiresIn)
			if err != nil {
				return nil, nil, err
			}
			sc.ExpiresAt = exp
		}
		saved, err := runner.Create(sc)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "delete_heartbeat",
		Description: "Delete one of an agent's heartbeats",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in deleteHeartbeatInput) (*sdkmcp.CallToolResult, any, error) {
		sc, err := runner.Get(in.ID)
		if err != nil {
			return nil, nil, err
		}
		if !sc.TargetsAgent() || sc.TargetAgentID != strings.TrimSpace(in.AgentID) {
			return nil, nil, fmt.Errorf("heartbeat %s does not belong to agent %s", in.ID, in.AgentID)
		}
		if err := runner.Delete(in.ID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"success": true, "id": in.ID}), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "list_schedules",
		Description: "List all schedules and heartbeats managed by the Kaji daemon",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, _ listSchedulesInput) (*sdkmcp.CallToolResult, any, error) {
		list, err := runner.List()
		if err != nil {
			return nil, nil, err
		}
		if list == nil {
			list = []protocol.Schedule{}
		}
		return jsonTextResult(list), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "pause_schedule",
		Description: "Pause a schedule so it stops firing",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleIDInput) (*sdkmcp.CallToolResult, any, error) {
		sc, err := runner.SetPaused(in.ID, true)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(sc), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "resume_schedule",
		Description: "Resume a paused schedule",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleIDInput) (*sdkmcp.CallToolResult, any, error) {
		sc, err := runner.SetPaused(in.ID, false)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(sc), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "delete_schedule",
		Description: "Delete a schedule and its run history",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleIDInput) (*sdkmcp.CallToolResult, any, error) {
		if _, err := runner.Get(in.ID); err != nil {
			return nil, nil, err
		}
		if err := runner.Delete(in.ID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"success": true, "id": in.ID}), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "update_schedule",
		Description: "Update a schedule's name, prompt, cadence, run limit or expiry in place",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in updateScheduleInput) (*sdkmcp.CallToolResult, any, error) {
		sc, err := runner.Get(in.ID)
		if err != nil {
			return nil, nil, err
		}
		if in.Name != "" {
			sc.Name = in.Name
		}
		if in.Prompt != "" {
			sc.Prompt = in.Prompt
		}
		if err := applyCadence(&sc, scheduleCadenceInput{Cron: in.Cron, Every: in.Every, Timezone: in.Timezone}, true); err != nil {
			return nil, nil, err
		}
		if in.MaxRuns != nil {
			if *in.MaxRuns < 0 {
				return nil, nil, fmt.Errorf("max_runs must be positive")
			}
			sc.MaxRuns = *in.MaxRuns
		}
		switch strings.TrimSpace(in.ExpiresIn) {
		case "":
		case "none":
			sc.ExpiresAt = nil
		default:
			exp, err := expiresFromNow(in.ExpiresIn)
			if err != nil {
				return nil, nil, err
			}
			sc.ExpiresAt = exp
		}
		saved, err := runner.Update(sc)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})
}
