//go:build !js

package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm/kaji/pkg/protocol"
)

type providerInput struct {
	Provider string `json:"provider" jsonschema:"Provider ID"`
}

type providerSummary struct {
	Provider      string                  `json:"provider"`
	Label         string                  `json:"label,omitempty"`
	Status        protocol.ProviderStatus `json:"status"`
	Enabled       bool                    `json:"enabled"`
	DefaultModeID string                  `json:"defaultModeId,omitempty"`
	Error         string                  `json:"error,omitempty"`
}

type createScheduleInput struct {
	Name        string `json:"name,omitempty" jsonschema:"Schedule name; defaults to the start of the prompt"`
	Cron        string `json:"cron" jsonschema:"Five-field cron expression (minute hour day month weekday)"`
	Prompt      string `json:"prompt" jsonschema:"Prompt for the agent each run starts"`
	Provider    string `json:"provider,omitempty" jsonschema:"Provider ID or provider/model; defaults to your own provider"`
	Model       string `json:"model,omitempty" jsonschema:"Optional model ID"`
	ModeID      string `json:"modeId,omitempty" jsonschema:"Optional session mode"`
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"Workspace ID; defaults to your own workspace"`
	Cwd         string `json:"cwd,omitempty" jsonschema:"Working directory; defaults to the workspace directory"`
	Paused      bool   `json:"paused,omitempty" jsonschema:"Create the schedule paused"`
}

type scheduleIDInput struct {
	ID string `json:"id" jsonschema:"Schedule ID"`
}

type updateScheduleInput struct {
	ID       string  `json:"id" jsonschema:"Schedule ID"`
	Name     *string `json:"name,omitempty" jsonschema:"New name"`
	Cron     *string `json:"cron,omitempty" jsonschema:"New five-field cron expression"`
	Prompt   *string `json:"prompt,omitempty" jsonschema:"New prompt"`
	Provider *string `json:"provider,omitempty" jsonschema:"New provider ID or provider/model"`
	Model    *string `json:"model,omitempty" jsonschema:"New model ID"`
	ModeID   *string `json:"modeId,omitempty" jsonschema:"New session mode"`
	Cwd      *string `json:"cwd,omitempty" jsonschema:"New working directory"`
}

type scheduleLogsInput struct {
	ID    string `json:"id" jsonschema:"Schedule ID"`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum runs to return (default 20)"`
}

func (s *Server) registerProviderTools(c *catalog) {
	const g = protocol.KajiToolGroupOrchestration
	ops := s.deps.Ops
	if ops == nil {
		return
	}
	find := func(ctx context.Context, id string) (protocol.ProviderSnapshotEntry, error) {
		for _, p := range ops.ProviderSnapshots(ctx) {
			if p.Provider == id {
				return p, nil
			}
		}
		return protocol.ProviderSnapshotEntry{}, fmt.Errorf("provider %q not found", id)
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_providers",
		Description: "List agent providers with their availability and default mode",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, _ struct{}) (*sdkmcp.CallToolResult, any, error) {
		var out []providerSummary
		for _, p := range ops.ProviderSnapshots(ctx) {
			out = append(out, providerSummary{Provider: p.Provider, Label: p.Label, Status: p.Status, Enabled: p.Enabled, DefaultModeID: p.DefaultModeID, Error: p.Error})
		}
		return jsonTextResult(out), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_models",
		Description: "List the models a provider offers, with thinking options",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in providerInput) (*sdkmcp.CallToolResult, any, error) {
		p, err := find(ctx, in.Provider)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"provider": p.Provider, "models": p.Models}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "inspect_provider",
		Description: "Return a provider's status, session modes and models",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in providerInput) (*sdkmcp.CallToolResult, any, error) {
		p, err := find(ctx, in.Provider)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(p), nil, nil
	})
}

