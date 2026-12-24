//go:build !js

// Package nsgobottest is a scripted NSGo Bot for tests. It speaks the bot's real protocol, TLS and Agio's wire included, without a model.
package nsgobottest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	agio "github.com/nsgo-dev/nsgo-agio"
	"github.com/nsgo-dev/nsgo-agio/agent"
	"github.com/nsgo-dev/nsgo-agio/transcript"
	"github.com/nsgo-dev/nsgo-agio/wire"
)

const (
	conversation = "bot"
	token        = "nsgo-bot-test-token"
)

// Bot is a running server. Its conversation changes only through its methods and what clients send.
type Bot struct {
	// Addr is the host and port, Host only the host.
	Addr, Host string
	// OnMessage runs on a goroutine of its own for every message taken up as a turn.
	OnMessage func(b *Bot, turn, text string)

	fingerprint string
	port        int
	listener    net.Listener

	mu       sync.Mutex
	conv     agio.Conversation
	noModel  bool
	hold     bool
	refusal  string
	token    string
	turns    int
	stops    int
	watchers map[int]func()
	watch    int
	conns    map[net.Conn]bool
}

// Start runs a bot until the test ends.
func Start(t testing.TB, onMessage func(b *Bot, turn, text string)) *Bot {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	config := &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{"nsgo-bot-chat/1"}, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	l, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	addr := l.Addr().(*net.TCPAddr)
	b := &Bot{Addr: addr.String(), Host: addr.IP.String(), OnMessage: onMessage, fingerprint: hex.EncodeToString(sum[:]), port: addr.Port, listener: l, token: token, watchers: make(map[int]func()), conns: make(map[net.Conn]bool), conv: agio.Conversation{ID: conversation, Model: agent.Key(agent.Builtin, "studio-large"), ContextWindow: 100000}}
	go b.accept()
	t.Cleanup(func() {
		l.Close()
		b.Disconnect()
	})
	return b
}

// Access is what `nsgo-bot-server connect` prints.
func (b *Bot) Access() string {
	data, _ := json.Marshal(map[string]any{"port": b.port, "fingerprint": b.fingerprint, "token": token})
	return string(data)
}

func (b *Bot) accept() {
	for {
		conn, err := b.listener.Accept()
		if err != nil {
			return
		}
		b.mu.Lock()
		b.conns[conn] = true
		b.mu.Unlock()
		go func() {
			defer conn.Close()
			if b.open(conn) {
				_ = wire.Serve(backend{b: b}, conn, "")
			}
			b.mu.Lock()
			delete(b.conns, conn)
			b.mu.Unlock()
		}()
	}
}

// open reads the token and answers it.
func (b *Bot) open(conn net.Conn) bool {
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return false
	}
	got := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err := io.ReadFull(conn, got); err != nil {
		return false
	}
	b.mu.Lock()
	want, refusal := b.token, b.refusal
	b.mu.Unlock()
	answer := []byte{0}
	switch {
	case string(got) != want:
		answer = []byte{2}
	case refusal != "":
		answer = append(binary.BigEndian.AppendUint16([]byte{1}, uint16(len(refusal))), refusal...)
	}
	_, err := conn.Write(answer)
	return err == nil && answer[0] == 0
}

// Disconnect drops every connection, as a network does. Clients may connect again.
func (b *Bot) Disconnect() {
	b.mu.Lock()
	conns := b.conns
	b.conns = make(map[net.Conn]bool)
	b.mu.Unlock()
	for conn := range conns {
		conn.Close()
	}
}

// Refuse has the bot answer new connections with reason, or serve them again when it is empty.
func (b *Bot) Refuse(reason string) {
	b.mu.Lock()
	b.refusal = reason
	b.mu.Unlock()
}

// ChangeToken invalidates the access code.
func (b *Bot) ChangeToken() {
	b.mu.Lock()
	b.token = "another " + token
	b.mu.Unlock()
}

// RemoveModel takes the model away, without which the bot refuses messages.
func (b *Bot) RemoveModel() { b.change(func() { b.noModel = true }) }

// HoldMessages has messages wait without a turn, as while the bot is in the middle of something.
func (b *Bot) HoldMessages() {
	b.mu.Lock()
	b.hold = true
	b.mu.Unlock()
}

// SetRunning says whether the bot works on something.
func (b *Bot) SetRunning(running bool) { b.change(func() { b.conv.Running = running }) }

// Restart drops the connections and reads the conversation anew, as a restart of the server does: a turn's ID then says where it stands in the history, and is the same after the next restart.
func (b *Bot) Restart() {
	b.change(func() {
		for i, t := range b.conv.Turns {
			t.ID = fmt.Sprintf("history-%d", i)
			t.Finish(transcript.Cancelled, time.Now())
		}
		b.conv.Running = false
	})
	b.Disconnect()
}

