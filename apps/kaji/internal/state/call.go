package state

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/audio/voice"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CallPhase is what a voice call is doing.
type CallPhase uint8

const (
	CallConnecting CallPhase = iota
	CallListening
	// CallHearing is the user speaking.
	CallHearing
	CallThinking
	// CallSpeaking is the agent speaking.
	CallSpeaking
)

// callRate is the sample rate asked of the sound device: the one EveryAPI speaks at.
const callRate = 24000

// callTick is how often the panel learns the levels and what is being said.
const callTick = 100 * time.Millisecond

// CallState is a voice call with a session's agent. What the user says becomes messages of the session, and the agent's replies are read aloud sentence by sentence while it writes them. The daemon recognizes and synthesizes the speech with EveryAPI. There is one call at a time, which goes on while the user looks at something else.
type CallState struct {
	app *AppState

	// SessionID is the session on the line, "" without a call.
	SessionID *core.Signal[string]
	StartedAt *core.Signal[time.Time]
	MicOff    *core.Signal[bool]
	// SpeakerOff leaves the replies to the panel and the conversation.
	SpeakerOff *core.Signal[bool]
	// Level is how loud the one who speaks is, from 0 to 1.
	Level *core.Signal[float32]
	// Caption is what is being said, by the user or the agent.
	Caption *core.Signal[string]
	// Problem is why the last words were not understood, sent or spoken.
	Problem *core.Signal[string]

	connected *core.Signal[bool]
	hearing   *core.Signal[bool]
	speaking  *core.Signal[bool]
	// sending counts the user's utterances that are not yet with the agent.
	sending *core.Signal[int]

	line *callLine
	// reader and read follow the replies: rows up to read are not read aloud (any more).
	reader replyReader
	read   int64
}

func newCallState(cx *core.Scope, app *AppState) *CallState {
	c := &CallState{
		app:        app,
		SessionID:  core.NewSignal(cx, ""),
		StartedAt:  core.NewSignal(cx, time.Time{}),
		MicOff:     core.NewSignal(cx, false),
		SpeakerOff: core.NewSignal(cx, false),
		Level:      core.NewSignal(cx, float32(0)),
		Caption:    core.NewSignal(cx, ""),
		Problem:    core.NewSignal(cx, ""),
		connected:  core.NewSignal(cx, false),
		hearing:    core.NewSignal(cx, false),
		speaking:   core.NewSignal(cx, false),
		sending:    core.NewSignal(cx, 0),
	}
	// A call ends with its session, and with its host.
	cx.Effect(func() {
		id, host := c.SessionID.Get(), app.ActiveHostID.Get()
		if id == "" {
			return
		}
		gone := c.line != nil && c.line.host != host
		if app.ConnStatus.Get() == "connected" {
			a := app.Session(id)
			gone = gone || a == nil || a.Archived
		}
		if gone {
			cx.Untrack(c.HangUp)
		}
	})
	cx.Cleanup(c.HangUp)
	return c
}

// Available reports whether the host and this device can hold a call (tracked).
func (c *CallState) Available() bool {
	info := c.app.ServerInfo.Get()
	return c.app.ConnStatus.Get() == "connected" && info.Features.VoiceCall && info.Access.Allows(protocol.PermWorkspaceWrite) && voice.Supported(c.app.Scope)
}

// active reports whether there is a call. The states that some tests build have none.
func (c *CallState) active() bool { return c != nil && c.line != nil }

// Phase is what the call is doing (tracked).
func (c *CallState) Phase() CallPhase {
	switch {
	case !c.connected.Get():
		return CallConnecting
	case c.hearing.Get():
		return CallHearing
	case c.speaking.Get():
		return CallSpeaking
	case c.sending.Get() > 0:
		return CallThinking
	}
	if a := c.app.Session(c.SessionID.Get()); a != nil && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing) {
		return CallThinking
	}
	return CallListening
}

