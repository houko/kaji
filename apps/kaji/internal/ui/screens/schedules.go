package screens

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Cadence presets mirror Paseo's schedule-cadence-options; "custom" edits the cron expression and "interval" a fixed duration. The month-end preset relies on the daemon running a monthly day past a short month's end on its last day (protocol.MonthlyCron).
const (
	presetCustomCron = "custom"
	presetInterval   = "interval"
	presetOnce       = "once"
	targetNewSession = "new-session"
	targetSession    = "session"
)

var cadencePresets = []struct {
	id, cron string
	label    func(*core.Scope) string
}{
	{"every-minute", "* * * * *", locales.SchedulesPresetEveryMinute},
	{"every-hour", "0 * * * *", locales.SchedulesPresetEveryHour},
	{"daily-9", "0 9 * * *", locales.SchedulesPresetDaily9},
	{"weekdays-9", "0 9 * * 1-5", locales.SchedulesPresetWeekdays9},
	{"mondays-9", "0 9 * * 1", locales.SchedulesPresetMondays9},
	{"monthly-1-9", "0 9 1 * *", locales.SchedulesPresetMonthly1},
	{"month-end-9", "0 9 31 * *", locales.SchedulesPresetMonthEnd},
}

// scheduleForm holds the shared create/edit dialog state.
type scheduleForm struct {
	editingID *core.Signal[string]
	name      *core.Signal[string]
	prompt    *core.Signal[string]
	preset    *core.Signal[string]
	cron      *core.Signal[string]
	interval  *core.Signal[string]
	// at is the time of a one-time schedule as the date picker has it: its clock reading, in UTC.
	at        *core.Signal[time.Time]
	timezone  *core.Signal[string]
	target    *core.Signal[string]
	sessionID *core.Signal[string]
	// profile is the session profile new sessions start from; empty means the provider, model, mode and thinking level below.
	profile  *core.Signal[string]
	provider *core.Signal[string]
	model    *core.Signal[string]
	mode     *core.Signal[string]
	thinking *core.Signal[string]
	maxRuns  *core.Signal[string]
	// until is the condition the schedule ends on; empty means none.
	until *core.Signal[string]
	// timeLimit is a duration such as 45m; empty means no limit.
	timeLimit *core.Signal[string]
	isolation *core.Signal[string]
	archive   *core.Signal[bool]
	preRun    *core.Signal[string]
	// preRunTimeout is a duration such as 2m; empty means no timeout.
	preRunTimeout *core.Signal[string]
	silent        *core.Signal[bool]
	// silentTouched stops a new schedule's Silent switch from following its pre-run command once the user set it.
	silentTouched *core.Signal[bool]
	triggerForm
}

func newScheduleForm(cx *core.Scope) *scheduleForm {
	return &scheduleForm{
		editingID: core.NewSignal(cx, ""),
		name:      core.NewSignal(cx, ""),
		prompt:    core.NewSignal(cx, ""),
		preset:    core.NewSignal(cx, "weekdays-9"),
		cron:      core.NewSignal(cx, "0 9 * * 1-5"),
		interval:  core.NewSignal(cx, "30m"),
		at:        core.NewSignal(cx, nextHour()),
		timezone:  core.NewSignal(cx, ""),
		target:    core.NewSignal(cx, targetNewSession),
		sessionID: core.NewSignal(cx, ""),
		profile:   core.NewSignal(cx, ""),
		provider:  core.NewSignal(cx, ""),
		model:     core.NewSignal(cx, ""),
		mode:      core.NewSignal(cx, ""),
		thinking:  core.NewSignal(cx, ""),
		maxRuns:   core.NewSignal(cx, ""),
		until:     core.NewSignal(cx, ""),
		timeLimit: core.NewSignal(cx, ""),
		isolation: core.NewSignal(cx, protocol.ScheduleIsolationNone),
		archive:   core.NewSignal(cx, false),

		preRun:        core.NewSignal(cx, ""),
		preRunTimeout: core.NewSignal(cx, ""),
		silent:        core.NewSignal(cx, false),
		silentTouched: core.NewSignal(cx, false),
		triggerForm:   newTriggerForm(cx),
	}
}

// clockReading is what the clock shows at t in from, as the same reading in to.
func clockReading(t time.Time, from, to *time.Location) time.Time {
	t = t.In(from)
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, to)
}

// nextHour is the start of the next hour as the date picker has it.
func nextHour() time.Time {
	return clockReading(time.Now().Add(time.Hour), time.Local, time.UTC).Truncate(time.Hour)
}

func (f *scheduleForm) reset(defaultProvider string) {
	f.editingID.Set("")
	f.name.Set("")
	f.prompt.Set("")
	f.preset.Set("weekdays-9")
	f.cron.Set("0 9 * * 1-5")
	f.interval.Set("30m")
	f.at.Set(nextHour())
	f.timezone.Set("")
	f.target.Set(targetNewSession)
	f.sessionID.Set("")
	f.profile.Set("")
	f.provider.Set(defaultProvider)
	f.model.Set("")
	f.mode.Set("")
	f.thinking.Set("")
	f.maxRuns.Set("")
	f.until.Set("")
	f.timeLimit.Set("")
	f.isolation.Set(protocol.ScheduleIsolationNone)
	f.archive.Set(false)
	f.preRun.Set("")
	f.preRunTimeout.Set("")
	f.silent.Set(false)
	f.silentTouched.Set(false)
	f.resetTriggers()
}

// setPreRun edits the pre-run command; a new schedule with a command is a check, so it turns silent until the user sets the switch.
func (f *scheduleForm) setPreRun(v string) {
	f.preRun.Set(v)
	if f.editingID.GetUntracked() == "" && !f.silentTouched.GetUntracked() {
		f.silent.Set(strings.TrimSpace(v) != "")
	}
}

