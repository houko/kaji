//go:build !js

package chatapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/open-dingtalk/dingtalk-stream-sdk-go/chatbot"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/client"
)

const (
	dingtalkHome = "https://api.dingtalk.com"
	// dingtalkLimit stays below the 20,000 bytes that DingTalk takes in one message, also for Chinese.
	dingtalkLimit   = 5000
	dingtalkTimeout = 30 * time.Second
	// dingtalkEarly is how long before its end a token or an answer address is no longer used.
	dingtalkEarly = time.Minute
	// dingtalkBusy is DingTalk's code for too many messages in a minute.
	dingtalkBusy = 130101
)

type dingtalk struct {
	id, secret, server string
	http               *http.Client

	mu           sync.Mutex
	token        string
	tokenExpires time.Time
	// replies are per conversation the address under which DingTalk takes answers for a while after a message.
	replies map[string]dingtalkReply
}

type dingtalkReply struct {
	url     string
	expires time.Time
}

// NewDingTalk is the robot of an app from the DingTalk developer console. server replaces the address of DingTalk, for tests.
func NewDingTalk(clientID, secret, server string) App {
	if server == "" {
		server = dingtalkHome
	}
	return &dingtalk{id: clientID, secret: secret, server: server, http: &http.Client{Timeout: dingtalkTimeout}, replies: map[string]dingtalkReply{}}
}

func (d *dingtalk) Listen(ctx context.Context, ready func(Account), got func(Message)) error {
	// The library does not say why it was turned away, so the token comes first.
	if err := untilAnswered(ctx, func() error {
		_, err := d.accessToken(ctx)
		return err
	}, dingtalkRefusal); err != nil || ctx.Err() != nil {
		return err
	}
	take, stop := inOrder(ctx, got)
	defer stop()
	stream := client.NewStreamClient(
		client.WithAppCredential(client.NewAppCredentialConfig(d.id, d.secret)),
		client.WithOpenApiHost(d.server),
	)
	stream.RegisterChatBotCallbackRouter(func(_ context.Context, in *chatbot.BotCallbackDataModel) ([]byte, error) {
		if m, ok := dingtalkMessage(in); ok {
			d.keepReply(m.Chat, in.SessionWebhook, time.UnixMilli(in.SessionWebhookExpiredTime))
			take(m)
		}
		return nil, nil
	})
	defer stream.Close()
	if err := untilAnswered(ctx, func() error { return stream.Start(ctx) }, func(error) error { return nil }); err != nil || ctx.Err() != nil {
		return err
	}
	// DingTalk tells neither the name of the robot nor a page for it.
	ready(Account{})
	// The library connects again by itself.
	<-ctx.Done()
	return nil
}

func dingtalkMessage(in *chatbot.BotCallbackDataModel) (Message, bool) {
	person := in.SenderStaffId
	if person == "" {
		// People from another company have no staff ID.
		person = in.SenderId
	}
	if person == "" || in.ConversationId == "" {
		return Message{}, false
	}
	out := Message{
		Address: Address{Chat: in.ConversationId, Message: in.MsgId},
		From:    Person{ID: person, Name: in.SenderNick},
	}
	if in.ConversationType == "1" {
		// Outside of the time for answers a private message goes to a person, not to a conversation. A colon would break the reference of the message.
		if !strings.Contains(in.SenderStaffId, ":") {
			out.Thread = in.SenderStaffId
		}
	} else {
		// DingTalk hands on only what mentions the robot, and takes the mention out of the text.
		if out.Place = in.ConversationTitle; out.Place == "" {
			out.Place = "a group"
		}
	}
	out.Text = strings.TrimSpace(in.Text.Content)
	if in.Msgtype == "richText" {
		out.Text = dingtalkRichText(in.Content)
	}
	return out, true
}

func dingtalkRichText(content any) string {
	raw, err := json.Marshal(content)
	if err != nil {
		return ""
	}
	var body struct {
		RichText []struct {
			Text string `json:"text"`
		} `json:"richText"`
	}
	_ = json.Unmarshal(raw, &body)
	var text strings.Builder
	for _, part := range body.RichText {
		text.WriteString(part.Text)
	}
	return strings.TrimSpace(text.String())
}

