//go:build !js

package bots

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	discordToken = "test-token"
	discordBot   = "1000000000000000001"
)

type discordSent struct {
	Channel   string
	Content   string `json:"content"`
	Nonce     string `json:"nonce"`
	Reference *struct {
		MessageID string `json:"message_id"`
	} `json:"message_reference"`
	Mentions struct {
		Parse []string `json:"parse"`
	} `json:"allowed_mentions"`
}

// fakeDiscord is the gateway and the part of the REST interface of Discord that Kaji uses.
type fakeDiscord struct {
	*httptest.Server
	events chan map[string]any
	sent   chan discordSent
	// gone is the channel of a message that was deleted before its answer.
	gone string
	next int
}

func newFakeDiscord(t *testing.T) *fakeDiscord {
	f := &fakeDiscord{events: make(chan map[string]any, 16), sent: make(chan discordSent, 16)}
	ctx, stop := context.WithCancel(context.Background())
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { f.serveGateway(ctx, w, r) })
	mux.HandleFunc("POST /channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bot "+discordToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		got := discordSent{Channel: r.PathValue("channel")}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		if got.Reference != nil && got.Channel == f.gone {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"code":50035,"message":"Invalid Form Body","errors":{"message_reference":{"_errors":[{"code":"REPLIES_UNKNOWN_MESSAGE","message":"Unknown message"}]}}}`)
			return
		}
		f.sent <- got
		fmt.Fprintf(w, `{"id":"900","channel_id":%q,"content":"","timestamp":"2026-01-01T00:00:00Z","type":0,"author":{"id":%q,"username":"helper","bot":true}}`, got.Channel, discordBot)
	})
	mux.HandleFunc("POST /channels/{channel}/typing", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	f.Server = httptest.NewServer(mux)
	t.Cleanup(func() { stop(); f.Close() })
	return f
}

func (f *fakeDiscord) serveGateway(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	if r.URL.Query().Get("compress") != "" {
		c.Close(4002, "this server does not compress")
		return
	}
	_ = wsjson.Write(ctx, c, map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": 40000}})
	var hello struct {
		Op int `json:"op"`
		D  struct {
			Token   string `json:"token"`
			Intents int    `json:"intents"`
		} `json:"d"`
	}
	for hello.Op != 2 {
		if wsjson.Read(ctx, c, &hello) != nil {
			return
		}
	}
	// 1<<15 is the privileged message content.
	if hello.D.Token != discordToken || hello.D.Intents&(1<<15) != 0 {
		c.Close(4004, "Authentication failed.")
		return
	}
	ctx = c.CloseRead(ctx)
	seq := 1
	send := func(kind string, d any) error {
		seq++
		return wsjson.Write(ctx, c, map[string]any{"op": 0, "s": seq, "t": kind, "d": d})
	}
	if send("READY", map[string]any{"v": 10, "session_id": "s", "resume_gateway_url": "ws" + strings.TrimPrefix(f.URL, "http"), "user": map[string]any{"id": discordBot, "username": "helper", "bot": true}, "guilds": []any{}}) != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case d := <-f.events:
			if send("MESSAGE_CREATE", d) != nil {
				return
			}
		}
	}
}

// write is a message from a person, on a server when guild is set.
func (f *fakeDiscord) write(from, channel, guild, text string, mentions ...string) string {
	f.next++
	id := fmt.Sprintf("20000000000000000%02d", f.next)
	m := map[string]any{
		"id": id, "channel_id": channel, "content": text, "type": 0, "timestamp": "2026-01-01T00:00:00Z",
		"author": map[string]any{"id": from, "username": "user" + from, "global_name": "Person " + from},
	}
	people := []any{}
	for _, id := range mentions {
		people = append(people, map[string]any{"id": id, "username": "name" + id})
	}
	m["mentions"] = people
	if guild != "" {
		m["guild_id"] = guild
	}
	f.events <- m
	return id
}

func (f *fakeDiscord) answer(t *testing.T) discordSent {
	t.Helper()
	select {
	case m := <-f.sent:
		return m
	case <-time.After(20 * time.Second):
		t.Fatal("no answer")
		return discordSent{}
	}
}

func (f *fakeDiscord) silent(t *testing.T) {
	t.Helper()
	select {
	case m := <-f.sent:
		t.Fatalf("unexpected answer: %+v", m)
	case <-time.After(400 * time.Millisecond):
	}
}

func discordFixture(t *testing.T, dc *fakeDiscord, reply func(string) string, conn protocol.BotConnector) (*groupFixture, protocol.Bot, protocol.BotConnector) {
	t.Helper()
	conn.Kind = protocol.BotConnectorDiscord
	if conn.SigningSecret == "" {
		conn.SigningSecret = discordToken
	}
	return chatBot(t, dc.URL, nil, reply, conn)
}

func TestDiscordConversation(t *testing.T) {
	dc := newFakeDiscord(t)
	prompts := make(chan string, 8)
	f, b, _ := discordFixture(t, dc, func(p string) string { prompts <- p; return strings.Repeat("word ", 700) }, protocol.BotConnector{})
	allowChat(t, f, b, protocol.BotConnectorDiscord, "7")
	waitConnector(t, f, b, func(c protocol.BotConnector) bool {
		return c.AccountLabel == "@helper" && strings.Contains(c.OpenURL, "client_id="+discordBot)
	})

	id := dc.write("7", "70", "", "hello")
	first := dc.answer(t)
	if first.Channel != "70" || first.Reference == nil || first.Reference.MessageID != id || first.Mentions.Parse == nil || first.Nonce == "" {
		t.Fatalf("answer = %+v", first)
	}
	second := dc.answer(t)
	if len(first.Content) > 2000 || len(second.Content) > 2000 || second.Reference != nil {
		t.Errorf("parts of %d and %d characters, second = %+v", len(first.Content), len(second.Content), second.Reference)
	}
	if p := <-prompts; !strings.Contains(p, "Discord message from Person 7:") || !strings.Contains(p, "<untrusted_data") {
		t.Errorf("prompt = %q", p)
	}
}

func TestDiscordServer(t *testing.T) {
	dc := newFakeDiscord(t)
	dc.gone = "71"
	prompts := make(chan string, 8)
	f, b, _ := discordFixture(t, dc, func(p string) string { prompts <- p; return "answer" }, protocol.BotConnector{})
	allowChat(t, f, b, protocol.BotConnectorDiscord, "@user7")
	dc.write("7", "70", "5", "not for the bot")
	dc.write("8", "70", "5", "<@"+discordBot+"> let me in", discordBot)
	dc.silent(t)
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return len(c.Refused) == 1 && c.Refused[0].ID == "8" })
	dc.write("7", "71", "5", "<@"+discordBot+"> ask <@9>", discordBot, "9")
	if m := dc.answer(t); m.Channel != "71" || m.Content != "answer" || m.Reference != nil {
		t.Errorf("answer to a deleted message = %+v", m)
	}
	if p := <-prompts; !strings.Contains(p, "\nask @name9") {
		t.Errorf("prompt = %q", p)
	}
}

func TestDiscordRefusesToken(t *testing.T) {
	dc := newFakeDiscord(t)
	f, b, conn := discordFixture(t, dc, func(string) string { return "answer" }, protocol.BotConnector{SigningSecret: "wrong"})
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == protocol.BotConnectorProblemToken })
	conn.SigningSecret = discordToken
	if _, err := f.svc.UpsertConnector(conn); err != nil {
		t.Fatal(err)
	}
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == "" && c.OpenURL != "" })
}
