//go:build !js

package chatapp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

const (
	// feishuLimit keeps a message readable. Feishu itself takes 150 KB.
	feishuLimit   = 10_000
	feishuTimeout = 30 * time.Second
)

// Codes of Feishu's answers.
const (
	feishuBadApp     = 10003
	feishuBadSecret  = 10014
	feishuTooMany    = 99991400
	feishuChatBusy   = 230020
	feishuGone       = 230011
	feishuInternal   = 1500
	feishuInternalIM = 230049
)

type feishu struct {
	id, secret, server string
	page               string
	config             *larkcore.Config
	im                 *larkim.V1
}

// NewFeishu is the bot of an app from the Feishu developer console. server replaces the address of Feishu, for tests.
func NewFeishu(appID, secret, server string) App {
	return newFeishu(appID, secret, server, lark.FeishuBaseUrl, "https://applink.feishu.cn")
}

// NewLark is the same for Lark, the service outside of China, which has its own accounts.
func NewLark(appID, secret, server string) App {
	return newFeishu(appID, secret, server, lark.LarkBaseUrl, "https://applink.larksuite.com")
}

func newFeishu(appID, secret, server, home, links string) App {
	if server == "" {
		server = home
	}
	config := &larkcore.Config{
		BaseUrl: server, AppId: appID, AppSecret: secret, AppType: larkcore.AppTypeSelfBuilt, EnableTokenCache: true,
		HttpClient: &http.Client{Timeout: feishuTimeout}, Logger: quietLark{}, LogLevel: larkcore.LogLevelError,
	}
	larkcore.NewSerialization(config)
	return &feishu{
		id: appID, secret: secret, server: server, config: config, im: larkim.New(config),
		page: links + "/client/bot/open?appId=" + url.QueryEscape(appID),
	}
}

// quietLark drops what the library logs, which holds the messages of the chats.
type quietLark struct{}

func (quietLark) Debug(context.Context, ...any) {}
func (quietLark) Info(context.Context, ...any)  {}
func (quietLark) Warn(context.Context, ...any)  {}
func (quietLark) Error(context.Context, ...any) {}

type feishuAccount struct {
	Name   string `json:"app_name"`
	OpenID string `json:"open_id"`
}

