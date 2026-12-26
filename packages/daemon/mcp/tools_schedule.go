//go:build !js

package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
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
	Name            string `json:"name,omitempty" jsonschema:"Schedule name; defaults to the start of the prompt"`
	Cron            string `json:"cron,omitempty" jsonschema:"Five-field cron expression (minute hour day month weekday); set exactly one of cron, every or at"`
	Every           string `json:"every,omitempty" jsonschema:"Fixed interval such as 30m, 2h or 1d; set exactly one of cron, every or at"`
	At              string `json:"at,omitempty" jsonschema:"Run once at this time: 09:00 (the next one), 2026-12-27 09:00, or 2h from now; set exactly one of cron, every or at"`
	Timezone        string `json:"timezone,omitempty" jsonschema:"IANA time zone for cron or at (default: daemon local time)"`
	Prompt          string `json:"prompt" jsonschema:"Prompt for the session each run starts"`
	Provider        string `json:"provider,omitempty" jsonschema:"Provider ID or provider/model; defaults to your own provider"`
	Model           string `json:"model,omitempty" jsonschema:"Optional model ID"`
	ModeID          string `json:"modeId,omitempty" jsonschema:"Optional session mode"`
	Thinking        string `json:"thinking,omitempty" jsonschema:"Optional thinking option ID"`
	Profile         string `json:"profile,omitempty" jsonschema:"Session profile, by name or ID, each run's session starts from: its instructions and MCP servers, and its provider, model and mode where you leave them out"`
	WorkspaceID     string `json:"workspaceId,omitempty" jsonschema:"Workspace ID; defaults to your own workspace"`
	Cwd             string `json:"cwd,omitempty" jsonschema:"Working directory; defaults to the workspace directory"`
	Isolation       string `json:"isolation,omitempty" jsonschema:"local or worktree to create a fresh workspace per run"`
	ArchiveOnFinish bool   `json:"archiveOnFinish,omitempty" jsonschema:"Archive each run's session and workspace when it ends"`
	MaxRuns         int    `json:"maxRuns,omitempty" jsonschema:"Complete the schedule after this many runs"`
	ExpiresIn       string `json:"expiresIn,omitempty" jsonschema:"Complete the schedule after this duration (e.g. 7d)"`
	Until           string `json:"until,omitempty" jsonschema:"Complete the schedule once a run's session finds this condition to hold (e.g. 'the release is live')"`
	TimeLimit       string `json:"timeLimit,omitempty" jsonschema:"Stop a run that takes longer than this (e.g. 45m); no limit by default"`
	Paused          bool   `json:"paused,omitempty" jsonschema:"Create the schedule paused"`
	RunNow          bool   `json:"runNow,omitempty" jsonschema:"Fire one run immediately"`
	PreRun          string `json:"preRun,omitempty" jsonschema:"Shell command run in the working directory before each run, with the run context as JSON on stdin: exit 0 starts the session, exit 2 skips the run, anything else fails it"`
	PreRunTimeout   string `json:"preRunTimeout,omitempty" jsonschema:"Kill the pre-run command and fail the run after this long (e.g. 2m); no timeout by default"`
	Silent          *bool  `json:"silent,omitempty" jsonschema:"Successful runs do not notify; the run's session calls schedule_notify when the user must look. Defaults to true when preRun is set"`
}

