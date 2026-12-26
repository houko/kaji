package state

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// configSaveReq is one daemon.config.set request the fake daemon received; the test answers it.
type configSaveReq struct {
	id  string
	cfg protocol.DaemonConfig
}

// fakeConfigDaemon is a relay.Transport that answers the client's hello and hands each daemon config save to the test, which replies when and how it chooses.
type fakeConfigDaemon struct {
	toClient chan []byte
	saves    chan configSaveReq
	// reads are the request IDs of the config reads the client sent; the test answers them with replyRead.
	reads chan string
	// keepAwakeSets are the keep-awake set requests the client sent; the test answers them with replyKeepAwake.
	keepAwakeSets chan configSaveReq
	// asks are the request IDs of the ACP presets the client added and the primary bots it chose.
	asks chan string
	done chan struct{}
}

func newFakeConfigDaemon() *fakeConfigDaemon {
	return &fakeConfigDaemon{toClient: make(chan []byte, 16), saves: make(chan configSaveReq, 16), reads: make(chan string, 16), keepAwakeSets: make(chan configSaveReq, 16), asks: make(chan string, 16), done: make(chan struct{})}
}

func (d *fakeConfigDaemon) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case b := <-d.toClient:
		return websocket.MessageText, b, nil
	case <-d.done:
		return 0, nil, errors.New("closed")
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (d *fakeConfigDaemon) Write(_ context.Context, _ websocket.MessageType, data []byte) error {
	var env protocol.Envelope
	if json.Unmarshal(data, &env) != nil {
		return nil
	}
	switch env.Type {
	case protocol.EnvelopeHello:
		info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "fake"})
		d.send(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
	case protocol.EnvelopeSession:
		var sm protocol.SessionMessage
		if json.Unmarshal(env.Payload, &sm) == nil && sm.Type == protocol.MsgDaemonConfigGetReq {
			d.reads <- sm.RequestID
		}
		if sm.Type == protocol.MsgACPCatalogAddReq || sm.Type == protocol.MsgBotSetPrimaryReq {
			d.asks <- sm.RequestID
		}
		if sm.Type == protocol.MsgDaemonConfigSetReq {
			var cfg protocol.DaemonConfig
			_ = json.Unmarshal(sm.Data, &cfg)
			d.saves <- configSaveReq{id: sm.RequestID, cfg: cfg}
		}
		if sm.Type == protocol.MsgKeepAwakeSetReq {
			var req protocol.KeepAwakeSetRequest
			_ = json.Unmarshal(sm.Data, &req)
			d.keepAwakeSets <- configSaveReq{id: sm.RequestID, cfg: protocol.DaemonConfig{KeepAwake: req.Mode}}
		}
	}
	return nil
}

func (d *fakeConfigDaemon) Close(websocket.StatusCode, string) error {
	select {
	case <-d.done:
	default:
		close(d.done)
	}
	return nil
}

func (d *fakeConfigDaemon) send(env protocol.Envelope) {
	b, _ := json.Marshal(env)
	d.toClient <- b
}