func (s *Server) registerScheduleTools(c *catalog) {
	const g = protocol.KajiToolGroupSchedules
	ops := s.deps.Ops
	if ops == nil {
		return
	}
	get := func(id string) (protocol.Schedule, error) {
		list, err := ops.ListSchedules()
		if err != nil {
			return protocol.Schedule{}, err
		}
		for _, sc := range list {
			if sc.ID == id {
				return sc, nil
			}
		}
		return protocol.Schedule{}, fmt.Errorf("schedule %q not found", id)
	}
	setPaused := func(id string, paused bool) (*sdkmcp.CallToolResult, any, error) {
		sc, err := get(id)
		if err != nil {
			return nil, nil, err
		}
		sc.Paused = paused
		saved, err := ops.UpdateSchedule(sc)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "create_schedule",
		Description: "Create a cron schedule that starts a new agent with a prompt on every run",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createScheduleInput) (*sdkmcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.Prompt) == "" || strings.TrimSpace(in.Cron) == "" {
			return nil, nil, errors.New("cron and prompt are required")
		}
		provider, model := splitProviderModel(in.Provider, in.Model)
		sc := protocol.Schedule{
			Name:        strings.TrimSpace(in.Name),
			Cron:        strings.TrimSpace(in.Cron),
			Prompt:      in.Prompt,
			Provider:    provider,
			Model:       model,
			Mode:        in.ModeID,
			WorkspaceID: in.WorkspaceID,
			Cwd:         in.Cwd,
			Paused:      in.Paused,
		}
		if snap, ok := s.callerSnapshot(c); ok {
			if sc.WorkspaceID == "" {
				sc.WorkspaceID = snap.WorkspaceID
			}
			if sc.Provider == "" {
				sc.Provider = snap.Provider
			}
			if sc.Cwd == "" && sc.WorkspaceID == snap.WorkspaceID {
				sc.Cwd = snap.Cwd
			}
		}
		if sc.Cwd == "" && sc.WorkspaceID != "" {
			if ws, ok, err := s.st.GetWorkspace(sc.WorkspaceID); err == nil && ok {
				sc.Cwd = ws.Cwd
			}
		}
		if sc.Cwd == "" {
			return nil, nil, errors.New("cwd or workspaceId is required")
		}
		if sc.Provider == "" {
			return nil, nil, errors.New("provider is required")
		}
		if sc.Name == "" {
			sc.Name = deriveName(sc.Prompt)
		}
		saved, err := ops.CreateSchedule(sc)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_schedules",
		Description: "List cron schedules with their next and last runs",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, _ struct{}) (*sdkmcp.CallToolResult, any, error) {
		list, err := ops.ListSchedules()
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(list), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "inspect_schedule",
		Description: "Return one schedule and its recent runs",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleIDInput) (*sdkmcp.CallToolResult, any, error) {
		sc, err := get(in.ID)
		if err != nil {
			return nil, nil, err
		}
		runs, err := ops.ScheduleLogs(in.ID, 5)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"schedule": sc, "recentRuns": runs}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "update_schedule",
		Description: "Update a schedule's name, cadence, prompt or agent settings; omitted fields stay unchanged",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in updateScheduleInput) (*sdkmcp.CallToolResult, any, error) {
		sc, err := get(in.ID)
		if err != nil {
			return nil, nil, err
		}
		if in.Name != nil {
			sc.Name = strings.TrimSpace(*in.Name)
		}
		if in.Cron != nil {
			sc.Cron = strings.TrimSpace(*in.Cron)
		}
		if in.Prompt != nil {
			sc.Prompt = *in.Prompt
		}
		if in.Provider != nil {
			sc.Provider, sc.Model = splitProviderModel(*in.Provider, "")
		}
		if in.Model != nil {
			sc.Model = *in.Model
		}
		if in.ModeID != nil {
			sc.Mode = *in.ModeID
		}
		if in.Cwd != nil {
			sc.Cwd = *in.Cwd
		}
		saved, err := ops.UpdateSchedule(sc)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "pause_schedule",
		Description: "Pause a schedule so it stops running",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleIDInput) (*sdkmcp.CallToolResult, any, error) {
		return setPaused(in.ID, true)
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "resume_schedule",
		Description: "Resume a paused schedule",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleIDInput) (*sdkmcp.CallToolResult, any, error) {
		return setPaused(in.ID, false)
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "delete_schedule",
		Description: "Delete a schedule",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleIDInput) (*sdkmcp.CallToolResult, any, error) {
		if _, err := get(in.ID); err != nil {
			return nil, nil, err
		}
		if err := ops.DeleteSchedule(in.ID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"deleted": true, "id": in.ID}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "run_schedule_once",
		Description: "Run a schedule now, outside its cadence",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleIDInput) (*sdkmcp.CallToolResult, any, error) {
		run, err := ops.RunScheduleOnce(in.ID)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(run), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "schedule_logs",
		Description: "Return a schedule's recent runs, newest first",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleLogsInput) (*sdkmcp.CallToolResult, any, error) {
		limit := in.Limit
		if limit <= 0 {
			limit = 20
		}
		runs, err := ops.ScheduleLogs(in.ID, limit)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(runs), nil, nil
	})
}

func deriveName(prompt string) string {
	p := strings.TrimSpace(prompt)
	if nl := strings.IndexByte(p, '\n'); nl >= 0 {
		p = p[:nl]
	}
	if r := []rune(p); len(r) > 48 {
		return string(r[:48]) + "…"
	}
	return p
}