func (f *scheduleForm) setSilent(v bool) {
	f.silent.Set(v)
	f.silentTouched.Set(true)
}

func (f *scheduleForm) load(sc protocol.Schedule) {
	f.editingID.Set(sc.ID)
	f.name.Set(sc.Name)
	f.prompt.Set(sc.Prompt)
	f.timezone.Set(sc.Timezone)
	f.cron.Set(sc.Cron)
	f.at.Set(nextHour())
	switch {
	case sc.At != nil:
		f.preset.Set(presetOnce)
		f.at.Set(clockReading(*sc.At, time.Local, time.UTC))
	case sc.EventOnly():
		f.preset.Set(presetEventOnly)
	case sc.EveryMs > 0:
		f.preset.Set(presetInterval)
		f.interval.Set(protocol.FormatEveryDuration(sc.Every()))
	default:
		f.preset.Set(presetCustomCron)
		for _, p := range cadencePresets {
			if p.cron == strings.TrimSpace(sc.Cron) {
				f.preset.Set(p.id)
			}
		}
	}
	if sc.TargetsSession() {
		f.target.Set(targetSession)
		f.sessionID.Set(sc.TargetSessionID)
	} else {
		f.target.Set(targetNewSession)
		f.sessionID.Set("")
	}
	f.profile.Set(sc.ProfileID)
	f.provider.Set(sc.Provider)
	f.model.Set(sc.Model)
	f.mode.Set(sc.Mode)
	f.thinking.Set(sc.ThinkingOption)
	if sc.MaxRuns > 0 {
		f.maxRuns.Set(strconv.Itoa(sc.MaxRuns))
	} else {
		f.maxRuns.Set("")
	}
	f.until.Set(sc.Until)
	f.timeLimit.Set("")
	if sc.TimeLimitMinutes > 0 {
		f.timeLimit.Set(protocol.FormatEveryDuration(sc.TimeLimit()))
	}
	f.isolation.Set(sc.Isolation)
	f.archive.Set(sc.ArchiveOnFinish)
	f.preRun.Set("")
	f.preRunTimeout.Set("")
	if sc.PreRun != nil {
		f.preRun.Set(sc.PreRun.Command)
		if sc.PreRun.TimeoutMs > 0 {
			f.preRunTimeout.Set(protocol.FormatEveryDuration(time.Duration(sc.PreRun.TimeoutMs) * time.Millisecond))
		}
	}
	f.silent.Set(sc.Silent)
	f.silentTouched.Set(true)
	f.loadTriggers(sc)
}

// apply writes the form onto base (the edited schedule, or a new one) and validates what the daemon would otherwise reject late.
func (f *scheduleForm) apply(base protocol.Schedule, maxRunsLabel, timeLimitLabel, preRunTimeoutLabel, sessionRequired, webhookMaxRunsLabel string, triggerRequired error) (protocol.Schedule, error) {
	sc := base
	sc.At = nil
	sc.Name = strings.TrimSpace(f.name.GetUntracked())
	sc.Prompt = strings.TrimSpace(f.prompt.GetUntracked())
	once := f.preset.GetUntracked() == presetOnce
	switch preset := f.preset.GetUntracked(); preset {
	case presetOnce:
		at := clockReading(f.at.GetUntracked(), time.UTC, time.Local)
		// The picker has no seconds, so an unchanged time stays the one the schedule has.
		if base.At != nil && base.At.Truncate(time.Minute).Equal(at) {
			at = *base.At
		}
		sc.At, sc.EveryMs, sc.Cron, sc.Timezone = &at, 0, "", ""
	case presetInterval:
		d, err := protocol.ParseEveryDuration(f.interval.GetUntracked())
		if err != nil {
			return sc, err
		}
		sc.EveryMs, sc.Cron, sc.Timezone = d.Milliseconds(), "", ""
	case presetCustomCron:
		sc.EveryMs, sc.Cron = 0, strings.TrimSpace(f.cron.GetUntracked())
		sc.Timezone = strings.TrimSpace(f.timezone.GetUntracked())
	case presetEventOnly:
		sc.EveryMs, sc.Cron, sc.Timezone = 0, "", ""
	default:
		sc.EveryMs = 0
		for _, p := range cadencePresets {
			if p.id == preset {
				sc.Cron = p.cron
			}
		}
		sc.Timezone = strings.TrimSpace(f.timezone.GetUntracked())
	}
	if f.target.GetUntracked() == targetSession {
		// An empty target would silently save a new-session schedule instead of a heartbeat.
		if strings.TrimSpace(f.sessionID.GetUntracked()) == "" {
			return sc, errors.New(sessionRequired)
		}
		sc.TargetSessionID = f.sessionID.GetUntracked()
		sc.Isolation = protocol.ScheduleIsolationNone
		sc.ArchiveOnFinish = false
	} else {
		sc.TargetSessionID = ""
		sc.IsHeartbeat = false
		if profile := f.profile.GetUntracked(); profile != sc.ProfileID {
			// The profile gives the rest at each run; what a command set beside it stays until another one is chosen.
			sc.ProfileID, sc.Provider, sc.Model, sc.Mode, sc.ThinkingOption = profile, "", "", "", ""
		}
		if sc.ProfileID == "" {
			sc.Provider = f.provider.GetUntracked()
			sc.Model = f.model.GetUntracked()
			sc.Mode = f.mode.GetUntracked()
			sc.ThinkingOption = f.thinking.GetUntracked()
		}
		sc.Isolation = f.isolation.GetUntracked()
		sc.ArchiveOnFinish = f.archive.GetUntracked()
	}
	sc.MaxRuns = 0
	if raw := strings.TrimSpace(f.maxRuns.GetUntracked()); raw != "" && !once {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return sc, fmt.Errorf("%s: %q", maxRunsLabel, raw)
		}
		sc.MaxRuns = n
	}
	sc.Until = ""
	if !once {
		sc.Until = strings.TrimSpace(f.until.GetUntracked())
	}
	sc.TimeLimitMinutes = 0
	if raw := strings.TrimSpace(f.timeLimit.GetUntracked()); raw != "" {
		minutes, err := protocol.ParseTimeLimit(raw)
		if err != nil {
			return sc, fmt.Errorf("%s: %q (45m, 2h)", timeLimitLabel, raw)
		}
		sc.TimeLimitMinutes = minutes
	}
	sc.PreRun = nil
	if cmd := strings.TrimSpace(f.preRun.GetUntracked()); cmd != "" {
		sc.PreRun = &protocol.ScheduleHook{Command: cmd}
		if raw := strings.TrimSpace(f.preRunTimeout.GetUntracked()); raw != "" {
			d, err := protocol.ParseEveryDuration(raw)
			if err != nil {
				return sc, fmt.Errorf("%s: %q", preRunTimeoutLabel, raw)
			}
			sc.PreRun.TimeoutMs = int(d.Milliseconds())
		}
	}
	sc.Silent = f.silent.GetUntracked()
	if once {
		sc.Webhook, sc.PRTrigger = nil, nil
		return sc, nil
	}
	if err := f.applyTriggers(&sc, webhookMaxRunsLabel); err != nil {
		return sc, err
	}
	if sc.EventOnly() && !sc.HasTrigger() {
		return sc, triggerRequired
	}
	return sc, nil
}