// reply answers a save with the config the daemon stored, or with an error when err is not empty.
func (d *fakeConfigDaemon) reply(req configSaveReq, saved protocol.DaemonConfig, err string) {
	sm := protocol.SessionMessage{Type: protocol.MsgDaemonConfigSetResp, RequestID: req.id}
	if err != "" {
		sm.Type, sm.Error = protocol.MsgRPCError, err
	} else {
		sm.Data, _ = json.Marshal(saved)
	}
	payload, _ := json.Marshal(sm)
	d.send(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
}

// replyRead answers the next config read the client sent with cfg.
func (d *fakeConfigDaemon) replyRead(t *testing.T, cfg protocol.DaemonConfig) {
	t.Helper()
	var id string
	select {
	case id = <-d.reads:
	case <-time.After(5 * time.Second):
		t.Fatal("no daemon config read arrived")
	}
	sm := protocol.SessionMessage{Type: protocol.MsgDaemonConfigGetResp, RequestID: id}
	sm.Data, _ = json.Marshal(cfg)
	payload, _ := json.Marshal(sm)
	d.send(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
}

// nextSave waits for the next save the client sends.
func (d *fakeConfigDaemon) nextSave(t *testing.T) configSaveReq {
	t.Helper()
	select {
	case req := <-d.saves:
		return req
	case <-time.After(5 * time.Second):
		t.Fatal("no daemon config save arrived")
		return configSaveReq{}
	}
}

// noSave checks that no save is out beyond the ones already taken.
func (d *fakeConfigDaemon) noSave(t *testing.T) {
	t.Helper()
	select {
	case req := <-d.saves:
		t.Fatalf("a second save went out while the first was unanswered: %+v", req.cfg)
	case <-time.After(100 * time.Millisecond):
	}
}

// configSaveHarness is an AppState connected to a fakeConfigDaemon; posted work runs only when the test calls runPost, standing in for the UI thread.
type configSaveHarness struct {
	s      *AppState
	daemon *fakeConfigDaemon
	posts  chan func()
	// inUI is set while runPost runs posted work. Work posted from there (the toast timers of a notice) is dropped, so the next runPost takes the next reply; replies are posted only from goroutines blocked until the test answers, never meanwhile.
	inUI atomic.Bool
}

func newConfigSaveHarness(t *testing.T, initial protocol.DaemonConfig) *configSaveHarness {
	t.Helper()
	h := &configSaveHarness{daemon: newFakeConfigDaemon(), posts: make(chan func(), 64)}
	cx := core.NewRoot(core.RootOptions{Post: func(fn func()) {
		if !h.inUI.Load() {
			h.posts <- fn
		}
	}})
	h.s = &AppState{
		Scope:        cx,
		Toasts:       ui.NewToaster(cx),
		ActiveHostID: core.NewSignal(cx, "local"),
		DaemonConfig: core.NewSignalFunc(cx, initial, nil),
		// initial stands for the local host's config as the app read it.
		cfgReadHost: core.NewSignal(cx, "local"),
		Lifecycle:   &DaemonLifecycle{KeepAwake: core.NewSignal(cx, protocol.KeepAwakeStatus{})},
	}
	cl := client.New(client.Options{Dialer: func(context.Context) (relay.Transport, error) { return h.daemon, nil }}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	h.s.client = cl
	return h
}

// runPost runs the next work posted to the UI thread, such as a save's reply.
func (h *configSaveHarness) runPost(t *testing.T) {
	t.Helper()
	select {
	case fn := <-h.posts:
		h.inUI.Store(true)
		fn()
		h.inUI.Store(false)
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was posted to the UI thread")
	}
}

func TestDaemonConfigQuickEditsAreBothSavedAndShown(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{})
	h.s.SetLimitSettings(func(c *protocol.DaemonConfig) { c.TurnMaxMinutes = 5 })
	h.s.SetLimitSettings(func(c *protocol.DaemonConfig) { c.SessionMaxCostUSD = 2 })

	if got := h.s.DaemonConfig.GetUntracked(); got.TurnMaxMinutes != 5 || got.SessionMaxCostUSD != 2 {
		t.Fatalf("local config right after the edits = turn %d min, cost %v; want both edits shown", got.TurnMaxMinutes, got.SessionMaxCostUSD)
	}

	first := h.daemon.nextSave(t)
	if first.cfg.TurnMaxMinutes != 5 {
		t.Fatalf("first save carries turn %d min, want 5", first.cfg.TurnMaxMinutes)
	}
	h.daemon.noSave(t)
	h.daemon.reply(first, first.cfg, "")
	h.runPost(t)
	if got := h.s.DaemonConfig.GetUntracked(); got.SessionMaxCostUSD != 2 {
		t.Fatalf("the first save's reply overwrote the newer edit: cost %v, want 2", got.SessionMaxCostUSD)
	}

	second := h.daemon.nextSave(t)
	if second.cfg.TurnMaxMinutes != 5 || second.cfg.SessionMaxCostUSD != 2 {
		t.Fatalf("second save = turn %d min, cost %v; want it to carry both edits", second.cfg.TurnMaxMinutes, second.cfg.SessionMaxCostUSD)
	}
	h.daemon.reply(second, second.cfg, "")
	h.runPost(t)
	if got := h.s.DaemonConfig.GetUntracked(); got.TurnMaxMinutes != 5 || got.SessionMaxCostUSD != 2 {
		t.Fatalf("local config after both saves = turn %d min, cost %v; want both edits", got.TurnMaxMinutes, got.SessionMaxCostUSD)
	}
}

func TestDaemonConfigStaleReplyKeepsNewerEdit(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{})
	h.s.SetHostPressureWarnings(true)
	h.s.SetHostPressureWarnings(false)

	// The daemon answers the older save last-written-first: its reply still says true, which the newer edit already replaced.
	first := h.daemon.nextSave(t)
	stale := first.cfg
	stale.HostPressureWarnings = true
	h.daemon.reply(first, stale, "")
	h.runPost(t)
	if h.s.DaemonConfig.GetUntracked().HostPressureWarnings {
		t.Fatal("an older save's reply overwrote the newer edit")
	}
	second := h.daemon.nextSave(t)
	if second.cfg.HostPressureWarnings {
		t.Fatal("the newer edit was not saved")
	}
	h.daemon.reply(second, second.cfg, "")
	h.runPost(t)
	if h.s.DaemonConfig.GetUntracked().HostPressureWarnings {
		t.Fatal("local config does not show the newer edit after its save")
	}
}

func TestDaemonConfigFailedSaveRestoresConfirmedUnlessNewerEdit(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{TurnMaxMinutes: 1})

	// A failed save with nothing newer pending shows the daemon's config again.
	h.s.SetLimitSettings(func(c *protocol.DaemonConfig) { c.TurnMaxMinutes = 9 })
	req := h.daemon.nextSave(t)
	h.daemon.reply(req, protocol.DaemonConfig{}, "disk full")
	h.runPost(t)
	if got := h.s.DaemonConfig.GetUntracked().TurnMaxMinutes; got != 1 {
		t.Fatalf("after a failed save the local turn limit = %d, want the confirmed 1", got)
	}

	// A failed save with a newer edit pending keeps the edits shown and saves them next.
	h.s.SetLimitSettings(func(c *protocol.DaemonConfig) { c.TurnMaxMinutes = 7 })
	h.s.SetLimitSettings(func(c *protocol.DaemonConfig) { c.SessionMaxCostUSD = 3 })
	req = h.daemon.nextSave(t)
	h.daemon.reply(req, protocol.DaemonConfig{}, "timeout")
	h.runPost(t)
	if got := h.s.DaemonConfig.GetUntracked(); got.TurnMaxMinutes != 7 || got.SessionMaxCostUSD != 3 {
		t.Fatalf("a failed save dropped a newer pending edit: turn %d min, cost %v", got.TurnMaxMinutes, got.SessionMaxCostUSD)
	}
	req = h.daemon.nextSave(t)
	if req.cfg.TurnMaxMinutes != 7 || req.cfg.SessionMaxCostUSD != 3 {
		t.Fatalf("retry save = turn %d min, cost %v; want both pending edits", req.cfg.TurnMaxMinutes, req.cfg.SessionMaxCostUSD)
	}
	h.daemon.reply(req, req.cfg, "")
	h.runPost(t)
	if got := h.s.DaemonConfig.GetUntracked(); got.TurnMaxMinutes != 7 || got.SessionMaxCostUSD != 3 {
		t.Fatalf("local config after the retry = turn %d min, cost %v", got.TurnMaxMinutes, got.SessionMaxCostUSD)
	}
}