// keepReply remembers where answers go. An address outside of DingTalk is not used, because it would receive what the bot says.
func (d *dingtalk) keepReply(chat, address string, expires time.Time) {
	u, err := url.Parse(address)
	if err != nil || !d.trusted(u) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, r := range d.replies {
		if time.Now().After(r.expires) {
			delete(d.replies, id)
		}
	}
	d.replies[chat] = dingtalkReply{url: address, expires: expires}
}

func (d *dingtalk) trusted(u *url.URL) bool {
	if u.Scheme == "https" && strings.HasSuffix(u.Hostname(), ".dingtalk.com") {
		return true
	}
	own, err := url.Parse(d.server)
	return err == nil && u.Scheme == own.Scheme && u.Host == own.Host
}

func (d *dingtalk) replyURL(chat string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r := d.replies[chat]; time.Now().Add(dingtalkEarly).Before(r.expires) {
		return r.url
	}
	return ""
}

func (d *dingtalk) Send(ctx context.Context, to Address, text string) error {
	for _, part := range split(text, dingtalkLimit) {
		if err := withRetry(ctx, func() error { return d.send(ctx, to, part) }, dingtalkAgain); err != nil {
			return err
		}
	}
	return nil
}

func (d *dingtalk) send(ctx context.Context, to Address, text string) error {
	if address := d.replyURL(to.Chat); address != "" {
		return d.call(ctx, address, "", map[string]any{"msgtype": "text", "text": map[string]string{"content": text}}, nil)
	}
	token, err := d.accessToken(ctx)
	if err != nil {
		return err
	}
	param, err := json.Marshal(map[string]string{"content": text})
	if err != nil {
		return err
	}
	path, body := "/v1.0/robot/groupMessages/send", map[string]any{"robotCode": d.id, "msgKey": "sampleText", "msgParam": string(param)}
	if to.Thread != "" {
		path, body["userIds"] = "/v1.0/robot/oToMessages/batchSend", []string{to.Thread}
	} else {
		body["openConversationId"] = to.Chat
	}
	return d.call(ctx, d.server+path, token, body, nil)
}

// accessToken is the token for calls, which holds for two hours.
func (d *dingtalk) accessToken(ctx context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Now().Before(d.tokenExpires) {
		return d.token, nil
	}
	var out struct {
		Token   string `json:"accessToken"`
		Expires int    `json:"expireIn"`
	}
	if err := d.call(ctx, d.server+"/v1.0/oauth2/accessToken", "", map[string]string{"appKey": d.id, "appSecret": d.secret}, &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", errors.New("the service gave no token")
	}
	d.token, d.tokenExpires = out.Token, time.Now().Add(time.Duration(out.Expires)*time.Second-dingtalkEarly)
	return d.token, nil
}

// dingtalkError is an answer that refuses a call.
type dingtalkError struct {
	status  int
	code    string
	errcode int
	message string
}

func (e *dingtalkError) Error() string {
	return fmt.Sprintf("the service refused with status %d: %s %s", e.status, e.code, e.message)
}

func (d *dingtalk) call(ctx context.Context, address, token string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("x-acs-dingtalk-access-token", token)
	}
	resp, err := d.http.Do(req)
	if err != nil {
		// The address of an answer holds a key and is part of the error.
		if failed, ok := errors.AsType[*url.Error](err); ok {
			err = failed.Err
		}
		return err
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	// The two interfaces of DingTalk name a refusal differently.
	var refused struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Errcode int    `json:"errcode"`
		Errmsg  string `json:"errmsg"`
	}
	_ = json.Unmarshal(answer, &refused)
	if resp.StatusCode != http.StatusOK || refused.Errcode != 0 {
		return &dingtalkError{status: resp.StatusCode, code: refused.Code, errcode: refused.Errcode, message: refused.Message + refused.Errmsg}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(answer, out)
}

func dingtalkRefusal(err error) error {
	if later, _ := dingtalkAgain(err); later {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrToken, err)
}

// dingtalkAgain reports whether a call that failed can work later.
func dingtalkAgain(err error) (bool, time.Duration) {
	refused, ok := errors.AsType[*dingtalkError](err)
	if !ok {
		return true, 0
	}
	if refused.errcode == dingtalkBusy {
		return true, time.Minute
	}
	return refused.status == http.StatusTooManyRequests || refused.status >= 500 || strings.Contains(refused.code, "Throttling"), 0
}

// Typing does nothing: DingTalk has no sign for it.
func (d *dingtalk) Typing(context.Context, Address) error { return errNoTyping }
