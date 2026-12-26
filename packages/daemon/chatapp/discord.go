//go:build !js

package chatapp

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/gorilla/websocket"
)

const (
	// discordLimit is the longest message Discord takes from a bot.
	discordLimit = 2000
	discordClose = 5 * time.Second
)

// discordLimits holds back calls as Discord asks for. There is one for all bots, because the library never ends the goroutine of a limiter.
var discordLimits = sync.OnceValue(func() rest.RateLimiter { return rest.NewRateLimiter(rest.WithRateLimiterLogger(quiet)) })

// quiet drops what the library logs, which holds the messages of the chats.
var quiet = slog.New(slog.DiscardHandler)

type discordApp struct {
	token   string
	gateway string
	rest    rest.Channels
}

// NewDiscord is the bot whose token the Discord Developer Portal shows. server replaces the address of Discord, for tests.
func NewDiscord(token, server string) App {
	options := []rest.ClientConfigOpt{rest.WithLogger(quiet), rest.WithRateLimiter(discordLimits())}
	d := &discordApp{token: token, gateway: gateway.URL}
	if server != "" {
		options = append(options, rest.WithURL(server))
		d.gateway = "ws" + strings.TrimPrefix(server, "http")
	}
	d.rest = rest.NewChannels(rest.NewClient(token, options...), discord.AllowedMentions{
		// What the bot writes calls nobody but the one who asked.
		Parse: []discord.AllowedMentionType{}, Roles: []snowflake.ID{}, Users: []snowflake.ID{}, RepliedUser: true,
	})
	return d
}

func (d *discordApp) Listen(ctx context.Context, ready func(Account), got func(Message)) error {
	ended := make(chan error, 1)
	// The library calls the handler from one goroutine per connection, and only one connection is open.
	var me snowflake.ID
	g := gateway.New(d.token, func(_ gateway.Gateway, _ gateway.EventType, _ int, event gateway.EventData) {
		switch e := event.(type) {
		case gateway.EventReady:
			me = e.User.ID
			ready(Account{Name: "@" + e.User.Username, URL: discordInvite(me)})
		case gateway.EventMessageCreate:
			if m, ok := discordMessage(e.Message, me); ok {
				got(m)
			}
		}
	}, func(_ gateway.Gateway, err error) { ended <- err },
		gateway.WithURL(d.gateway),
		gateway.WithLogger(quiet),
		gateway.WithCompression(gateway.CompressionNone),
		// Neither needs a permission of its own: Discord gives a bot the text of what is written to it alone or mentions it.
		gateway.WithIntents(gateway.IntentGuildMessages|gateway.IntentDirectMessages),
	)
	defer func() {
		closing, cancel := context.WithTimeout(context.Background(), discordClose)
		defer cancel()
		g.Close(closing)
	}()
	// It tries again by itself until ctx ends, except when Discord closed for good.
	err := g.Open(ctx)
	if err == nil {
		select {
		case <-ctx.Done():
		case err = <-ended:
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	if closed, ok := errors.AsType[*websocket.CloseError](err); ok && closed.Code == gateway.CloseEventCodeAuthenticationFailed.Code {
		return ErrToken
	}
	return err
}

// discordInvite is the page that adds the bot to a server, with only the permissions it needs to answer. The bot has the ID of its application.
func discordInvite(me snowflake.ID) string {
	allow := discord.PermissionViewChannel | discord.PermissionSendMessages | discord.PermissionSendMessagesInThreads | discord.PermissionReadMessageHistory
	return fmt.Sprintf("https://discord.com/oauth2/authorize?client_id=%s&scope=bot&permissions=%d", me, int64(allow))
}

func discordMessage(m discord.Message, me snowflake.ID) (Message, bool) {
	if m.Author.Bot || m.WebhookID != nil || m.Type != discord.MessageTypeDefault && m.Type != discord.MessageTypeReply {
		return Message{}, false
	}
	out := Message{
		Address: Address{Chat: m.ChannelID.String(), Message: m.ID.String()},
		From:    Person{ID: m.Author.ID.String(), Username: m.Author.Username},
	}
	if m.Author.GlobalName != nil {
		out.From.Name = *m.Author.GlobalName
	}
	if m.GuildID != nil {
		// Also true for a reply to the bot, unless its writer switched the mention off. Then Discord leaves the text out.
		if !slices.ContainsFunc(m.Mentions, func(u discord.User) bool { return u.ID == me }) {
			return Message{}, false
		}
		out.Place = "a server"
	}
	var names []string
	for _, u := range m.Mentions {
		name := "@" + u.Username
		if u.ID == me {
			name = ""
		}
		names = append(names, "<@"+u.ID.String()+">", name, "<@!"+u.ID.String()+">", name)
	}
	out.Text = strings.TrimSpace(strings.NewReplacer(names...).Replace(m.Content))
	return out, true
}

func (d *discordApp) Send(ctx context.Context, to Address, text string) error {
	channel, message, err := discordAddress(to)
	if err != nil {
		return err
	}
	for i, part := range split(text, discordLimit) {
		create := discord.MessageCreate{Content: part, Flags: discord.MessageFlagSuppressEmbeds, Nonce: rand.Text()[:25], EnforceNonce: true}
		if i == 0 {
			create.MessageReference = &discord.MessageReference{MessageID: &message}
		}
		send := func() error {
			_, err := d.rest.CreateMessage(channel, create, rest.WithCtx(ctx))
			return err
		}
		err := withRetry(ctx, send, discordAgain)
		if refused, ok := errors.AsType[*rest.Error](err); ok && i == 0 && refused.Response != nil && refused.Response.StatusCode == http.StatusBadRequest {
			// The message it answers was deleted meanwhile.
			create.MessageReference = nil
			err = withRetry(ctx, send, discordAgain)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// discordAgain reports whether a call that failed can work later. The library itself waits when there were too many.
func discordAgain(err error) (bool, time.Duration) {
	refused, ok := errors.AsType[*rest.Error](err)
	return !ok || refused.Response == nil || refused.Response.StatusCode >= http.StatusInternalServerError, 0
}

func (d *discordApp) Typing(ctx context.Context, to Address) error {
	channel, _, err := discordAddress(to)
	if err != nil {
		return err
	}
	return d.rest.SendTyping(channel, rest.WithCtx(ctx))
}

func discordAddress(to Address) (channel, message snowflake.ID, err error) {
	if channel, err = snowflake.Parse(to.Chat); err != nil {
		return 0, 0, err
	}
	message, err = snowflake.Parse(to.Message)
	return channel, message, err
}