func TestDaemonConfigReplyKeepsKeepAwakePushedMeanwhile(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{KeepAwake: protocol.KeepAwakeSession})
	h.s.SetHostPressureWarnings(true)
	req := h.daemon.nextSave(t)

	// A keep-awake push lands while the save is out; the save's reply still carries the old mode.
	h.s.applyKeepAwake(protocol.KeepAwakeStatus{Mode: protocol.KeepAwakeOn})
	h.daemon.reply(req, req.cfg, "")
	h.runPost(t)
	got := h.s.DaemonConfig.GetUntracked()
	if got.KeepAwake != protocol.KeepAwakeOn || !got.HostPressureWarnings {
		t.Fatalf("after the reply keep-awake = %q, pressure warnings = %v; want the pushed mode and the edit", got.KeepAwake, got.HostPressureWarnings)
	}
}

func TestDaemonConfigReplyAfterHostSwitchIsDropped(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{})
	h.s.SetLimitSettings(func(c *protocol.DaemonConfig) { c.TurnMaxMinutes = 5 })
	old := h.daemon.nextSave(t)

	// The user switches hosts while the save is out, and edits the new host's config before the old reply arrives.
	h.s.ActiveHostID.Set("remote")
	h.s.applyDaemonConfigRead(protocol.DaemonConfig{TurnMaxMinutes: 30})
	h.s.SetLimitSettings(func(c *protocol.DaemonConfig) { c.SessionMaxCostUSD = 4 })
	next := h.daemon.nextSave(t)
	if next.cfg.TurnMaxMinutes != 30 || next.cfg.SessionMaxCostUSD != 4 {
		t.Fatalf("the new host's save = turn %d min, cost %v; want its own config with the edit", next.cfg.TurnMaxMinutes, next.cfg.SessionMaxCostUSD)
	}

	h.daemon.reply(old, old.cfg, "")
	h.runPost(t)
	if got := h.s.DaemonConfig.GetUntracked(); got.TurnMaxMinutes != 30 || got.SessionMaxCostUSD != 4 {
		t.Fatalf("the old host's reply landed on the new host's config: turn %d min, cost %v", got.TurnMaxMinutes, got.SessionMaxCostUSD)
	}
	h.daemon.reply(next, next.cfg, "")
	h.runPost(t)
	if got := h.s.DaemonConfig.GetUntracked(); got.TurnMaxMinutes != 30 || got.SessionMaxCostUSD != 4 {
		t.Fatalf("the new host's reply was not applied: turn %d min, cost %v", got.TurnMaxMinutes, got.SessionMaxCostUSD)
	}
}