func (f *feishu) Listen(ctx context.Context, ready func(Account), got func(Message)) error {
	var me feishuAccount
	if err := untilAnswered(ctx, func() (err error) {
		me, err = f.account(ctx)
		return err
	}, feishuRefusal); err != nil || ctx.Err() != nil {
		return err
	}
	// Feishu sends a message again when it was not confirmed within three seconds.
	take, stop := inOrder(ctx, got)
	defer stop()
	events := dispatcher.NewEventDispatcher("", "").OnP2MessageReceiveV1(func(_ context.Context, e *larkim.P2MessageReceiveV1) error {
		if m, ok := feishuMessage(e, me.OpenID); ok {
			take(m)
		}
		return nil
	})
	events.InitConfig(larkevent.WithLogger(quietLark{}))
	connected := func() { ready(Account{Name: me.Name, URL: f.page}) }
	client := larkws.NewClient(f.id, f.secret,
		larkws.WithDomain(f.server),
		larkws.WithLogger(quietLark{}),
		larkws.WithEventHandler(events),
		larkws.WithOnReady(connected),
		larkws.WithOnReconnected(connected),
	)
	// It connects again by itself until ctx ends, except when Feishu refused the app.
	err := client.Start(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if refused, ok := errors.AsType[*larkws.ClientError](err); ok {
		// AuthFailed comes only with too many connections of one app.
		if refused.Code == larkws.AuthFailed || refused.Code == larkws.ExceedConnLimit {
			return ErrTaken
		}
		return fmt.Errorf("%w: %w", ErrToken, err)
	}
	return err
}

// account asks who the bot is. Only its ID tells whether a message in a group mentions it.
func (f *feishu) account(ctx context.Context) (feishuAccount, error) {
	resp, err := larkcore.Request(ctx, &larkcore.ApiReq{
		HttpMethod: http.MethodGet, ApiPath: "/open-apis/bot/v3/info",
		SupportedAccessTokenTypes: []larkcore.AccessTokenType{larkcore.AccessTokenTypeTenant},
	}, f.config)
	if err != nil {
		return feishuAccount{}, err
	}
	var out struct {
		larkcore.CodeError
		Bot feishuAccount `json:"bot"`
	}
	if err := json.Unmarshal(resp.RawBody, &out); err != nil {
		return feishuAccount{}, fmt.Errorf("the service answered with status %d", resp.StatusCode)
	}
	if out.Code != 0 {
		return feishuAccount{}, out.CodeError
	}
	return out.Bot, nil
}

func feishuRefusal(err error) error {
	if refused, ok := errors.AsType[larkcore.CodeError](err); ok && !feishuLater(refused.Code) {
		return fmt.Errorf("%w: %w", ErrToken, err)
	}
	return nil
}

func feishuLater(code int) bool {
	switch code {
	case feishuTooMany, feishuChatBusy, feishuInternal, feishuInternalIM:
		return true
	}
	return false
}

func feishuMessage(e *larkim.P2MessageReceiveV1, me string) (Message, bool) {
	if e == nil || e.Event == nil || e.Event.Message == nil || e.Event.Sender == nil || e.Event.Sender.SenderId == nil {
		return Message{}, false
	}
	m, from := e.Event.Message, larkcore.StringValue(e.Event.Sender.SenderId.OpenId)
	if from == "" || larkcore.StringValue(e.Event.Sender.SenderType) != "user" {
		return Message{}, false
	}
	out := Message{
		Address: Address{Chat: larkcore.StringValue(m.ChatId), Thread: larkcore.StringValue(m.ThreadId), Message: larkcore.StringValue(m.MessageId)},
		From:    Person{ID: from},
	}
	mentioned := false
	var names []string
	// From the last one, because @_user_1 is also the start of @_user_10.
	for _, who := range slices.Backward(m.Mentions) {
		name := "@" + larkcore.StringValue(who.Name)
		if who.Id != nil && me != "" && larkcore.StringValue(who.Id.OpenId) == me {
			mentioned, name = true, ""
		}
		names = append(names, larkcore.StringValue(who.Key), name)
	}
	if larkcore.StringValue(m.ChatType) != "p2p" {
		if !mentioned {
			return Message{}, false
		}
		out.Place = "a group"
	}
	text := feishuText(larkcore.StringValue(m.MessageType), larkcore.StringValue(m.Content))
	out.Text = strings.TrimSpace(strings.NewReplacer(names...).Replace(text))
	return out, true
}

// feishuText is the text of a plain or a formatted message, and empty for every other kind.
func feishuText(kind, content string) string {
	switch kind {
	case "text":
		var body struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal([]byte(content), &body)
		return body.Text
	case "post":
		var body struct {
			Title   string `json:"title"`
			Content [][]struct {
				Tag    string `json:"tag"`
				Text   string `json:"text"`
				Href   string `json:"href"`
				UserID string `json:"user_id"`
			} `json:"content"`
		}
		_ = json.Unmarshal([]byte(content), &body)
		lines := []string{body.Title}
		for _, parts := range body.Content {
			var line strings.Builder
			for _, p := range parts {
				switch p.Tag {
				case "at":
					line.WriteString(p.UserID)
				case "a":
					fmt.Fprintf(&line, "%s (%s)", p.Text, p.Href)
				default:
					line.WriteString(p.Text)
				}
			}
			lines = append(lines, line.String())
		}
		return strings.Join(lines, "\n")
	}
	return ""
}

// feishuTag is how a text calls a person or everybody, which an answer must not do.
var feishuTag = regexp.MustCompile(`(?i)<(/?at\b)`)

func (f *feishu) Send(ctx context.Context, to Address, text string) error {
	for i, part := range split(feishuTag.ReplaceAllString(text, "<\u200b$1"), feishuLimit) {
		content, err := json.Marshal(map[string]string{"text": part})
		if err != nil {
			return err
		}
		// The same one again lets Feishu drop a message that arrived although the call failed.
		once := rand.Text()
		reply := func() error {
			resp, err := f.im.Message.Reply(ctx, larkim.NewReplyMessageReqBuilder().MessageId(to.Message).Body(
				larkim.NewReplyMessageReqBodyBuilder().MsgType(larkim.MsgTypeText).Content(string(content)).ReplyInThread(to.Thread != "").Uuid(once).Build(),
			).Build())
			if err == nil && !resp.Success() {
				err = resp.CodeError
			}
			return err
		}
		write := func() error {
			resp, err := f.im.Message.Create(ctx, larkim.NewCreateMessageReqBuilder().ReceiveIdType(larkim.CreateMessageV1ReceiveIDTypeChatId).Body(
				larkim.NewCreateMessageReqBodyBuilder().ReceiveId(to.Chat).MsgType(larkim.MsgTypeText).Content(string(content)).Uuid(once).Build(),
			).Build())
			if err == nil && !resp.Success() {
				err = resp.CodeError
			}
			return err
		}
		// Only a reply stays in a topic. Elsewhere the first part says what it answers.
		if i == 0 || to.Thread != "" {
			err = withRetry(ctx, reply, feishuAgain)
			if refused, ok := errors.AsType[larkcore.CodeError](err); !ok || refused.Code != feishuGone {
				if err != nil {
					return err
				}
				continue
			}
			// The message it answers was deleted meanwhile.
		}
		if err := withRetry(ctx, write, feishuAgain); err != nil {
			return err
		}
	}
	return nil
}

// feishuAgain reports whether a call that failed can work later.
func feishuAgain(err error) (bool, time.Duration) {
	refused, ok := errors.AsType[larkcore.CodeError](err)
	return !ok || feishuLater(refused.Code), 0
}

// Typing does nothing: Feishu has no sign for it.
func (f *feishu) Typing(context.Context, Address) error { return errNoTyping }
