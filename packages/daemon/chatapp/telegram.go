//go:build !js

package chatapp

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// telegramLimit is the longest message Telegram takes.
const telegramLimit = 4096

// telegramOf stands between the ID of the bot and the number of a message. Every bot counts the messages of its conversations from 1, so the number alone would name an old message once another bot takes over.
const telegramOf = "/"

type telegram struct {
	token  string
	server string
}

// NewTelegram is the bot that @BotFather gave the token for. server replaces the address of Telegram, for tests.
func NewTelegram(token, server string) App { return &telegram{token: token, server: server} }

func (t *telegram) client(more ...bot.Option) (*bot.Bot, error) {
	options := append([]bot.Option{bot.WithSkipGetMe()}, more...)
	if t.server != "" {
		options = append(options, bot.WithServerURL(t.server))
	}
	return bot.New(t.token, options...)
}

func (t *telegram) Listen(ctx context.Context, ready func(Account), got func(Message)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var me *models.BotFullInfo
	b, err := t.client(
		bot.WithAllowedUpdates(bot.AllowedUpdates{"message"}),
		// One after the other, so that the messages of a chat keep their order.
		bot.WithNotAsyncHandlers(),
		bot.WithDefaultHandler(func(_ context.Context, _ *bot.Bot, u *models.Update) {
			if m, ok := telegramMessage(u.Message, me); ok {
				got(m)
			}
		}),
		bot.WithErrorsHandler(func(err error) {
			// The library tries again by itself, which helps only when the connection failed.
			if refused := refusal(err); refused != nil {
				cancel(refused)
			}
		}),
	)
	if err != nil {
		return ErrToken
	}
	for wait := retryFirst; ; wait = min(2*wait, retryLongest) {
		if me, err = b.GetMe(ctx); err == nil {
			break
		}
		if refused := refusal(err); refused != nil {
			return refused
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
	ready(Account{Name: "@" + me.Username, URL: "https://t.me/" + me.Username})
	b.Start(ctx)
	if err := context.Cause(ctx); !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func refusal(err error) error {
	switch {
	case errors.Is(err, bot.ErrorUnauthorized), errors.Is(err, bot.ErrorNotFound), errors.Is(err, bot.ErrorForbidden):
		return ErrToken
	case errors.Is(err, bot.ErrorConflict):
		return ErrTaken
	}
	return nil
}

func telegramMessage(m *models.Message, me *models.BotFullInfo) (Message, bool) {
	if m == nil || m.From == nil || m.From.IsBot {
		return Message{}, false
	}
	out := Message{
		Address: Address{Chat: strconv.FormatInt(m.Chat.ID, 10), Message: strconv.FormatInt(me.ID, 10) + telegramOf + strconv.Itoa(m.ID)},
		From:    Person{ID: strconv.FormatInt(m.From.ID, 10), Username: m.From.Username, Name: strings.TrimSpace(m.From.FirstName + " " + m.From.LastName)},
		Text:    strings.TrimSpace(m.Text + m.Caption),
	}
	if m.IsTopicMessage {
		out.Thread = strconv.Itoa(m.MessageThreadID)
	}
	if m.Chat.Type == models.ChatTypePrivate {
		return out, true
	}
	out.Place = m.Chat.Title
	text, mentioned := cutMention(out.Text, me.Username)
	out.Text = text
	reply := m.ReplyToMessage != nil && m.ReplyToMessage.From != nil && m.ReplyToMessage.From.ID == me.ID
	return out, mentioned || reply
}

func (t *telegram) Send(ctx context.Context, to Address, text string) error {
	b, err := t.client()
	if err != nil {
		return err
	}
	chat, thread, message := telegramAddress(to)
	for i, part := range split(text, telegramLimit) {
		params := &bot.SendMessageParams{ChatID: chat, MessageThreadID: thread, Text: part, LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: bot.True()}}
		// In a group others may have written meanwhile.
		if i == 0 && chat < 0 {
			params.ReplyParameters = &models.ReplyParameters{MessageID: message, AllowSendingWithoutReply: true}
		}
		if err := withRetry(ctx, func() error {
			_, err := b.SendMessage(ctx, params)
			return err
		}, telegramAgain); err != nil {
			return err
		}
	}
	return nil
}

// telegramAgain reports whether a call that failed can work later, and after which wait when Telegram named one.
func telegramAgain(err error) (bool, time.Duration) {
	if busy, ok := errors.AsType[*bot.TooManyRequestsError](err); ok {
		return true, time.Duration(busy.RetryAfter) * time.Second
	}
	return refusal(err) == nil && !errors.Is(err, bot.ErrorBadRequest) && !bot.IsMigrateError(err), 0
}

func (t *telegram) Typing(ctx context.Context, to Address) error {
	b, err := t.client()
	if err != nil {
		return err
	}
	chat, thread, _ := telegramAddress(to)
	_, err = b.SendChatAction(ctx, &bot.SendChatActionParams{ChatID: chat, MessageThreadID: thread, Action: models.ChatActionTyping})
	return err
}

func telegramAddress(to Address) (chat int64, thread, message int) {
	chat, _ = strconv.ParseInt(to.Chat, 10, 64)
	thread, _ = strconv.Atoi(to.Thread)
	message, _ = strconv.Atoi(to.Message[strings.LastIndex(to.Message, telegramOf)+1:])
	return chat, thread, message
}