func TestDaemonConfigEditBeforeTheFirstReadAppliesOverTheDaemonsConfig(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{})
	h.s.cfgReadHost.Set("")
	// The user flips a switch while the app's first read of the config is still out, so the local config is still empty.
	h.s.SetHostPressureWarnings(false)
	h.s.SetLimitSettings(func(c *protocol.DaemonConfig) { c.TurnMaxMinutes = 5 })
	h.daemon.noSave(t)

	h.daemon.replyRead(t, protocol.DaemonConfig{InjectKajiTools: true, HostPressureWarnings: true, SessionMaxCostUSD: 3})
	h.runPost(t)
	first := h.daemon.nextSave(t)
	if !first.cfg.InjectKajiTools || first.cfg.SessionMaxCostUSD != 3 || first.cfg.HostPressureWarnings {
		t.Fatalf("first save = inject %v, cost %v, pressure %v; want the edit over the daemon's other settings", first.cfg.InjectKajiTools, first.cfg.SessionMaxCostUSD, first.cfg.HostPressureWarnings)
	}
	h.daemon.reply(first, first.cfg, "")
	h.runPost(t)
	second := h.daemon.nextSave(t)
	if !second.cfg.InjectKajiTools || second.cfg.HostPressureWarnings || second.cfg.TurnMaxMinutes != 5 {
		t.Fatalf("second save = inject %v, pressure %v, turn %d min; want both edits over the daemon's settings", second.cfg.InjectKajiTools, second.cfg.HostPressureWarnings, second.cfg.TurnMaxMinutes)
	}
}

func TestDaemonConfigEditAfterHostSwitchWaitsForThatHostsConfig(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{InjectKajiTools: true, TurnMaxMinutes: 9})
	h.s.ActiveHostID.Set("remote")
	h.s.SetLimitSettings(func(c *protocol.DaemonConfig) { c.SessionMaxCostUSD = 4 })
	h.daemon.noSave(t)

	h.daemon.replyRead(t, protocol.DaemonConfig{TurnMaxMinutes: 30})
	h.runPost(t)
	save := h.daemon.nextSave(t)
	if save.cfg.TurnMaxMinutes != 30 || save.cfg.InjectKajiTools || save.cfg.SessionMaxCostUSD != 4 {
		t.Fatalf("remote save = turn %d min, inject %v, cost %v; want the remote config with the edit, not the local host's", save.cfg.TurnMaxMinutes, save.cfg.InjectKajiTools, save.cfg.SessionMaxCostUSD)
	}
}

