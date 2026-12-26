//go:build !js

package bots

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/chatapp"
	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// chatLabel names the conversation in a chat service that a session continues.
	chatLabel = "kaji.bot_chat"
	// chatDueLabel is the message a session still owes an answer to. A turn that goes on after a restart has no message of its own.
	chatDueLabel = "kaji.bot_chat_due"
	chatPrefix   = "chat:"

	chatRetry = time.Minute
	// chatRetryUnknown keeps a bot that is always turned away far from the number of logins a day after which Discord withdraws its token.
	chatRetryUnknown = 15 * time.Minute
	chatSendLimit    = 5 * time.Minute
	typingEvery      = 4 * time.Second
	typingLongest    = 30 * time.Minute
	refusedPerChat   = 5
	outsideNameLimit = 64
)

// chats receives and answers what people write to the bots in chat services.
type chats struct {
	mu   sync.Mutex
	runs map[string]*chatRun
	// problems says per connector why it receives nothing.
	problems map[string]string
	// refused are per connector the last people it did not answer, newest first.
	refused map[string][]protocol.BotConnectorCaller
	// answered is per session the last turn whose answer went out: a turn is reported once more after a compaction.
	answered map[string]string
	done     sync.WaitGroup
}

type chatRun struct {
	app chatapp.App
	// login is what the run signed in with. Another one starts a new run.
	login  chatLogin
	ctx    context.Context
	cancel context.CancelFunc
	// url is the page of the bot in the service, once it is connected.
	url string
	// typing stops showing, per message, that an answer is being written.
	typing map[string]context.CancelFunc
	// asked is who wrote each message that is not answered yet. After a restart nobody is known.
	asked map[string]chatapp.Person
}

type chatLogin struct {
	kind        protocol.BotConnectorKind
	app, secret string
}

func (s *Service) newChatApp(kind protocol.BotConnectorKind, login chatLogin) chatapp.App {
	switch kind {
	case protocol.BotConnectorDiscord:
		return chatapp.NewDiscord(login.secret, s.deps.ChatServer)
	case protocol.BotConnectorFeishu:
		return chatapp.NewFeishu(login.app, login.secret, s.deps.ChatServer)
	case protocol.BotConnectorLark:
		return chatapp.NewLark(login.app, login.secret, s.deps.ChatServer)
	case protocol.BotConnectorDingTalk:
		return chatapp.NewDingTalk(login.app, login.secret, s.deps.ChatServer)
	}
	return chatapp.NewTelegram(login.secret, s.deps.ChatServer)
}