type createHeartbeatInput struct {
	Cron          string `json:"cron,omitempty" jsonschema:"Five-field cron expression (e.g. '0 9 * * 1-5'); set exactly one of cron, every or at"`
	Every         string `json:"every,omitempty" jsonschema:"Fixed interval such as 30m, 2h or 1d; set exactly one of cron, every or at"`
	At            string `json:"at,omitempty" jsonschema:"Send the prompt once at this time: 09:00 (the next one), 2026-12-27 09:00, or 2h from now; set exactly one of cron, every or at"`
	Timezone      string `json:"timezone,omitempty" jsonschema:"IANA time zone for cron or at (default: daemon local time)"`
	SessionID     string `json:"sessionId,omitempty" jsonschema:"Session that receives the recurring prompt; defaults to your own session"`
	Prompt        string `json:"prompt" jsonschema:"Prompt sent to the session on each heartbeat"`
	Name          string `json:"name,omitempty" jsonschema:"Optional heartbeat name"`
	MaxRuns       int    `json:"maxRuns,omitempty" jsonschema:"Complete the heartbeat after this many runs"`
	ExpiresIn     string `json:"expiresIn,omitempty" jsonschema:"Complete the heartbeat after this duration (e.g. 2h)"`
	Until         string `json:"until,omitempty" jsonschema:"Complete the heartbeat once the session finds this condition to hold (e.g. 'the release is live')"`
	PreRun        string `json:"preRun,omitempty" jsonschema:"Shell command run in the session's working directory before each heartbeat, with the run context as JSON on stdin: exit 0 sends the prompt, exit 2 skips the run, anything else fails it"`
	PreRunTimeout string `json:"preRunTimeout,omitempty" jsonschema:"Kill the pre-run command and fail the run after this long (e.g. 2m); no timeout by default"`
	Silent        *bool  `json:"silent,omitempty" jsonschema:"Successful heartbeats do not notify; the session calls schedule_notify when the user must look. Defaults to true when preRun is set"`
}

type deleteHeartbeatInput struct {
	ID        string `json:"id" jsonschema:"Heartbeat schedule ID"`
	SessionID string `json:"sessionId,omitempty" jsonschema:"Session that owns the heartbeat; defaults to your own session"`
}

type scheduleCadenceInput struct {
	Cron     string
	Every    string
	At       string
	Timezone string
}

type scheduleIDInput struct {
	ID string `json:"id" jsonschema:"Schedule ID"`
}

type updateScheduleInput struct {
	ID            string  `json:"id" jsonschema:"Schedule ID"`
	Name          *string `json:"name,omitempty" jsonschema:"New name"`
	Cron          *string `json:"cron,omitempty" jsonschema:"New five-field cron expression; replaces the cadence"`
	Every         *string `json:"every,omitempty" jsonschema:"New fixed interval such as 30m, 2h or 1d; replaces the cadence"`
	At            *string `json:"at,omitempty" jsonschema:"New single time such as 09:00, 2026-12-27 09:00 or 2h from now; replaces the cadence"`
	Timezone      *string `json:"timezone,omitempty" jsonschema:"IANA time zone for a new cron expression or time"`
	Prompt        *string `json:"prompt,omitempty" jsonschema:"New prompt"`
	Provider      *string `json:"provider,omitempty" jsonschema:"New provider ID or provider/model"`
	Model         *string `json:"model,omitempty" jsonschema:"New model ID"`
	ModeID        *string `json:"modeId,omitempty" jsonschema:"New session mode"`
	Cwd           *string `json:"cwd,omitempty" jsonschema:"New working directory"`
	MaxRuns       *int    `json:"maxRuns,omitempty" jsonschema:"New run limit (0 clears it)"`
	ExpiresIn     *string `json:"expiresIn,omitempty" jsonschema:"New time to live from now; 'none' clears it"`
	Until         *string `json:"until,omitempty" jsonschema:"New condition the schedule ends on; empty clears it"`
	TimeLimit     *string `json:"timeLimit,omitempty" jsonschema:"New time limit of each run (e.g. 45m); 'none' clears it"`
	PreRun        *string `json:"preRun,omitempty" jsonschema:"New pre-run gate command; empty removes the gate"`
	PreRunTimeout *string `json:"preRunTimeout,omitempty" jsonschema:"New pre-run timeout (e.g. 2m); 'none' clears it"`
	Silent        *bool   `json:"silent,omitempty" jsonschema:"Whether successful runs stay silent"`
}

type scheduleNotifyInput struct {
	Message string `json:"message" jsonschema:"What the user should look at and why"`
}

