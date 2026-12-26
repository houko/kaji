package forms

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// LoopForm is the dialog that starts a loop: what is sent, how often, and what ends it.
type LoopForm struct {
	App                               *state.AppState
	Prompt, Every, Runs, Lasts, Until *core.Signal[string]
	Sending                           *core.Signal[bool]
}

func NewLoopForm(cx *core.Scope, app *state.AppState) LoopForm {
	f := LoopForm{App: app, Prompt: core.NewSignal(cx, ""), Every: core.NewSignal(cx, ""), Runs: core.NewSignal(cx, ""), Lasts: core.NewSignal(cx, ""), Until: core.NewSignal(cx, ""), Sending: core.NewSignal(cx, false)}
	cx.Effect(func() {
		d := app.Shell.LoopDraft.Get()
		if d.SessionID == "" {
			return
		}
		f.Prompt.Set(d.Prompt)
		f.Every.Set(protocol.FormatEveryDuration(d.Every))
		f.Runs.Set(strconv.Itoa(protocol.DefaultLoopRuns))
		f.Lasts.Set("")
		f.Until.Set("")
		f.Sending.Set(false)
	})
	return f
}

func (f LoopForm) Open() bool { return f.App.Shell.LoopDraft.Get().SessionID != "" }

// EveryValid, RunsValid and LastsValid report what the fields hold (tracked). A loop always has an end, so the runs may only be left out when it ends at a time.
func (f LoopForm) EveryValid() bool {
	d, err := protocol.ParseEveryDuration(f.Every.Get())
	return err == nil && d >= time.Second
}

func (f LoopForm) RunsValid() bool {
	raw := strings.TrimSpace(f.Runs.Get())
	if raw == "" {
		return strings.TrimSpace(f.Lasts.Get()) != ""
	}
	n, err := strconv.Atoi(raw)
	return err == nil && n > 0
}

func (f LoopForm) LastsValid() bool {
	if strings.TrimSpace(f.Lasts.Get()) == "" {
		return true
	}
	_, err := protocol.ParseEveryDuration(f.Lasts.Get())
	return err == nil
}

// Ready reports whether the loop can start (tracked).
func (f LoopForm) Ready() bool {
	return strings.TrimSpace(f.Prompt.Get()) != "" && f.EveryValid() && f.RunsValid() && f.LastsValid() && !f.Sending.Get()
}

// Start starts the loop; the dialog stays until the host took it.
func (f LoopForm) Start() {
	req := protocol.LoopStartRequest{SessionID: f.App.Shell.LoopDraft.GetUntracked().SessionID, Prompt: strings.TrimSpace(f.Prompt.GetUntracked()), Until: strings.TrimSpace(f.Until.GetUntracked())}
	every, err := protocol.ParseEveryDuration(f.Every.GetUntracked())
	if err != nil || req.SessionID == "" || req.Prompt == "" || f.Sending.GetUntracked() {
		return
	}
	req.EveryMs = every.Milliseconds()
	if raw := strings.TrimSpace(f.Runs.GetUntracked()); raw != "" {
		if req.MaxRuns, err = strconv.Atoi(raw); err != nil {
			return
		}
	}
	if raw := strings.TrimSpace(f.Lasts.GetUntracked()); raw != "" {
		lasts, err := protocol.ParseEveryDuration(raw)
		if err != nil {
			return
		}
		req.ForMs = lasts.Milliseconds()
	}
	f.Sending.Set(true)
	f.App.StartLoop(req, func() { f.Sending.Set(false) })
}