// Start calls the agent of a session, ending a call with another one.
func (c *CallState) Start(sessionID string) {
	s := c.app
	cl := s.Client()
	if c.line != nil && c.SessionID.GetUntracked() == sessionID {
		return
	}
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	c.HangUp()
	// Only one of them can have the microphone.
	s.cancelRecording()
	s.StopAudioPlayback()

	l := &callLine{state: c, offline: errors.New(locales.DaemonNotConnected(s.Scope)), host: s.ActiveHostID.GetUntracked(), session: sessionID, mic: make(chan []int16, 256), done: make(chan struct{}), rate: callRate, channels: 1}
	l.ctx, l.cancel = context.WithCancel(context.Background())
	l.voice = newCallVoice(l.synthesize, func(err error) { l.post(func() { c.Problem.Set(err.Error()) }) })
	c.line = l
	c.reader = replyReader{}
	c.read = 0
	if rows := s.TimelineSignal(sessionID).GetUntracked(); len(rows) > 0 {
		c.read = rows[len(rows)-1].Sequence
	}
	s.Scope.Batch(func() {
		c.MicOff.Set(false)
		c.SpeakerOff.Set(false)
		c.Problem.Set("")
		c.Caption.Set("")
		c.Level.Set(0)
		c.sending.Set(0)
		c.connected.Set(false)
		c.SessionID.Set(sessionID)
	})
	// The replies arrive only for a conversation that was opened.
	s.openTimeline(sessionID)
	go l.connect(cl)
}

// HangUp ends the call. What the agent is working on goes on.
func (c *CallState) HangUp() {
	l := c.line
	if l == nil {
		return
	}
	c.line = nil
	l.close()
	c.app.Scope.Batch(func() {
		c.SessionID.Set("")
		c.connected.Set(false)
		c.hearing.Set(false)
		c.speaking.Set(false)
		c.sending.Set(0)
		c.Level.Set(0)
		c.Caption.Set("")
	})
}

// ToggleMic turns the microphone off or on.
func (c *CallState) ToggleMic() {
	if l := c.line; l != nil {
		off := !c.MicOff.GetUntracked()
		c.MicOff.Set(off)
		l.setMuted(off)
	}
}

// ToggleSpeaker silences the agent or lets it speak again, from its next sentence on.
func (c *CallState) ToggleSpeaker() {
	if l := c.line; l != nil {
		off := !c.SpeakerOff.GetUntracked()
		c.SpeakerOff.Set(off)
		if off {
			l.voice.hush()
		}
	}
}

// follow reads the replies of the session on the line aloud.
func (c *CallState) follow(ev protocol.SessionStreamEvent) {
	if !c.active() || ev.SessionID != c.line.session {
		return
	}
	if row := ev.Row; row != nil && !row.Retired && row.Sequence > c.read {
		reply := row.Item.Type == protocol.TimelineAssistantMessage && row.Item.Limit == nil
		if row.Sequence > c.reader.seq {
			// Whatever comes after a message ends it.
			c.say(true)
			c.reader = replyReader{}
		}
		if reply && (c.reader.seq == 0 || c.reader.seq == row.Sequence) {
			c.reader.seq, c.reader.text = row.Sequence, row.Item.Text
			c.say(false)
		}
	}
	switch ev.Type {
	case protocol.StreamTurnCompleted, protocol.StreamTurnFailed, protocol.StreamTurnCanceled:
		c.say(true)
	}
}

func (c *CallState) say(done bool) {
	if c.reader.seq == 0 {
		return
	}
	if words := c.reader.next(done); !c.SpeakerOff.GetUntracked() {
		c.line.voice.say(words)
	}
}

// interrupted stops reading the replies written so far, because the user speaks.
func (c *CallState) interrupted() {
	c.read = max(c.read, c.reader.seq)
	c.reader = replyReader{}
}

// callLine holds what one call uses. Its fields do not change once it is connected.
type callLine struct {
	state   *CallState
	host    string
	session string
	voice   *callVoice
	offline error // what a request without a connection fails with
	ctx     context.Context
	cancel  context.CancelFunc

	mic      chan []int16
	rate     int
	channels int
	echo     bool
	muted    atomic.Bool

	sound *voice.Session // used on the UI goroutine
	once  sync.Once
	done  chan struct{}
}