// applyCadence sets EveryMs/Cron/At/Timezone from tool input; exactly one of cron, every or at is required unless allowEmpty.
func applyCadence(sc *protocol.Schedule, in scheduleCadenceInput, allowEmpty bool) error {
	cronExpr, every, at := strings.TrimSpace(in.Cron), strings.TrimSpace(in.Every), strings.TrimSpace(in.At)
	switch {
	case cronExpr != "" && every != "" || at != "" && cronExpr+every != "":
		return errors.New("set only one of cron, every or at")
	case at != "":
		loc := time.Local
		if tz := strings.TrimSpace(in.Timezone); tz != "" {
			l, err := time.LoadLocation(tz)
			if err != nil {
				return fmt.Errorf("invalid timezone %q: %w", tz, err)
			}
			loc = l
		}
		t, err := protocol.ParseRunTime(at, time.Now(), loc)
		if err != nil {
			return err
		}
		sc.At, sc.EveryMs, sc.Cron, sc.Timezone = &t, 0, "", ""
	case every != "":
		d, err := protocol.ParseEveryDuration(every)
		if err != nil {
			return err
		}
		if strings.TrimSpace(in.Timezone) != "" {
			return errors.New("timezone can only be used with cron or at")
		}
		sc.EveryMs, sc.Cron, sc.Timezone, sc.At = d.Milliseconds(), "", "", nil
	case cronExpr != "":
		sc.EveryMs, sc.Cron, sc.Timezone, sc.At = 0, cronExpr, strings.TrimSpace(in.Timezone), nil
	case !allowEmpty:
		return errors.New("cron, every or at is required")
	case strings.TrimSpace(in.Timezone) != "":
		return errors.New("timezone can only be used with cron or at")
	}
	return nil
}

// applyTimeLimit sets how long a run may take from tool input; "none" clears it.
func applyTimeLimit(sc *protocol.Schedule, raw string) error {
	switch raw = strings.TrimSpace(raw); raw {
	case "":
		return nil
	case "none":
		sc.TimeLimitMinutes = 0
		return nil
	}
	minutes, err := protocol.ParseTimeLimit(raw)
	if err == nil {
		sc.TimeLimitMinutes = minutes
	}
	return err
}

func expiresFromNow(raw string) (*time.Time, error) {
	d, err := protocol.ParseEveryDuration(raw)
	if err != nil {
		return nil, err
	}
	t := time.Now().UTC().Add(d)
	return &t, nil
}