func scheduleProvider(app *state.AppState, id string) (protocol.ProviderSnapshotEntry, bool) {
	for _, p := range app.Providers.Get() {
		if p.Provider == id {
			return p, true
		}
	}
	return protocol.ProviderSnapshotEntry{}, false
}

func defaultScheduleProvider(app *state.AppState) string {
	for _, p := range app.Providers.GetUntracked() {
		if p.Enabled && p.Status == protocol.ProviderStatusReady {
			return p.Provider
		}
	}
	return "demo"
}

// formControl wraps a form control at the fixed width the screen's rows use.
func formControl(child core.Node) core.Node {
	return motion.Under{Width: 280, Node: child}
}

// schedulesTab is Automations' Schedules tab, its actions and its body: scheduled sessions and heartbeats with cron or interval cadence, new-session or existing-session targets, run limits and run history.
func schedulesTab(cx *core.Scope, app *state.AppState) (actions, body core.Node) {
	showForm := core.NewSignal(cx, false)
	form := newScheduleForm(cx)
	var studioDraft *protocol.Schedule
	host := app.ActiveHostID.GetUntracked()
	if draft := app.StudioScheduleDraft; draft != nil {
		app.StudioScheduleDraft = nil
		if host == app.StudioScheduleHost {
			studioDraft = draft
			form.load(*draft)
			showForm.Set(true)
		}
	}

	openCreate := func() {
		studioDraft = nil
		form.reset(defaultScheduleProvider(app))
		showForm.Set(true)
	}
	openEdit := func(sc protocol.Schedule) {
		studioDraft = nil
		form.load(sc)
		form.loadEndpoint(app, sc)
		showForm.Set(true)
	}

	submit := func() {
		cl := app.Client()
		if cl == nil {
			return
		}
		editingID := form.editingID.GetUntracked()
		base := protocol.Schedule{}
		if editingID != "" {
			for _, s := range app.Schedules.GetUntracked() {
				if s.ID == editingID {
					base = s
				}
			}
		} else if studioDraft != nil {
			valid := host == app.ActiveHostID.GetUntracked() && slices.ContainsFunc(app.Workspaces.GetUntracked(), func(ws protocol.Workspace) bool {
				return !ws.Archived && ws.ID == studioDraft.WorkspaceID && ws.Cwd == studioDraft.Cwd
			})
			if !valid {
				app.NotifyError(locales.StudioPlanConflict(cx))
				return
			}
			base = *studioDraft
		} else if ws := app.SelectedWorkspace(); ws != nil {
			base.Cwd = ws.Cwd
			base.WorkspaceID = ws.ID
		}
		sc, err := form.apply(base, locales.SchedulesMaxRuns(cx), locales.SchedulesTimeLimit(cx), locales.SchedulesPreRunTimeout(cx), locales.SchedulesSessionRequired(cx), locales.SchedulesWebhookMaxRuns(cx), errNoTrigger(cx))
		if err != nil {
			app.NotifyError(err.Error())
			return
		}
		if sc.Name == "" || sc.Prompt == "" {
			app.NotifyError(locales.SchedulesRequired(cx))
			return
		}
		// A webhook without an endpoint yet (a new schedule, or one the webhook was just turned on for) only gets its address and one-time secret from this save, and one for another sender may get another secret.
		newWebhook := sc.Webhook != nil && (sc.Webhook.EndpointID == "" || base.Webhook != nil && base.Webhook.Preset != sc.Webhook.Preset)
		var senderSecret string
		if sc.Webhook != nil && protocol.WebhookSenderSecret(sc.Webhook.Preset) {
			senderSecret = strings.TrimSpace(form.senderSecret.GetUntracked())
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var saved protocol.Schedule
			if editingID != "" {
				saved, err = cl.UpdateSchedule(ctx, sc)
			} else {
				saved, err = cl.CreateSchedule(ctx, sc)
			}
			if err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			var secretErr error
			if senderSecret != "" && saved.Webhook != nil {
				secretErr = cl.SetWebhookSecret(ctx, saved.Webhook.EndpointID, senderSecret)
			}
			app.Scope.Post(func() {
				if secretErr != nil {
					app.NotifyError(secretErr.Error())
				}
				if (newWebhook || secretErr != nil) && saved.Webhook != nil {
					// The dialog stays open on the saved schedule to show them.
					openEdit(saved)
					return
				}
				showForm.Set(false)
				form.reset(defaultScheduleProvider(app))
			})
			app.RefreshAll()
		}()
	}

	triggerRows := form.triggerRows(app)
	selectedProvider := func() protocol.ProviderSnapshotEntry {
		p, _ := scheduleProvider(app, form.provider.Get())
		return p
	}
	selectedModel := func() protocol.AgentModelDefinition {
		for _, m := range selectedProvider().Models {
			if m.ID == form.model.Get() {
				return m
			}
		}
		return protocol.AgentModelDefinition{}
	}
	isNewSession := func() bool { return form.target.Get() == targetNewSession }

	formView := func(cx *core.Scope) core.Node {
		rowNodes := map[string]func(cx *core.Scope) core.Node{
			"name": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.ProjectsName(cx) },
					Control:   formControl(motion.Input{TestID: "sched-name", Value: form.name.Get, OnChange: form.name.Set, PlaceholderFunc: func() string { return locales.SchedulesNamePlaceholder(cx) }, LabelFunc: func() string { return locales.ProjectsName(cx) }}),
				}
			},
			"target": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesTarget(cx) },
					Control: formControl(motion.Select[string]{
						TestID: "sched-target",
						Options: []ui.Option[string]{
							{Value: targetNewSession, LabelFunc: func() string { return locales.SchedulesTargetNewSession(cx) }},
							{Value: targetSession, LabelFunc: func() string { return locales.SchedulesTargetExistingSession(cx) }},
						},
						Value:     form.target.Get,
						OnChange:  form.target.Set,
						LabelFunc: func() string { return locales.SchedulesTarget(cx) },
						Style:     core.Style{Width: core.Pct(100)},
					}),
				}
			},
			"session": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesSession(cx) },
					Control: formControl(motion.Select[string]{
						TestID: "sched-session",
						OptionsFunc: func() []ui.Option[string] {
							var out []ui.Option[string]
							for _, a := range app.Sessions.Get() {
								if !a.Archived {
									out = append(out, ui.Option[string]{Value: a.ID, Label: a.Title})
								}
							}
							return out
						},
						Value:      form.sessionID.Get,
						OnChange:   form.sessionID.Set,
						Searchable: true,
						LabelFunc:  func() string { return locales.SchedulesSession(cx) },
						Style:      core.Style{Width: core.Pct(100)},
					}),
				}
			},
			"cadence": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesCadence(cx) },
					Control: formControl(motion.Select[string]{
						TestID: "sched-cadence",
						OptionsFunc: func() []ui.Option[string] {
							out := make([]ui.Option[string], 0, len(cadencePresets)+2)
							for _, p := range cadencePresets {
								label := p.label
								out = append(out, ui.Option[string]{Value: p.id, LabelFunc: func() string { return label(cx) }})
							}
							out = append(out,
								ui.Option[string]{Value: presetCustomCron, LabelFunc: func() string { return locales.SchedulesPresetCustomCron(cx) }},
								ui.Option[string]{Value: presetInterval, LabelFunc: func() string { return locales.SchedulesPresetInterval(cx) }},
								ui.Option[string]{Value: presetEventOnly, LabelFunc: func() string { return locales.SchedulesPresetEventOnly(cx) }},
							)
							if app.ServerInfo.Get().Features.ScheduleOnce {
								out = append(out, ui.Option[string]{Value: presetOnce, LabelFunc: func() string { return locales.SchedulesPresetOnce(cx) }})
							}
							return out
						},
						Value:     form.preset.Get,
						OnChange:  form.preset.Set,
						LabelFunc: func() string { return locales.SchedulesCadence(cx) },
						Style:     core.Style{Width: core.Pct(100)},
					}),
				}
			},
			"cron": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesCron(cx) },
					Control:   formControl(motion.Input{TestID: "sched-cron", Value: form.cron.Get, OnChange: form.cron.Set, Placeholder: "0 9 * * 1-5", LabelFunc: func() string { return locales.SchedulesCron(cx) }}),
				}
			},
			"interval": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesInterval(cx) },
					Control:   formControl(motion.Input{TestID: "sched-interval", Value: form.interval.Get, OnChange: form.interval.Set, Placeholder: "30m", LabelFunc: func() string { return locales.SchedulesInterval(cx) }}),
				}
			},
			"at": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesAt(cx) },
					Control: formControl(ui.DatePicker{
						TestID:          "sched-at",
						Value:           func() base.DateValue { return base.DateValue{Start: form.at.Get()} },
						OnChange:        func(v base.DateValue) { form.at.Set(v.Start) },
						TimePrecision:   base.TimeMinute,
						DisabledMatcher: func(day time.Time) bool { return day.Before(nextHour().Truncate(24 * time.Hour)) },
						Label:           locales.SchedulesAt(cx),
						Style:           core.Style{Width: core.Pct(100)},
					}),
				}
			},
			"timeLimit": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesTimeLimit(cx) },
					Control:   formControl(motion.Input{TestID: "sched-time-limit", Value: form.timeLimit.Get, OnChange: form.timeLimit.Set, Placeholder: "∞", LabelFunc: func() string { return locales.SchedulesTimeLimit(cx) }}),
				}
			},
			"timezone": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesTimezone(cx) },
					Control:   formControl(motion.Input{TestID: "sched-timezone", Value: form.timezone.Get, OnChange: form.timezone.Set, Placeholder: time.Local.String(), LabelFunc: func() string { return locales.SchedulesTimezone(cx) }}),
				}
			},
			"profile": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.ProfilePickerLabel(cx) },
					Control: formControl(motion.Select[string]{
						TestID: "sched-profile",
						OptionsFunc: func() []ui.Option[string] {
							var out []ui.Option[string]
							for _, p := range app.Profiles.Get() {
								out = append(out, ui.Option[string]{Value: p.ID, Label: p.Name})
							}
							return out
						},
						Value:    form.profile.Get,
						OnChange: form.profile.Set,
						OnClear: func() {
							form.profile.Set("")
							if form.provider.GetUntracked() == "" {
								form.provider.Set(defaultScheduleProvider(app))
							}
						},
						Searchable: true,
						LabelFunc:  func() string { return locales.ProfilePickerLabel(cx) },
						Style:      core.Style{Width: core.Pct(100)},
					}),
				}
			},
			"provider": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesProvider(cx) },
					Control: formControl(motion.Select[string]{
						TestID: "sched-provider",
						OptionsFunc: func() []ui.Option[string] {
							var out []ui.Option[string]
							for _, p := range app.Providers.Get() {
								if p.Enabled {
									out = append(out, ui.Option[string]{Value: p.Provider, Label: p.Provider, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 14}})
								}
							}
							return out
						},
						Value: form.provider.Get,
						OnChange: func(v string) {
							form.provider.Set(v)
							form.model.Set("")
							form.mode.Set("")
							form.thinking.Set("")
						},
						LabelFunc: func() string { return locales.SchedulesProvider(cx) },
						Style:     core.Style{Width: core.Pct(100)},
					}),
				}
			},
			"model": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesModel(cx) },
					Control: formControl(motion.Select[string]{
						TestID: "sched-model",
						OptionsFunc: func() []ui.Option[string] {
							var out []ui.Option[string]
							for _, m := range selectedProvider().Models {
								out = append(out, ui.Option[string]{Value: m.ID, Label: m.Label})
							}
							return out
						},
						Value: form.model.Get,
						OnChange: func(v string) {
							form.model.Set(v)
							form.thinking.Set("")
						},
						OnClear:    func() { form.model.Set(""); form.thinking.Set("") },
						Searchable: true,
						LabelFunc:  func() string { return locales.SchedulesModel(cx) },
						Style:      core.Style{Width: core.Pct(100)},
					}),
				}
			},
			"mode": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesMode(cx) },
					Control: formControl(motion.Select[string]{
						TestID: "sched-mode",
						OptionsFunc: func() []ui.Option[string] {
							var out []ui.Option[string]
							for _, m := range selectedProvider().Modes {
								out = append(out, ui.Option[string]{Value: m.ID, Label: m.Label})
							}
							return out
						},
						Value:     form.mode.Get,
						OnChange:  form.mode.Set,
						OnClear:   func() { form.mode.Set("") },
						LabelFunc: func() string { return locales.SchedulesMode(cx) },
						Style:     core.Style{Width: core.Pct(100)},
					}),
				}
			},
			"thinking": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesThinking(cx) },
					Control: formControl(motion.Select[string]{
						TestID: "sched-thinking",
						OptionsFunc: func() []ui.Option[string] {
							var out []ui.Option[string]
							for _, o := range selectedModel().ThinkingOptions {
								out = append(out, ui.Option[string]{Value: o.ID, Label: o.Label})
							}
							return out
						},
						Value:     form.thinking.Get,
						OnChange:  form.thinking.Set,
						OnClear:   func() { form.thinking.Set("") },
						LabelFunc: func() string { return locales.SchedulesThinking(cx) },
						Style:     core.Style{Width: core.Pct(100)},
					}),
				}
			},
			"isolation": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesRunIn(cx) },
					Control: formControl(motion.Select[string]{
						TestID: "sched-isolation",
						Options: []ui.Option[string]{
							{Value: protocol.ScheduleIsolationNone, LabelFunc: func() string { return locales.SchedulesIsolationNone(cx) }},
							{Value: protocol.ScheduleIsolationLocal, LabelFunc: func() string { return locales.SchedulesIsolationLocal(cx) }},
							{Value: protocol.ScheduleIsolationWorktree, LabelFunc: func() string { return locales.SchedulesIsolationWorktree(cx) }},
						},
						Value:     form.isolation.Get,
						OnChange:  form.isolation.Set,
						LabelFunc: func() string { return locales.SchedulesRunIn(cx) },
						Style:     core.Style{Width: core.Pct(100)},
					}),
				}
			},
			"archive": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesArchiveOnFinish(cx) },
					Control: motion.Switch{
						TestID:    "sched-archive",
						Checked:   form.archive.Get,
						OnChange:  form.archive.Set,
						LabelFunc: func() string { return locales.SchedulesArchiveOnFinish(cx) },
					},
				}
			},
			"maxRuns": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesMaxRuns(cx) },
					Control:   formControl(motion.Input{TestID: "sched-max-runs", Value: form.maxRuns.Get, OnChange: form.maxRuns.Set, Placeholder: "∞", LabelFunc: func() string { return locales.SchedulesMaxRuns(cx) }}),
				}
			},
			"until": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesUntil(cx) },
					Control:   formControl(motion.Input{TestID: "sched-until", Value: form.until.Get, OnChange: form.until.Set, PlaceholderFunc: func() string { return locales.LoopUntilExample(cx) }, LabelFunc: func() string { return locales.SchedulesUntil(cx) }}),
				}
			},
			"preRun": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc:  func() string { return locales.SchedulesPreRun(cx) },
					DetailFunc: func() string { return locales.SchedulesPreRunDetail(cx) },
					Control:    formControl(motion.Input{TestID: "sched-pre-run", Value: form.preRun.Get, OnChange: form.setPreRun, Placeholder: "./scripts/has-new-work.sh", LabelFunc: func() string { return locales.SchedulesPreRun(cx) }}),
				}
			},
			"preRunTimeout": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesPreRunTimeout(cx) },
					Control:   formControl(motion.Input{TestID: "sched-pre-run-timeout", Value: form.preRunTimeout.Get, OnChange: form.preRunTimeout.Set, Placeholder: "2m", LabelFunc: func() string { return locales.SchedulesPreRunTimeout(cx) }}),
				}
			},
			"silent": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc:  func() string { return locales.SchedulesSilent(cx) },
					DetailFunc: func() string { return locales.SchedulesSilentDetail(cx) },
					Control: motion.Switch{
						TestID:    "sched-silent",
						Checked:   form.silent.Get,
						OnChange:  form.setSilent,
						LabelFunc: func() string { return locales.SchedulesSilent(cx) },
					},
				}
			},
			"prompt": func(cx *core.Scope) core.Node {
				return motion.FormRow{
					TitleFunc: func() string { return locales.SchedulesPrompt(cx) },
					Control:   formControl(motion.Input{TestID: "sched-prompt", Value: form.prompt.Get, OnChange: form.prompt.Set, Multiline: true, PlaceholderFunc: func() string { return locales.SchedulesPromptPlaceholder(cx) }, LabelFunc: func() string { return locales.SchedulesPrompt(cx) }}),
				}
			},
		}
		for k, row := range triggerRows {
			rowNodes[k] = row
		}
		visibleRows := func() []string {
			keys := []string{"name", "target"}
			if !isNewSession() {
				keys = append(keys, "session")
			}
			keys = append(keys, "cadence")
			switch form.preset.Get() {
			case presetCustomCron:
				keys = append(keys, "cron", "timezone")
			case presetInterval:
				keys = append(keys, "interval")
			case presetOnce:
				keys = append(keys, "at")
			case presetEventOnly:
			default:
				keys = append(keys, "timezone")
			}
			once := form.preset.Get() == presetOnce
			if !once {
				keys = append(keys, form.triggerRowKeys(form.editingID.Get() != "", app.ServerInfo.Get().Features.WebhookLog)...)
			}
			hasProfile := isNewSession() && form.profile.Get() != ""
			if isNewSession() && (hasProfile || app.ServerInfo.Get().Features.ScheduleProfile && len(app.Profiles.Get()) > 0) {
				keys = append(keys, "profile")
			}
			if isNewSession() && !hasProfile {
				keys = append(keys, "provider")
				if len(selectedProvider().Models) > 0 {
					keys = append(keys, "model")
				}
				if len(selectedProvider().Modes) > 0 {
					keys = append(keys, "mode")
				}
				if len(selectedModel().ThinkingOptions) > 0 {
					keys = append(keys, "thinking")
				}
			}
			if isNewSession() {
				keys = append(keys, "isolation", "archive")
			}
			if !once {
				keys = append(keys, "maxRuns")
				if app.HasLoops() {
					keys = append(keys, "until")
				}
			}
			if app.ServerInfo.Get().Features.ScheduleOnce {
				keys = append(keys, "timeLimit")
			}
			keys = append(keys, "preRun")
			if strings.TrimSpace(form.preRun.Get()) != "" {
				keys = append(keys, "preRunTimeout")
			}
			return append(keys, "silent", "prompt")
		}
		rowOrder := []string{"name", "target", "session", "cadence", "cron", "interval", "at", "timezone",
			"webhook", "webhookEvents", "webhookMaxRuns", "webhookURL", "webhookSecret", "webhookSenderSecret", "webhookDeliveries", "prURL", "prChange",
			"profile", "provider", "model", "mode", "thinking", "isolation", "archive", "maxRuns", "until", "timeLimit", "preRun", "preRunTimeout", "silent", "prompt"}
		rows := make([]core.Node, 0, len(rowOrder)+1)
		for _, k := range rowOrder {
			rows = append(rows, core.Show{When: func() bool { return slices.Contains(visibleRows(), k) }, Then: rowNodes[k]})
		}
		return motion.FormSection{
			TitleFunc: func() string {
				if form.editingID.Get() != "" {
					return locales.SchedulesEdit(cx)
				}
				return locales.SchedulesCreate(cx)
			},
			Children: append(rows,
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { showForm.Set(false) }},
						motion.Action{
							TestID: "sched-create-submit",
							TextFunc: func() string {
								if form.editingID.Get() != "" {
									return locales.ActionSave(cx)
								}
								return locales.ActionCreate(cx)
							},
							Variant: ui.ButtonPrimary,
							Size:    ui.SizeSmall,
							OnPress: submit,
						},
					},
				},
			),
		}
	}

	newSchedule := motion.Action{
		TestID:   "schedules-new-btn",
		TextFunc: func() string { return locales.SchedulesCreate(cx) },
		Icon:     lucide.Plus,
		Variant:  ui.ButtonPrimary,
		OnPress: func() {
			if showForm.GetUntracked() {
				showForm.Set(false)
				return
			}
			openCreate()
		},
	}
	compact := compactMemo(cx)
	empty := func() bool { return len(app.Schedules.Get()) == 0 && !showForm.Get() }
	actions = core.Show{When: func() bool { return !empty() }, Then: func(*core.Scope) core.Node { return newSchedule }}
	return actions, core.View{
		TestID: "screen-schedules",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style:     core.Style{AlignItems: core.AlignCenter},
						StyleFunc: compactPadding(compactMemo(cx), core.All(24)),
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720), Gap: 20},
								Children: []core.Node{
									motion.Reveal{When: showForm.Get, Then: formView},

									core.Show{
										When: empty,
										Then: func(cx *core.Scope) core.Node {
											return core.View{TestID: "mill-dial", Style: core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 16}, StyleFunc: func() core.Style { return core.Style{MinHeight: core.Pt(min(600, cx.Env().Window().Height*.58))} }, Children: []core.Node{
												core.Show{When: func() bool { return !compact.Get() }, Then: func(cx *core.Scope) core.Node { return motion.Dial(cx, "mill") }},
												theme.Textf(func() string { return locales.SchedulesEmpty(cx) }, 16, ui.Medium, ui.ColorsOf(cx).Text),
												newSchedule,
											}}
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Gap: 10},
												Children: []core.Node{
													core.Show{
														When: func() bool { return app.ScheduleRuntime.Get().MaxConcurrentRuns > 0 },
														Then: func(cx *core.Scope) core.Node { return scheduleRuntimeLine(cx, app) },
													},
													core.Each(app.Schedules.Get, func(sc protocol.Schedule) string { return sc.ID },
														func(cx *core.Scope, item func() protocol.Schedule, _ func() int) core.Node {
															return scheduleCard(cx, app, item, openEdit)
														}),
													core.Show{
														When: func() bool { return len(app.ScheduleRuns.Get()) > 0 },
														Then: func(cx *core.Scope) core.Node {
															return motion.FormSection{
																TitleFunc: func() string { return locales.NavSessions(cx) },
																Children: []core.Node{
																	core.Each(app.ScheduleRuns.Get, func(r protocol.ScheduleRun) string { return r.ID },
																		func(cx *core.Scope, rItem func() protocol.ScheduleRun, _ func() int) core.Node {
																			// A run keeps its key while it moves from running to its outcome, so the row reads it reactively.
																			return motion.FormRow{
																				Title: rItem().StartedAt.Local().Format("2006-01-02 15:04:05"),
																				DetailFunc: func() string {
																					r := rItem()
																					// A skip's summary is the first line its pre-run check printed.
																					detail := r.Error
																					if r.Status == protocol.ScheduleRunSkipped {
																						detail = r.Summary
																					}
																					if r.Trigger != nil {
																						return strings.TrimSuffix(r.Trigger.Label()+" · "+detail, " · ")
																					}
																					return detail
																				},
																				Control: motion.Badge{
																					TextFunc: func() string {
																						text, _ := scheduleRunBadge(cx, rItem())
																						return text
																					},
																					VariantFunc: func() ui.BadgeVariant {
																						_, variant := scheduleRunBadge(cx, rItem())
																						return variant
																					},
																				},
																			}
																		}),
																},
															}
														},
													},
												},
											}
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