// post runs fn on the UI goroutine unless the call has ended by then.
func (l *callLine) post(fn func()) {
	l.state.app.Scope.Post(func() {
		if l.state.line == l {
			fn()
		}
	})
}

func (l *callLine) fail(err error) {
	l.post(func() {
		l.state.HangUp()
		l.state.app.NotifyError(err.Error())
	})
}

func (l *callLine) format() string {
	return "audio/pcm;rate=" + strconv.Itoa(l.rate) + ";bits=16"
}

func (l *callLine) connect(cl *client.Client) {
	// Opening a stream is how the daemon says that nobody is signed in to EveryAPI, before the microphone is on.
	ctx, cancel := context.WithTimeout(l.ctx, 20*time.Second)
	probe, err := cl.StartDictationStream(ctx, client.DictationStreamOptions{Site: protocol.SpeechSiteCall, Format: l.format()})
	cancel()
	if err != nil {
		l.fail(err)
		return
	}
	probe.Cancel()
	l.post(func() {
		// Asked before opening, which would hold the app up while the system's prompt is on screen. Opening tells a refusal.
		l.state.app.Scope.RequestPermission(core.PermissionMicrophone, func(core.PermissionStatus) {
			if l.state.line == l {
				l.open()
			}
		})
	})
}

// open turns the microphone and the speakers on. The sound session belongs to the app's scope, so it opens on the UI goroutine.
func (l *callLine) open() {
	sound, err := voice.Open(l.state.app.Scope, voice.Config{
		SampleRate:  callRate,
		Channels:    1,
		OnCapture:   l.capture,
		OnRender:    func(buf []float32) int { return l.voice.render(buf, l.channels) },
		OnInterrupt: l.fail,
	})
	if err != nil {
		l.fail(err)
		return
	}
	f := sound.Format()
	l.sound, l.rate, l.channels, l.echo = sound, f.SampleRate, f.Channels, !f.Processing.EchoCancellation
	go l.voice.run(l.done)
	go l.listen()
	if err := sound.Start(); err != nil {
		l.fail(err)
		return
	}
	sound.SetMuted(l.muted.Load())
	l.state.app.Scope.Batch(func() {
		l.state.StartedAt.Set(l.state.app.Scope.WallTime())
		l.state.connected.Set(true)
	})
}

func (l *callLine) close() {
	l.once.Do(func() {
		l.cancel()
		close(l.done)
		l.voice.hush()
		if l.sound != nil {
			l.sound.Close()
		}
	})
}

func (l *callLine) setMuted(off bool) {
	l.muted.Store(off)
	if l.sound != nil {
		l.sound.SetMuted(off)
	}
}

// capture runs on the audio thread.
func (l *callLine) capture(samples []float32) {
	select {
	case l.mic <- callMono(samples, l.channels):
	default:
	}
}