func TestConfigIsKnownOnceTheActiveHostWasRead(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{TurnMaxMinutes: 9})
	if !h.s.ConfigKnown() {
		t.Fatal("the config read from the active host counts as unknown")
	}
	h.s.ActiveHostID.Set("remote")
	if h.s.ConfigKnown() {
		t.Fatal("the config of the host the app left counts as the new host's")
	}
	h.s.applyDaemonConfigRead(protocol.DaemonConfig{TurnMaxMinutes: 30})
	if !h.s.ConfigKnown() {
		t.Fatal("the new host's config stays unknown after it was read")
	}
	h.s.ActiveHostID.Set("")
	h.s.cfgReadHost.Set("")
	if h.s.ConfigKnown() {
		t.Fatal("a config is known without a host")
	}
}

func TestDaemonConfigEditWaitingForAHostTheAppLeftIsDropped(t *testing.T) {
	h := newConfigSaveHarness(t, protocol.DaemonConfig{})
	h.s.cfgReadHost.Set("")
	h.s.SetHostPressureWarnings(false)
	h.s.ActiveHostID.Set("remote")
	// The new host's own edit is read for and saved, without the one made for the local host.
	h.s.SetLimitSettings(func(c *protocol.DaemonConfig) { c.TurnMaxMinutes = 5 })
	for range 2 {
		h.daemon.replyRead(t, protocol.DaemonConfig{HostPressureWarnings: true})
		h.runPost(t)
	}
	if save := h.daemon.nextSave(t); save.cfg.TurnMaxMinutes != 5 || !save.cfg.HostPressureWarnings {
		t.Fatalf("remote save = turn %d min, pressure %v; want its own edit alone", save.cfg.TurnMaxMinutes, save.cfg.HostPressureWarnings)
	}
}

// A daemon answers a change after the app went to another host: what it says about its own config must not reach the new host's.
func TestAnswerOfAHostTheAppLeftKeepsTheNewHostsConfig(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		data        any
		change      func(*AppState)
	}{
		{"preset", protocol.MsgACPCatalogAddResp, protocol.DaemonConfig{TurnMaxMinutes: 9}, func(s *AppState) { s.AddACPPreset("example", func(error) {}) }},
		{"primary bot", protocol.MsgBotSetPrimaryResp, map[string]any{"bot": protocol.Bot{ID: "reviewer"}}, func(s *AppState) { s.Bots.SetPrimaryBot("reviewer") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newConfigSaveHarness(t, protocol.DaemonConfig{})
			h.s.Bots = &BotsState{app: h.s, Bots: core.NewSignalFunc(h.s.Scope, []protocol.Bot{{ID: "planner", IsPrimary: true}}, nil)}
			tc.change(h.s)
			var id string
			select {
			case id = <-h.daemon.asks:
			case <-time.After(5 * time.Second):
				t.Fatal("the change was not sent")
			}
			h.s.client = nil
			h.s.ActiveHostID.Set("remote")
			sm := protocol.SessionMessage{Type: tc.reply, RequestID: id}
			sm.Data, _ = json.Marshal(tc.data)
			payload, _ := json.Marshal(sm)
			h.daemon.send(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
			h.runPost(t)
			if cfg := h.s.DaemonConfig.GetUntracked(); h.s.ConfigKnown() || cfg.TurnMaxMinutes != 0 || cfg.Bots.PrimaryBotID != "" {
				t.Fatalf("the new host's config took %d min and bot %q from the host the app left", cfg.TurnMaxMinutes, cfg.Bots.PrimaryBotID)
			}
			if !h.s.Bots.Bots.GetUntracked()[0].IsPrimary {
				t.Fatal("the new host's bot lost its place to one of the host the app left")
			}
		})
	}
}