// scheduleCard renders one schedule with its cadence, state, target and actions.
func scheduleCard(cx *core.Scope, app *state.AppState, item func() protocol.Schedule, onEdit func(protocol.Schedule)) core.Node {
	colors := ui.ColorsOf(cx)
	compact := compactMemo(cx)
	wrapped := func() core.Style {
		if compact.Get() {
			return core.Style{Wrap: core.Wrap}
		}
		return core.Style{}
	}
	meta := func() string {
		sc := item()
		var parts []string
		if sc.TargetsSession() {
			title := sc.TargetSessionID
			for _, a := range app.Sessions.Get() {
				if a.ID == sc.TargetSessionID {
					title = a.Title
				}
			}
			parts = append(parts, locales.SchedulesSession(cx)+": "+title)
		} else if i := slices.IndexFunc(app.Profiles.Get(), func(p protocol.SessionProfile) bool { return p.ID == sc.ProfileID }); i >= 0 {
			parts = append(parts, app.Profiles.Get()[i].Name)
		} else if sc.Provider != "" {
			p := sc.Provider
			if sc.Model != "" {
				p += "/" + sc.Model
			}
			parts = append(parts, p)
		}
		// The deferral comes before the run count and next fire, which the one-line meta may cut off.
		if scheduleDeferred(sc) {
			parts = append(parts, scheduleDeferralLabel(cx, *sc.Deferred))
		}
		if sc.RunCount > 0 || sc.MaxRuns > 0 {
			progress := strconv.Itoa(sc.RunCount)
			if sc.MaxRuns > 0 {
				progress += "/" + strconv.Itoa(sc.MaxRuns)
			}
			parts = append(parts, locales.SchedulesRunsProgress(cx, progress))
		}
		if sc.NextRunAt != nil && !sc.Paused && !sc.Completed {
			parts = append(parts, locales.SchedulesNextRunAt(cx, sc.NextRunAt.Local().Format("01-02 15:04")))
		}
		parts = append(parts, scheduleTriggerMeta(cx, sc)...)
		return strings.Join(parts, " · ")
	}
	return core.View{
		TestID: "schedule-card-" + item().ID,
		Style:  core.Style{Gap: 8},
		StyleFunc: func() core.Style {
			if compact.Get() {
				return phoneLine(cx, 12)
			}
			return core.Style{Padding: core.All(14), CornerRadius: 10, BorderWidth: 1, Background: colors.Surface(), BorderColor: colors.Border()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 8},
				StyleFunc: func() core.Style {
					if compact.Get() {
						return core.Style{}
					}
					return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								StyleFunc: wrapped,
								Children: []core.Node{
									theme.Textf(func() string { return item().Name }, 14, ui.Medium, colors.Text),
									motion.Badge{TextFunc: func() string { return scheduleCadenceLabel(cx, item()) }},
									core.Show{
										When: func() bool { return scheduleDeferred(item()) },
										Then: func(cx *core.Scope) core.Node {
											return motion.Badge{
												TextFunc: func() string {
													if d := item().Deferred; d != nil {
														return locales.SchedulesDeferredBadge(cx, strconv.Itoa(d.Count))
													}
													return ""
												},
												Variant: ui.BadgeWarn,
											}
										},
									},
									core.Show{
										When: func() bool { return item().Completed || item().Paused },
										Then: func(cx *core.Scope) core.Node {
											return motion.Badge{
												TextFunc: func() string {
													if item().Completed {
														return locales.SchedulesStatusCompleted(cx)
													}
													return locales.SchedulesStatusPaused(cx)
												},
												VariantFunc: func() ui.BadgeVariant {
													if item().Completed {
														return ui.BadgeNeutral
													}
													return ui.BadgeWarn
												},
											}
										},
									},
								},
							},
							core.Text{
								ContentFunc: func() string { return item().Prompt },
								MaxLines:    2,
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
							core.Show{
								When: func() bool { return meta() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "schedule-meta-" + item().ID,
										ContentFunc: meta,
										MaxLines:    1,
										Style:       core.Style{FontSize: 11.5},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Faint()} },
									}
								},
							},
						},
					},
					core.View{
						Style:     core.Style{Direction: core.Row, Gap: 6, FlexShrink: core.NoShrink, AlignItems: core.AlignCenter},
						StyleFunc: wrapped,
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.NavSessions(cx) },
								Icon:     lucide.ClockFading,
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.LoadScheduleRuns(item().ID) },
							},
							core.Show{
								When: func() bool { return !item().Completed },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, Gap: 6},
										Children: []core.Node{
											motion.Action{
												TextFunc: func() string { return locales.SchedulesRunNow(cx) },
												Icon:     lucide.Play,
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.RunScheduleNow(item().ID) },
											},
											motion.Action{
												TestID: "schedule-pause-" + item().ID,
												TextFunc: func() string {
													if item().Paused {
														return locales.SchedulesResume(cx)
													}
													return locales.SchedulesPause(cx)
												},
												Variant: ui.ButtonOutline,
												Size:    ui.SizeSmall,
												OnPress: func() { app.SetSchedulePaused(item(), !item().Paused) },
											},
										},
									}
								},
							},
							motion.IconButton{
								TestID:    "schedule-edit-" + item().ID,
								Icon:      lucide.Pencil,
								Size:      28,
								LabelFunc: func() string { return locales.SchedulesEdit(cx) },
								OnPress:   func() { onEdit(item()) },
							},
							motion.IconButton{
								Icon:      lucide.Trash,
								Size:      28,
								LabelFunc: func() string { return locales.SchedulesDelete(cx) },
								OnPress:   func() { app.DeleteSchedule(item().ID) },
							},
						},
					},
				},
			},
		},
	}
}