// listen cuts what the microphone hears into utterances and keeps the panel informed.
func (l *callLine) listen() {
	c := l.state
	turns := turnDetector{echo: l.echo}
	var lead []int16
	leadMax := int(callLeadIn.Seconds() * float64(l.rate))
	var utterance chan []int16
	push := func(samples []int16) {
		select {
		case utterance <- samples:
		default:
			// The daemon fell far behind.
		}
	}
	end := func() {
		if utterance != nil {
			close(utterance)
			utterance = nil
			l.post(func() { c.hearing.Set(false) })
		}
	}
	defer end()
	var peak float32
	var shown string
	var loud float32
	speaking := false
	tick := time.NewTicker(callTick)
	defer tick.Stop()
	for {
		select {
		case <-l.done:
			return
		case samples := <-l.mic:
			if l.muted.Load() {
				continue
			}
			level := soundLevel(samples)
			peak = max(peak, level)
			_, _, over := l.voice.now()
			began, ended := turns.hear(level, time.Duration(len(samples))*time.Second/time.Duration(l.rate), over)
			if began {
				l.voice.hush()
				utterance = make(chan []int16, 8192)
				push(lead)
				lead = nil
				go l.transcribe(utterance)
				l.post(func() {
					c.interrupted()
					c.hearing.Set(true)
					c.Problem.Set("")
					c.Caption.Set("")
				})
			}
			if utterance != nil {
				push(samples)
			} else if lead = append(lead, samples...); len(lead) > leadMax {
				lead = append([]int16(nil), lead[len(lead)-leadMax:]...)
			}
			if ended {
				end()
			}
		case <-tick.C:
			if l.muted.Load() && utterance != nil {
				// What was said until then counts.
				turns.reset()
				end()
			}
			words, level, now := l.voice.now()
			hearing := utterance != nil
			if hearing || !now {
				level = peak
			}
			peak = 0
			// Between two sentences the agent is still speaking.
			talks := now || speaking && !l.voice.idle()
			changed := talks != speaking
			speaking = talks
			caption := ""
			if now && words != shown {
				shown, caption = words, words
			} else if !talks {
				shown = ""
			}
			level = min(level*4, 1)
			if level < .02 {
				level = 0
			}
			// Nothing wakes the app up while it is quiet.
			if level == loud && !changed && caption == "" {
				continue
			}
			loud = level
			l.post(func() {
				c.Level.Set(level)
				if changed {
					c.speaking.Set(talks)
				}
				if caption != "" && !hearing {
					c.Caption.Set(caption)
				}
			})
		}
	}
}

// transcribe streams one utterance to the daemon and sends its words to the agent.
func (l *callLine) transcribe(utterance <-chan []int16) {
	c := l.state
	l.post(func() { c.sending.Update(func(n int) int { return n + 1 }) })
	err := l.converse(utterance)
	l.post(func() {
		c.sending.Update(func(n int) int { return max(n-1, 0) })
		if err != nil {
			c.Problem.Set(err.Error())
		}
	})
}

func (l *callLine) converse(utterance <-chan []int16) error {
	c := l.state
	cl := c.app.Client()
	if cl == nil {
		return l.offline
	}
	ctx, cancel := context.WithTimeout(l.ctx, callUtteranceMax+time.Minute)
	defer cancel()
	stream, err := cl.StartDictationStream(ctx, client.DictationStreamOptions{Site: protocol.SpeechSiteCall, Format: l.format(), OnPartial: func(text string) {
		l.post(func() { c.Caption.Set(text) })
	}})
	if err != nil {
		return err
	}
	var batch []int16
	for open := true; open; {
		var samples []int16
		select {
		case samples, open = <-utterance:
		case <-ctx.Done():
			stream.Cancel()
			return nil
		}
		batch = append(batch, samples...)
		if len(batch) >= l.rate/10 || !open && len(batch) > 0 {
			if err := stream.Send(ctx, batch); err != nil {
				stream.Cancel()
				return err
			}
			batch = batch[:0]
		}
	}
	text, err := stream.Finish(ctx)
	if l.ctx.Err() != nil {
		return nil
	}
	if text = strings.TrimSpace(text); err != nil || text == "" {
		return err
	}
	l.post(func() { c.Caption.Set(text) })
	// The user talks to the agent as it works, so the words join its turn instead of waiting for the end of it.
	_, err = cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: l.session, Text: text, ClientMessageID: newClientMessageID(), ActiveTurnBehavior: protocol.ActiveTurnSteer, Spoken: true})
	return err
}

func (l *callLine) synthesize(text string) ([]float32, error) {
	cl := l.state.app.Client()
	if cl == nil {
		return nil, l.offline
	}
	ctx, cancel := context.WithTimeout(l.ctx, 30*time.Second)
	defer cancel()
	res, err := cl.SpeechSynthesize(ctx, protocol.SpeechSynthesizeRequest{Text: text, Site: protocol.SpeechSiteCall})
	if err != nil {
		return nil, err
	}
	wav, err := base64.StdEncoding.DecodeString(res.AudioBase64)
	if err != nil {
		return nil, err
	}
	samples, rate, channels, err := decodeWAVFloat32(wav)
	if err != nil {
		return nil, err
	}
	return resampleMono(samples, channels, rate, l.rate), nil
}