// syncChats connects the bots that have a chat connector switched on, and disconnects the others.
func (s *Service) syncChats() {
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	select {
	case <-s.stopCh:
		return
	default:
	}
	want := map[string]protocol.BotConnector{}
	logins := map[string]chatLogin{}
	if s.botsEnabled() && s.deps.Sessions != nil {
		list, err := s.deps.Store.ListBots()
		if err != nil {
			return
		}
		for _, b := range list {
			if b.Paused {
				continue
			}
			conns, err := s.deps.Store.ListBotConnectors(b.ID)
			if err != nil {
				return
			}
			for _, c := range conns {
				if !c.Kind.ChatService() || !c.Enabled {
					continue
				}
				if _, token, ok, err := s.deps.Store.GetBotConnector(c.ID); err == nil && ok && token != "" {
					want[c.ID], logins[c.ID] = c, chatLogin{c.Kind, c.AppID, token}
				}
			}
		}
	}
	for id, run := range s.chats.runs {
		if _, ok := want[id]; !ok || run.login != logins[id] {
			run.cancel()
			delete(s.chats.runs, id)
			delete(s.chats.problems, id)
		}
	}
	for id, c := range want {
		if s.chats.runs[id] != nil {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		run := &chatRun{app: s.newChatApp(c.Kind, logins[id]), login: logins[id], ctx: ctx, cancel: cancel, typing: map[string]context.CancelFunc{}, asked: map[string]chatapp.Person{}}
		s.chats.runs[id] = run
		s.chats.done.Go(func() { s.listen(run, id) })
	}
}

func (s *Service) closeChats() {
	s.chats.mu.Lock()
	for id, run := range s.chats.runs {
		run.cancel()
		delete(s.chats.runs, id)
	}
	s.chats.mu.Unlock()
	s.chats.done.Wait()
}

func (s *Service) listen(run *chatRun, connID string) {
	ctx := run.ctx
	for {
		err := run.app.Listen(ctx, func(a chatapp.Account) {
			s.setChatProblem(run, connID, "")
			s.nameChatAccount(run, connID, a)
		}, func(m chatapp.Message) { s.receiveChat(run, connID, m) })
		if ctx.Err() != nil || err == nil {
			return
		}
		problem, wait := "", chatRetryUnknown
		switch {
		case errors.Is(err, chatapp.ErrToken):
			problem = protocol.BotConnectorProblemToken
		case errors.Is(err, chatapp.ErrTaken):
			problem, wait = protocol.BotConnectorProblemTaken, chatRetry
		}
		s.setChatProblem(run, connID, problem)
		slog.Warn("bots: a chat connector receives no messages", "connector", connID, "error", err)
		if errors.Is(err, chatapp.ErrToken) {
			// Only another token helps, and saving one starts over.
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (s *Service) setChatProblem(run *chatRun, connID, problem string) {
	s.chats.mu.Lock()
	changed := s.chats.runs[connID] == run && s.chats.problems[connID] != problem
	if changed {
		s.chats.problems[connID] = problem
	}
	s.chats.mu.Unlock()
	if changed {
		s.chatChanged(connID)
	}
}

// chatChanged tells the clients to read the connectors of the bot again.
func (s *Service) chatChanged(connID string) {
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok {
		return
	}
	if b, err := s.GetBot(conn.BotID); err == nil {
		s.emitBot(&b, b.ID, false)
	}
}

func (s *Service) nameChatAccount(run *chatRun, connID string, a chatapp.Account) {
	s.chats.mu.Lock()
	linked := run.url != a.URL
	run.url = a.URL
	s.chats.mu.Unlock()
	conn, token, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok {
		return
	}
	name := a.Name
	if name == "" {
		b, err := s.GetBot(conn.BotID)
		if err != nil {
			return
		}
		name = b.Name
	}
	if conn.AccountLabel != name {
		conn.AccountLabel = name
		if _, err := s.deps.Store.SaveBotConnector(conn, token); err != nil {
			return
		}
		linked = true
	}
	if linked {
		s.chatChanged(connID)
	}
}

// withChatState adds what only the running daemon knows about chat connectors.
func (s *Service) withChatState(conns []protocol.BotConnector) []protocol.BotConnector {
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	for i, c := range conns {
		conns[i].Problem, conns[i].Refused = s.chats.problems[c.ID], slices.Clone(s.chats.refused[c.ID])
		if run := s.chats.runs[c.ID]; run != nil {
			conns[i].OpenURL = run.url
		}
	}
	return conns
}

// receiveChat gives a message to the bot. Whoever is not allowed to ask gets no answer: the bot does not show that it is there.
func (s *Service) receiveChat(run *chatRun, connID string, m chatapp.Message) {
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok || !conn.Enabled {
		return
	}
	if conn.ChannelOrRepo != "" && conn.ChannelOrRepo != m.Chat {
		return
	}
	allowed, err := s.chatCallerAllowed(conn, m.From)
	if err != nil {
		slog.Warn("bots: read who may ask", "connector", connID, "error", err)
		return
	}
	if !allowed {
		s.noteRefused(connID, m.From)
		return
	}
	ref := chatRef(connID, m.Address)
	fresh, err := s.deps.Store.ClaimWebhookDelivery(connID, ref, time.Now(), schedule.WebhookReceiptTTL)
	if err != nil || !fresh {
		return
	}
	conversation := strings.Join([]string{connID, m.Chat, m.Thread}, ":")
	switch say := func(text string) { s.sendChat(run, connID, m.Address, text) }; {
	case s.deps.Admit != nil && !s.deps.Admit("bot:"+connID):
		say("Too many messages at once. Try again in a minute.")
	case m.Text == "/start":
		say("Write what you want to ask. /new starts a new conversation.")
	case m.Text == "/new":
		s.endChat(conversation)
		say("New conversation.")
	case m.Text == "":
		say("Only text can be read here.")
	default:
		name := firstNonEmpty(m.From.Name, m.From.Username, m.From.ID)
		where := ""
		if m.Place != "" {
			where = " in " + m.Place
		}
		service := connectorService(conn.Kind)
		s.chats.mu.Lock()
		run.asked[ref] = m.From
		s.chats.mu.Unlock()
		s.showTyping(run, ref, m.Address)
		_, err := s.chat(run.ctx, protocol.BotChatRequest{
			BotID:          conn.BotID,
			Prompt:         fmt.Sprintf("%s message from %s%s:\n%s", service, name, where, m.Text),
			Source:         string(conn.Kind) + ":" + m.Chat,
			AskedBy:        name,
			UntrustedInput: true,
		}, &outsideMessage{conversation: conversation, ref: ref})
		if err != nil {
			slog.Warn("bots: a chat message could not be given to the bot", "connector", connID, "error", err)
			s.stopTyping(run, ref)
			s.askedBy(run, ref)
			say("This cannot be answered right now.")
		}
	}
}

func connectorService(kind protocol.BotConnectorKind) string {
	switch kind {
	case protocol.BotConnectorDiscord:
		return "Discord"
	case protocol.BotConnectorFeishu:
		return "Feishu"
	case protocol.BotConnectorLark:
		return "Lark"
	case protocol.BotConnectorDingTalk:
		return "DingTalk"
	}
	return "Telegram"
}

// chatCallerAllowed checks Who Can Ask by the person's ID or user name. A rule for everybody counts only in one chat, because anyone in the world can write to such a bot.
func (s *Service) chatCallerAllowed(conn protocol.BotConnector, from chatapp.Person) (bool, error) {
	rules, err := s.ListAccessRules(conn.BotID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(rules, func(r protocol.BotAccessRule) bool {
		if r.Source != conn.Kind {
			return false
		}
		who := strings.TrimSpace(r.Principal)
		if who == "*" && conn.ChannelOrRepo != "" || who == from.ID {
			return true
		}
		// A number alone is an ID. Discord lets people take the number of somebody else as their name.
		name, named := strings.CutPrefix(who, "@")
		return from.Username != "" && strings.EqualFold(name, from.Username) && (named || strings.Trim(name, "0123456789") != "")
	}), nil
}

func (s *Service) noteRefused(connID string, from chatapp.Person) {
	caller := protocol.BotConnectorCaller{ID: from.ID, Name: firstNonEmpty(from.Name, from.Username, from.ID), Username: from.Username}
	s.chats.mu.Lock()
	list := s.chats.refused[connID]
	known := slices.Contains(list, caller)
	if !known {
		list = slices.DeleteFunc(list, func(c protocol.BotConnectorCaller) bool { return c.ID == caller.ID })
		list = append([]protocol.BotConnectorCaller{caller}, list...)
		s.chats.refused[connID] = list[:min(len(list), refusedPerChat)]
	}
	s.chats.mu.Unlock()
	if !known {
		s.chatChanged(connID)
	}
}

// forgetRefused drops a person who may ask now.
func (s *Service) forgetRefused(rule protocol.BotAccessRule) {
	who := strings.TrimPrefix(strings.TrimSpace(rule.Principal), "@")
	conns, err := s.deps.Store.ListBotConnectors(rule.BotID)
	if err != nil {
		return
	}
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	for _, c := range conns {
		if c.Kind == rule.Source {
			s.chats.refused[c.ID] = slices.DeleteFunc(s.chats.refused[c.ID], func(p protocol.BotConnectorCaller) bool {
				return p.ID == who || p.Username != "" && strings.EqualFold(p.Username, who)
			})
		}
	}
}

// outsideMessage is a message from a chat service: the conversation it belongs to, whose session it continues, and its own reference, which becomes the ID of the session's message.
type outsideMessage struct{ conversation, ref string }

func chatRef(connID string, a chatapp.Address) string {
	return chatPrefix + strings.Join([]string{connID, a.Chat, a.Thread, a.Message}, ":")
}

func parseChatRef(ref string) (connID string, to chatapp.Address, ok bool) {
	rest, ok := strings.CutPrefix(ref, chatPrefix)
	p := strings.Split(rest, ":")
	if !ok || len(p) != 4 {
		return "", chatapp.Address{}, false
	}
	return p[0], chatapp.Address{Chat: p[1], Thread: p[2], Message: p[3]}, true
}

// chatSession finds the session that continues a conversation with the bot as it is set now.
func (s *Service) chatSession(conversation string, fits func(protocol.SessionSnapshot) bool) (protocol.SessionSnapshot, bool) {
	list := s.deps.Sessions.List("", false)
	i := slices.IndexFunc(list, func(a protocol.SessionSnapshot) bool {
		return a.Labels[chatLabel] == conversation && !a.Archived && fits(a)
	})
	if i < 0 {
		return protocol.SessionSnapshot{}, false
	}
	return list[i], true
}

func (s *Service) askSession(id, prompt string, outside *outsideMessage) (protocol.SessionSnapshot, error) {
	// Before the message, because its turn may end at once.
	if _, err := s.deps.Sessions.Update(protocol.UpdateSessionRequest{SessionID: id, Labels: map[string]string{chatDueLabel: outside.ref}}); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	return s.deps.Sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: prompt, ClientMessageID: outside.ref, ActiveTurnBehavior: "queue"})
}

// endChat makes the next message of a conversation start a new session. The old one stays, and still sends the answers it owes.
func (s *Service) endChat(conversation string) {
	for {
		a, ok := s.chatSession(conversation, func(protocol.SessionSnapshot) bool { return true })
		if !ok {
			return
		}
		if _, err := s.deps.Sessions.Update(protocol.UpdateSessionRequest{SessionID: a.ID, Labels: map[string]string{chatLabel: ""}}); err != nil {
			return
		}
	}
}

// TurnCut answers for a turn that ended with the previous daemon, which nobody could hear.
func (s *Service) TurnCut(ev session.TurnSettled) {
	if ev.Session.Labels["kaji.bot_role"] == "incoming" {
		go s.answerChat(ev)
	}
}

// answerChat sends what a turn answered to the message in the chat service that asked for it.
func (s *Service) answerChat(ev session.TurnSettled) {
	due := ev.Session.Labels[chatDueLabel]
	if due == "" && ev.Session.Labels[chatLabel] == "" {
		return
	}
	var rows []protocol.TimelineRow
	if ev.TurnID != "" {
		var err error
		if rows, err = s.deps.Store.TurnRows(ev.Session.ID, ev.TurnID); err != nil {
			slog.Warn("bots: read the answer for a chat", "session", ev.Session.ID, "error", err)
			return
		}
	}
	ref := ""
	if i := slices.IndexFunc(rows, func(r protocol.TimelineRow) bool {
		return r.Item.Type == protocol.TimelineUserMessage && strings.HasPrefix(r.Item.ID, chatPrefix)
	}); i >= 0 {
		ref = rows[i].Item.ID
	} else if !ev.Continues {
		ref = due
	}
	connID, to, ok := parseChatRef(ref)
	if !ok {
		return
	}
	s.chats.mu.Lock()
	again := ev.TurnID != "" && s.chats.answered[ev.Session.ID] == ev.TurnID
	s.chats.answered[ev.Session.ID] = ev.TurnID
	run := s.chats.runs[connID]
	s.chats.mu.Unlock()
	if again {
		return
	}
	text := groupReply(rows)
	switch {
	case ev.Canceled:
		text = "This was stopped."
	case ev.Failed:
		text = "Something went wrong. Kaji shows what happened."
	case text == "":
		text = "Done."
	default:
		// Empty when the bot chose to stay silent.
		text = protocol.WithoutSilentParts(text)
	}
	if s.deps.RedactOutput != nil {
		text = s.deps.RedactOutput(ev.Session.WorkspaceID, text)
	}
	if ref == due {
		_, _ = s.deps.Sessions.Update(protocol.UpdateSessionRequest{SessionID: ev.Session.ID, Labels: map[string]string{chatDueLabel: ""}})
	}
	if run != nil {
		s.stopTyping(run, ref)
		if who, known := s.askedBy(run, ref); known && !s.mayStillAsk(connID, who) {
			return
		}
		if text != "" {
			s.sendChat(run, connID, to, text)
		}
	}
}

// askedBy takes out who wrote a message that is answered now.
func (s *Service) askedBy(run *chatRun, ref string) (chatapp.Person, bool) {
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	who, ok := run.asked[ref]
	delete(run.asked, ref)
	return who, ok
}

// mayStillAsk reports whether an answer may go to a person who could ask when the work began.
func (s *Service) mayStillAsk(connID string, who chatapp.Person) bool {
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok {
		return false
	}
	allowed, err := s.chatCallerAllowed(conn, who)
	return err == nil && allowed
}

// askInKaji tells the person who asked that the work waits for the owner.
func (s *Service) askInKaji(sig session.AttentionSignal) {
	connID, to, ok := parseChatRef(sig.Session.Labels[chatDueLabel])
	if !ok || sig.Reason != protocol.AttentionPermission {
		return
	}
	s.chats.mu.Lock()
	run := s.chats.runs[connID]
	s.chats.mu.Unlock()
	if run != nil {
		s.sendChat(run, connID, to, "This waits for an approval in Kaji.")
	}
}

func (s *Service) sendChat(run *chatRun, connID string, to chatapp.Address, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), chatSendLimit)
	defer cancel()
	if err := run.app.Send(ctx, to, text); err != nil {
		slog.Warn("bots: an answer did not reach the chat", "connector", connID, "error", err)
	}
}

func (s *Service) showTyping(run *chatRun, ref string, to chatapp.Address) {
	ctx, cancel := context.WithTimeout(run.ctx, typingLongest)
	s.chats.mu.Lock()
	run.typing[ref] = cancel
	s.chats.mu.Unlock()
	s.chats.done.Go(func() {
		defer cancel()
		tick := time.NewTicker(typingEvery)
		defer tick.Stop()
		for {
			if run.app.Typing(ctx, to) != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
}

func (s *Service) stopTyping(run *chatRun, ref string) {
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	if cancel := run.typing[ref]; cancel != nil {
		cancel()
		delete(run.typing, ref)
	}
}