// scheduleRunBadge labels a run's outcome: a silent run that finished without asking for the user is quiet, and one that alerted (through schedule_notify or a failed pre-run check) says so.
func scheduleRunBadge(cx *core.Scope, r protocol.ScheduleRun) (string, ui.BadgeVariant) {
	switch {
	case r.Status == protocol.ScheduleRunRunning:
		return locales.SchedulesRunRunning(cx), ui.BadgeAccent
	case r.Status == protocol.ScheduleRunSkipped:
		return locales.SchedulesRunSkipped(cx), ui.BadgeNeutral
	case r.Status == protocol.ScheduleRunFailed:
		return locales.SchedulesRunFailed(cx), ui.BadgeDanger
	case r.Status == protocol.ScheduleRunInterrupted:
		return locales.SchedulesRunInterrupted(cx), ui.BadgeWarn
	case r.Quiet():
		return locales.SchedulesRunQuiet(cx), ui.BadgeNeutral
	case r.Notified:
		return locales.SchedulesRunAlerted(cx), ui.BadgeWarn
	}
	return locales.SchedulesStatusCompleted(cx), ui.BadgeSuccess
}

// scheduleCadenceLabel localizes interval and event-only cadences; cron cadences show the expression and its time zone.
func scheduleCadenceLabel(cx *core.Scope, sc protocol.Schedule) string {
	if sc.EventOnly() {
		return locales.SchedulesOnEvents(cx)
	}
	if sc.At != nil {
		return locales.SchedulesOnceAt(cx, i18n.FormatDate(i18n.Language(cx), sc.At.Local(), i18n.DateOptions{Skeleton: "yMMMdjm"}))
	}
	if sc.EveryMs > 0 {
		return locales.SchedulesEveryInterval(cx, protocol.FormatEveryDuration(sc.Every()))
	}
	return sc.CadenceLabel()
}

