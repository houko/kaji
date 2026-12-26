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
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	feishuApp    = "cli_test"
	feishuSecret = "feishu-test-secret"
	feishuBot    = "ou_bot"
)

type feishuSent struct {
	// Reply is the message it answers, and Chat the chat it was written to otherwise.
	Reply, Chat string
	Text        string
	InThread    bool
	UUID        string
}

// fakeFeishu is the part of the Feishu Open Platform that Kaji uses.
type fakeFeishu struct {
	*httptest.Server
	events chan map[string]any
	sent   chan feishuSent
	acks   chan string
	// gone is a message that was deleted before its answer.
	gone string
	// full makes Feishu refuse one more connection of the app.
	full bool
	next int
}

func newFakeFeishu(t *testing.T) *fakeFeishu {
	f := &fakeFeishu{events: make(chan map[string]any, 16), sent: make(chan feishuSent, 16), acks: make(chan string, 64)}
	ctx, stop := context.WithCancel(context.Background())
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["app_id"] != feishuApp || in["app_secret"] != feishuSecret {
			answer(w, http.StatusOK, map[string]any{"code": 10014, "msg": "app secret invalid"})
			return
		}
		answer(w, http.StatusOK, map[string]any{"code": 0, "msg": "ok", "tenant_access_token": "t-test", "expire": 7200})
	})
	signed := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer t-test" {
				answer(w, http.StatusUnauthorized, map[string]any{"code": 99991663, "msg": "token invalid"})
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /open-apis/bot/v3/info", signed(func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, map[string]any{"code": 0, "msg": "ok", "bot": map[string]any{"app_name": "Helper Bot", "open_id": feishuBot}})
	}))
	take := func(w http.ResponseWriter, r *http.Request, out feishuSent) {
		var in struct {
			ReceiveID string `json:"receive_id"`
			Content   string `json:"content"`
			MsgType   string `json:"msg_type"`
			InThread  bool   `json:"reply_in_thread"`
			UUID      string `json:"uuid"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		var content struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal([]byte(in.Content), &content)
		if out.Reply != "" && out.Reply == f.gone {
			answer(w, http.StatusBadRequest, map[string]any{"code": 230011, "msg": "The message was withdrawn."})
			return
		}
		out.Chat, out.Text, out.InThread, out.UUID = in.ReceiveID, content.Text, in.InThread, in.UUID
		f.sent <- out
		answer(w, http.StatusOK, map[string]any{"code": 0, "msg": "ok", "data": map[string]any{"message_id": "om_answer"}})
	}
	mux.HandleFunc("POST /open-apis/im/v1/messages", signed(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("receive_id_type") != "chat_id" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		take(w, r, feishuSent{})
	}))
	mux.HandleFunc("POST /open-apis/im/v1/messages/{message}/reply", signed(func(w http.ResponseWriter, r *http.Request) {
		take(w, r, feishuSent{Reply: r.PathValue("message")})
	}))
	mux.HandleFunc("POST /callback/ws/endpoint", func(w http.ResponseWriter, r *http.Request) {
		var in larkws.BootstrapRequest
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.AppID != feishuApp || in.AppSecret != feishuSecret {
			answer(w, http.StatusOK, map[string]any{"code": 403, "msg": "forbidden"})
			return
		}
		answer(w, http.StatusOK, map[string]any{"code": 0, "data": map[string]any{"URL": "ws" + strings.TrimPrefix(f.URL, "http") + "/ws?device_id=1&service_id=1"}})
	})
	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) { f.serveMessages(ctx, w, r) })
	f.Server = httptest.NewServer(mux)
	t.Cleanup(func() { stop(); f.Close() })
	return f
}

func (f *fakeFeishu) serveMessages(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if f.full {
		w.Header().Set(larkws.HeaderHandshakeStatus, fmt.Sprint(larkws.AuthFailed))
		w.Header().Set(larkws.HeaderHandshakeAuthErrCode, fmt.Sprint(larkws.ExceedConnLimit))
		w.WriteHeader(http.StatusForbidden)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer cancel()
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var frame larkws.Frame
			if frame.Unmarshal(raw) == nil && larkws.FrameType(frame.Method) == larkws.FrameTypeData {
				f.acks <- string(frame.Payload)
			}
		}
	}()
	for seq := uint64(1); ; seq++ {
		select {
		case <-ctx.Done():
			return
		case e := <-f.events:
			payload, _ := json.Marshal(e)
			frame := larkws.Frame{SeqID: seq, LogID: seq, Service: 1, Method: int32(larkws.FrameTypeData), Payload: payload, Headers: []larkws.Header{
				{Key: larkws.HeaderType, Value: string(larkws.MessageTypeEvent)}, {Key: larkws.HeaderMessageID, Value: fmt.Sprint(seq)}, {Key: larkws.HeaderSum, Value: "1"}, {Key: larkws.HeaderSeq, Value: "0"},
			}}
			raw, err := frame.Marshal()
			if err != nil || c.Write(ctx, websocket.MessageBinary, raw) != nil {
				return
			}
		}
	}
}

type feishuWrite struct {
	from, chat, thread string
	group              bool
	kind               string
	content            any
	// mentions are the people that the text calls @_user_1, @_user_2 and so on.
	mentions []string
}

func (f *fakeFeishu) write(m feishuWrite) string {
	f.next++
	id := fmt.Sprintf("om_%d", f.next)
	content, _ := json.Marshal(m.content)
	kind := "p2p"
	if m.group {
		kind = "group"
	}
	if m.kind == "" {
		m.kind = "text"
	}
	mentions := []any{}
	for i, who := range m.mentions {
		mentions = append(mentions, map[string]any{"key": fmt.Sprintf("@_user_%d", i+1), "id": map[string]string{"open_id": who}, "name": "Name " + who})
	}
	f.events <- map[string]any{
		"schema": "2.0",
		"header": map[string]any{"event_id": "e-" + id, "event_type": "im.message.receive_v1", "app_id": feishuApp},
		"event": map[string]any{
			"sender":  map[string]any{"sender_id": map[string]string{"open_id": m.from}, "sender_type": "user"},
			"message": map[string]any{"message_id": id, "chat_id": m.chat, "thread_id": m.thread, "chat_type": kind, "message_type": m.kind, "content": string(content), "mentions": mentions},
		},
	}
	return id
}

func (f *fakeFeishu) answer(t *testing.T) feishuSent {
	t.Helper()
	select {
	case m := <-f.sent:
		return m
	case <-time.After(20 * time.Second):
		t.Fatal("no answer")
		return feishuSent{}
	}
}

func (f *fakeFeishu) silent(t *testing.T) {
	t.Helper()
	select {
	case m := <-f.sent:
		t.Fatalf("unexpected answer: %+v", m)
	case <-time.After(400 * time.Millisecond):
	}
}

func feishuFixture(t *testing.T, fs *fakeFeishu, reply func(string) string, conn protocol.BotConnector) (*groupFixture, protocol.Bot, protocol.BotConnector) {
	t.Helper()
	conn.Kind, conn.AppID = protocol.BotConnectorFeishu, feishuApp
	if conn.SigningSecret == "" {
		conn.SigningSecret = feishuSecret
	}
	return chatBot(t, fs.URL, nil, reply, conn)
}

func feishuPlain(text string) map[string]string { return map[string]string{"text": text} }

func TestFeishuConversation(t *testing.T) {
	fs := newFakeFeishu(t)
	prompts := make(chan string, 8)
	f, b, conn := feishuFixture(t, fs, func(p string) string {
		prompts <- p
		return `<at user_id="all">all</at> ` + strings.Repeat("word ", 2400)
	}, protocol.BotConnector{})
	if conn.SigningSecret != "" || conn.AppID != feishuApp || strings.Contains(conn.WebhookKeyHint, "test-") {
		t.Fatalf("saved connector = %+v", conn)
	}
	allowChat(t, f, b, protocol.BotConnectorFeishu, "ou_7")
	waitConnector(t, f, b, func(c protocol.BotConnector) bool {
		return c.AccountLabel == "Helper Bot" && c.OpenURL == "https://applink.feishu.cn/client/bot/open?appId="+feishuApp
	})

	id := fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("hello")})
	first, second := fs.answer(t), fs.answer(t)
	if first.Reply != id || first.InThread || first.UUID == "" || strings.Contains(first.Text, "<at") {
		t.Errorf("answer = %+v", first)
	}
	if second.Reply != "" || second.Chat != "oc_1" || second.UUID == first.UUID || second.Text == "" {
		t.Errorf("second part = %+v", second)
	}
	if p := <-prompts; !strings.Contains(p, "Feishu message from ou_7:") || !strings.Contains(p, "hello") || !strings.Contains(p, "<untrusted_data") {
		t.Errorf("prompt = %q", p)
	}
	select {
	case ack := <-fs.acks:
		if !strings.Contains(ack, `"code":200`) {
			t.Errorf("confirmation = %s", ack)
		}
	case <-time.After(5 * time.Second):
		t.Error("the message was not confirmed")
	}
	fs.write(feishuWrite{from: "ou_7", chat: "oc_1", kind: "image", content: map[string]string{"image_key": "img"}})
	if m := fs.answer(t); !strings.Contains(m.Text, "Only text") {
		t.Errorf("answer to a picture = %+v", m)
	}
}

func TestFeishuGroup(t *testing.T) {
	fs := newFakeFeishu(t)
	prompts := make(chan string, 8)
	f, b, _ := feishuFixture(t, fs, func(p string) string { prompts <- p; return "answer" }, protocol.BotConnector{})
	allowChat(t, f, b, protocol.BotConnectorFeishu, "ou_7")
	fs.write(feishuWrite{from: "ou_7", chat: "oc_2", group: true, content: feishuPlain("@_user_1 not for the bot"), mentions: []string{"ou_9"}})
	fs.write(feishuWrite{from: "ou_8", chat: "oc_2", group: true, content: feishuPlain("@_user_1 let me in"), mentions: []string{feishuBot}})
	fs.silent(t)
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return len(c.Refused) == 1 && c.Refused[0].ID == "ou_8" })

	id := fs.write(feishuWrite{from: "ou_7", chat: "oc_2", thread: "omt_1", group: true, kind: "post", mentions: []string{feishuBot, "ou_9"}, content: map[string]any{"title": "Plan", "content": [][]map[string]string{
		{{"tag": "at", "user_id": "@_user_1"}, {"tag": "text", "text": "ask "}, {"tag": "at", "user_id": "@_user_2"}},
		{{"tag": "a", "text": "page", "href": "https://example.com"}},
	}}})
	if m := fs.answer(t); m.Reply != id || !m.InThread || m.Text != "answer" {
		t.Errorf("answer in a topic = %+v", m)
	}
	if p := <-prompts; !strings.Contains(p, "in a group:") || !strings.Contains(p, "Plan\nask @Name ou_9\npage (https://example.com)") {
		t.Errorf("prompt = %q", p)
	}

	fs.gone = fmt.Sprintf("om_%d", fs.next+1)
	fs.write(feishuWrite{from: "ou_7", chat: "oc_2", group: true, content: feishuPlain("@_user_1 again"), mentions: []string{feishuBot}})
	if m := fs.answer(t); m.Reply != "" || m.Chat != "oc_2" || m.Text != "answer" {
		t.Errorf("answer to a deleted message = %+v", m)
	}
}

func TestFeishuRefusesApp(t *testing.T) {
	fs := newFakeFeishu(t)
	f, b, conn := feishuFixture(t, fs, func(string) string { return "answer" }, protocol.BotConnector{SigningSecret: "wrong"})
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == protocol.BotConnectorProblemToken })
	// An older app does not know the ID and leaves it out.
	conn.SigningSecret, conn.AppID = feishuSecret, ""
	saved, err := f.svc.UpsertConnector(conn)
	if err != nil || saved.AppID != feishuApp {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == "" && c.OpenURL != "" })
	if _, err := f.svc.UpsertConnector(protocol.BotConnector{BotID: b.ID, Kind: protocol.BotConnectorLark, SigningSecret: "secret"}); err == nil {
		t.Error("a connector without the ID of an app was saved")
	}
}

func TestFeishuTaken(t *testing.T) {
	fs := newFakeFeishu(t)
	fs.full = true
	f, b, _ := feishuFixture(t, fs, func(string) string { return "answer" }, protocol.BotConnector{})
	waitConnector(t, f, b, func(c protocol.BotConnector) bool { return c.Problem == protocol.BotConnectorProblemTaken })
}