// Stops counts how often a client stopped the bot.
func (b *Bot) Stops() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stops
}

// Prompts are the messages of all turns.
func (b *Bot) Prompts() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, t := range b.conv.Turns {
		out = append(out, t.Prompt)
	}
	return out
}

// Begin adds a running turn for prompt, as if some client had sent it, and returns its ID.
func (b *Bot) Begin(prompt string) (turn string) {
	b.change(func() { turn = b.begin(prompt) })
	return turn
}

// begin needs mu.
func (b *Bot) begin(prompt string) string {
	for _, t := range b.conv.Turns {
		t.Finish(transcript.Completed, time.Now())
	}
	b.turns++
	id := fmt.Sprintf("turn-%d", b.turns)
	b.conv.Turns = append(b.conv.Turns, transcript.New(id, prompt, nil, time.Now()))
	b.conv.Running, b.conv.Updated = true, time.Now()
	return id
}

// Apply folds an event of the agent into a turn.
func (b *Bot) Apply(turn string, e agent.Event) {
	b.change(func() {
		if t := b.turn(turn); t != nil {
			t.Apply(e)
		}
	})
}

// Say streams text as one segment, in two parts.
func (b *Bot) Say(turn, segment, text string) {
	half := len(text) / 2
	b.Apply(turn, agent.Event{Type: agent.TextDelta, Segment: segment, Text: text[:half]})
	b.Apply(turn, agent.Event{Type: agent.TextDelta, Segment: segment, Text: text[half:]})
	b.Apply(turn, agent.Event{Type: agent.TextDone, Segment: segment, Text: text})
}

// Run shows a finished shell command.
func (b *Bot) Run(turn, segment, what, output string) {
	b.Apply(turn, agent.Event{Type: agent.ToolStart, Segment: segment, Tool: "bash", Preview: what})
	b.Apply(turn, agent.Event{Type: agent.ToolEnd, Segment: segment, Tool: "bash", Text: output})
}

// Finish settles a turn, failed when problem is not empty.
func (b *Bot) Finish(turn, problem string) {
	b.change(func() {
		t := b.turn(turn)
		if t == nil {
			return
		}
		t.Err = problem
		t.Finish(transcript.Completed, time.Now())
		b.conv.Running = false
	})
}

func (b *Bot) turn(id string) *transcript.Turn {
	i := slices.IndexFunc(b.conv.Turns, func(t *transcript.Turn) bool { return t.ID == id })
	if i < 0 {
		return nil
	}
	return b.conv.Turns[i]
}

func (b *Bot) change(fn func()) {
	b.mu.Lock()
	fn()
	watchers := make([]func(), 0, len(b.watchers))
	for _, w := range b.watchers {
		watchers = append(watchers, w)
	}
	b.mu.Unlock()
	for _, w := range watchers {
		w()
	}
}

// backend serves the bot's conversation. What it leaves out panics, as clients must not ask for it.
type backend struct {
	agio.Backend
	b *Bot
}

func (s backend) State() agio.State {
	b := s.b
	b.mu.Lock()
	defer b.mu.Unlock()
	conv := b.conv
	conv.Turns = transcript.Clone(b.conv.Turns)
	conv.Queued = slices.Clone(b.conv.Queued)
	st := agio.State{Conversations: []*agio.Conversation{&conv}}
	if !b.noModel {
		st.Tools = []agio.Tool{{Tool: agent.Builtin, Path: "builtin", Catalog: agent.Catalog{Models: []agent.Model{{Tool: agent.Builtin, ID: "studio-large", Name: "Studio Large", ContextWindow: 100000}}}}}
	}
	return st
}

func (s backend) Watch(fn func()) (stop func()) {
	b := s.b
	b.mu.Lock()
	defer b.mu.Unlock()
	b.watch++
	id := b.watch
	b.watchers[id] = fn
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.watchers, id)
	}
}

func (s backend) Send(id string, m agio.Message) error {
	b := s.b
	b.mu.Lock()
	noModel, hold := b.noModel, b.hold
	b.mu.Unlock()
	switch {
	case id != conversation:
		return errors.New("no such conversation")
	case noModel:
		return errors.New("no model is set yet")
	case hold:
		return nil
	}
	turn := b.Begin(m.Text)
	if b.OnMessage != nil {
		go b.OnMessage(b, turn, m.Text)
	}
	return nil
}

func (s backend) Stop(string) error {
	s.b.change(func() {
		s.b.stops++
		for _, t := range s.b.conv.Turns {
			t.Finish(transcript.Cancelled, time.Now())
		}
		s.b.conv.Running = false
	})
	return nil
}