// applyPreRun sets the schedule's pre-run gate: a command (empty removes the gate) and a timeout such as 2m ("none" clears it). A nil argument leaves that part unchanged.
func applyPreRun(sc *protocol.Schedule, command, timeout *string) error {
	if command != nil {
		if strings.TrimSpace(*command) == "" {
			sc.PreRun = nil
		} else {
			hook := protocol.ScheduleHook{Command: strings.TrimSpace(*command)}
			if sc.PreRun != nil {
				hook.TimeoutMs = sc.PreRun.TimeoutMs
			}
			sc.PreRun = &hook
		}
	}
	if timeout == nil || strings.TrimSpace(*timeout) == "" {
		return nil
	}
	if sc.PreRun == nil {
		return errors.New("preRunTimeout needs a preRun command")
	}
	if strings.TrimSpace(*timeout) == "none" {
		sc.PreRun.TimeoutMs = 0
		return nil
	}
	d, err := protocol.ParseEveryDuration(*timeout)
	if err != nil {
		return fmt.Errorf("preRunTimeout: %w", err)
	}
	sc.PreRun.TimeoutMs = int(d.Milliseconds())
	return nil
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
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
		Description: "Create a schedule that starts a new session with a prompt on a cron or interval cadence, or once at a time; an optional pre-run command decides whether each run starts",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createScheduleInput) (*sdkmcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.Prompt) == "" {
			return nil, nil, errors.New("prompt is required")
		}
		provider, model := splitProviderModel(in.Provider, in.Model)
		mode := in.ModeID
		profile := strings.TrimSpace(in.Profile)
		if profile != "" {
			if s.deps.Profiles == nil {
				return nil, nil, errors.New("session profiles unavailable")
			}
			p, err := s.deps.Profiles.Find(profile)
			if err != nil {
				return nil, nil, err
			}
			profile = p.ID
			// The ceiling of an outside client also holds for the mode of a profile.
			if mode == "" && c.principal != nil {
				mode = p.Mode
			}
		}
		mode, err := c.clampMode(mode)
		if err != nil {
			return nil, nil, err
		}
		sc := protocol.Schedule{
			Name:            strings.TrimSpace(in.Name),
			Prompt:          in.Prompt,
			Provider:        provider,
			Model:           model,
			Mode:            mode,
			ThinkingOption:  in.Thinking,
			WorkspaceID:     in.WorkspaceID,
			Cwd:             in.Cwd,
			Isolation:       in.Isolation,
			ArchiveOnFinish: in.ArchiveOnFinish,
			MaxRuns:         in.MaxRuns,
			Until:           in.Until,
			ProfileID:       profile,
			Paused:          in.Paused,
		}
		if err := applyCadence(&sc, scheduleCadenceInput{Cron: in.Cron, Every: in.Every, At: in.At, Timezone: in.Timezone}, false); err != nil {
			return nil, nil, err
		}
		if err := applyTimeLimit(&sc, in.TimeLimit); err != nil {
			return nil, nil, err
		}
		if err := applyPreRun(&sc, &in.PreRun, &in.PreRunTimeout); err != nil {
			return nil, nil, err
		}
		// A gated schedule is a check: it stays silent unless asked otherwise.
		sc.Silent = sc.PreRun != nil
		if in.Silent != nil {
			sc.Silent = *in.Silent
		}
		if in.ExpiresIn != "" {
			exp, err := expiresFromNow(in.ExpiresIn)
			if err != nil {
				return nil, nil, err
			}
			sc.ExpiresAt = exp
		}
		if snap, ok := s.callerSnapshot(c); ok {
			if sc.WorkspaceID == "" {
				sc.WorkspaceID = snap.WorkspaceID
			}
			if sc.Provider == "" && sc.ProfileID == "" {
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
		if sc.Provider == "" && sc.ProfileID == "" {
			return nil, nil, errors.New("provider or profile is required")
		}
		if sc.Name == "" {
			sc.Name = deriveName(sc.Prompt)
		}
		saved, err := ops.CreateSchedule(sc)
		if err != nil {
			return nil, nil, err
		}
		if in.RunNow {
			if _, err := ops.RunScheduleOnce(saved.ID); err != nil {
				return nil, nil, err
			}
		}
		return jsonTextResult(saved), nil, nil
	})

	callerOr := func(sessionID string) (string, error) {
		if id := strings.TrimSpace(sessionID); id != "" {
			return id, nil
		}
		if c.caller != "" {
			return c.caller, nil
		}
		return "", fmt.Errorf("sessionId is required: %w", errCallerOnly)
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "create_heartbeat",
		Description: "Create a recurring heartbeat that sends an existing session (by default yourself) a prompt on a cron or interval cadence, or once at a time",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createHeartbeatInput) (*sdkmcp.CallToolResult, any, error) {
		target, err := callerOr(in.SessionID)
		if err != nil {
			return nil, nil, err
		}
		sc := protocol.Schedule{Name: strings.TrimSpace(in.Name), Prompt: in.Prompt, TargetSessionID: target, MaxRuns: in.MaxRuns, Until: in.Until}
		if sc.Name == "" {
			sc.Name = "Heartbeat"
		}
		if err := applyCadence(&sc, scheduleCadenceInput{Cron: in.Cron, Every: in.Every, At: in.At, Timezone: in.Timezone}, false); err != nil {
			return nil, nil, err
		}
		if err := applyPreRun(&sc, &in.PreRun, &in.PreRunTimeout); err != nil {
			return nil, nil, err
		}
		sc.Silent = sc.PreRun != nil
		if in.Silent != nil {
			sc.Silent = *in.Silent
		}
		if in.ExpiresIn != "" {
			exp, err := expiresFromNow(in.ExpiresIn)
			if err != nil {
				return nil, nil, err
			}
			sc.ExpiresAt = exp
		}
		saved, err := ops.CreateSchedule(sc)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "delete_heartbeat",
		Description: "Delete one of a session's heartbeats (by default one of yours)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in deleteHeartbeatInput) (*sdkmcp.CallToolResult, any, error) {
		owner, err := callerOr(in.SessionID)
		if err != nil {
			return nil, nil, err
		}
		sc, err := get(in.ID)
		if err != nil {
			return nil, nil, err
		}
		if !sc.TargetsSession() || sc.TargetSessionID != owner {
			return nil, nil, fmt.Errorf("heartbeat %s does not belong to session %s", in.ID, owner)
		}
		if err := ops.DeleteSchedule(in.ID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"deleted": true, "id": in.ID}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_schedules",
		Description: "List schedules and heartbeats with their next and last runs",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, _ struct{}) (*sdkmcp.CallToolResult, any, error) {
		list, err := ops.ListSchedules()
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(list), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "inspect_schedule",
		Description: "Return one schedule, its recent runs and, for a schedule with a webhook trigger, the endpoint senders post to (its signing secret is never returned)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleIDInput) (*sdkmcp.CallToolResult, any, error) {
		sc, err := get(in.ID)
		if err != nil {
			return nil, nil, err
		}
		runs, err := ops.ScheduleLogs(in.ID, 5)
		if err != nil {
			return nil, nil, err
		}
		out := map[string]any{"schedule": sc, "recentRuns": runs}
		if sc.Webhook != nil {
			ep, ok, err := ops.ScheduleWebhookEndpoint(sc.ID)
			if err != nil {
				return nil, nil, err
			}
			if ok {
				out["webhookEndpoint"] = ep
			}
		}
		return jsonTextResult(out), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "update_schedule",
		Description: "Update a schedule's name, cadence, prompt, pre-run gate, silence or session settings; omitted fields stay unchanged",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in updateScheduleInput) (*sdkmcp.CallToolResult, any, error) {
		sc, err := get(in.ID)
		if err != nil {
			return nil, nil, err
		}
		if in.Name != nil {
			sc.Name = strings.TrimSpace(*in.Name)
		}
		if err := applyCadence(&sc, scheduleCadenceInput{Cron: derefString(in.Cron), Every: derefString(in.Every), At: derefString(in.At), Timezone: derefString(in.Timezone)}, true); err != nil {
			return nil, nil, err
		}
		if err := applyTimeLimit(&sc, derefString(in.TimeLimit)); err != nil {
			return nil, nil, err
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
		if c.principal != nil {
			// An outside client may not leave or put a schedule above its own session mode ceiling.
			mode := sc.Mode
			if mode == "" && sc.ProfileID != "" && s.deps.Profiles != nil {
				// The profile would give its mode at the run.
				if p, err := s.deps.Profiles.Find(sc.ProfileID); err == nil {
					mode = p.Mode
				}
			}
			mode, err := c.clampMode(mode)
			if err != nil {
				return nil, nil, err
			}
			sc.Mode = mode
		}
		if in.Cwd != nil {
			sc.Cwd = *in.Cwd
		}
		if in.MaxRuns != nil {
			if *in.MaxRuns < 0 {
				return nil, nil, errors.New("maxRuns must not be negative")
			}
			sc.MaxRuns = *in.MaxRuns
		}
		switch strings.TrimSpace(derefString(in.ExpiresIn)) {
		case "":
		case "none":
			sc.ExpiresAt = nil
		default:
			exp, err := expiresFromNow(*in.ExpiresIn)
			if err != nil {
				return nil, nil, err
			}
			sc.ExpiresAt = exp
		}
		if in.Until != nil {
			sc.Until = *in.Until
		}
		if err := applyPreRun(&sc, in.PreRun, in.PreRunTimeout); err != nil {
			return nil, nil, err
		}
		if in.Silent != nil {
			sc.Silent = *in.Silent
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
		Name:        "schedule_notify",
		Description: "From inside a scheduled run, ask for the user's attention with a short message. Silent schedules notify the user only through this tool",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in scheduleNotifyInput) (*sdkmcp.CallToolResult, any, error) {
		if c.caller == "" {
			return nil, nil, errors.New("schedule_notify must be called by the session of a scheduled run")
		}
		run, err := ops.NotifyScheduleRun(c.caller, in.Message)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"notified": true, "scheduleId": run.ScheduleID, "runId": run.ID}), nil, nil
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