// scheduleDeferred reports whether the schedule's runs are being deferred; a paused or completed schedule has no run to defer.
func scheduleDeferred(sc protocol.Schedule) bool {
	return sc.Deferred != nil && !sc.Paused && !sc.Completed
}

// scheduleDeferralLabel says why the schedule's run is deferred and when it is tried again.
func scheduleDeferralLabel(cx *core.Scope, d protocol.ScheduleDeferral) string {
	at := d.RetryAt.Local().Format("15:04")
	switch d.LastReason {
	case protocol.ScheduleDeferUserActive:
		return locales.SchedulesDeferredUserActive(cx, at)
	case protocol.ScheduleDeferUsageLimit:
		return locales.SchedulesDeferredUsageLimit(cx, at)
	case protocol.ScheduleDeferDaemonRestart:
		return locales.SchedulesDeferredDaemonRestart(cx, at)
	}
	return locales.SchedulesDeferredSessionRunning(cx, at)
}

// scheduleRuntimeLine summarizes the host's schedule runs: slots in use out of the cap, then runs waiting for a slot and deferred schedules when there are any.
func scheduleRuntimeLine(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Text{
		TestID: "schedules-runtime",
		ContentFunc: func() string {
			rt := app.ScheduleRuntime.Get()
			parts := []string{locales.SchedulesRuntimeRunning(cx, strconv.Itoa(rt.SlotsInUse), strconv.Itoa(rt.MaxConcurrentRuns))}
			if n := len(rt.Waiting); n > 0 {
				parts = append(parts, locales.SchedulesRuntimeWaiting(cx, strconv.Itoa(n)))
			}
			if n := len(rt.Deferred); n > 0 {
				parts = append(parts, locales.SchedulesRuntimeDeferred(cx, strconv.Itoa(n)))
			}
			return strings.Join(parts, " · ")
		},
		Style:     core.Style{FontSize: 12},
		StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
	}
}
