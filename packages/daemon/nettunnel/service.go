//go:build !js

// Package nettunnel implements the daemon side of Paseo's network tunnel (packages/server/src/server/network-tunnel): a client redeems a single-use ticket on a fresh socket and then multiplexes TCP streams to hosts reachable from the daemon, with per-stream and per-connection flow-control windows and a destination policy that blocks link-local and cloud metadata addresses.
package nettunnel

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

const (
	defaultTicketTTL  = 30 * time.Second
	defaultMaxTickets = 1024
)

// Options tunes a Service; zero values use Paseo's defaults.
type Options struct {
	TicketTTL      time.Duration
	ConnectTimeout time.Duration
	IdleTimeout    time.Duration
	Resolve        Resolver
}

type ticket struct {
	owner   string
	expires time.Time
}

// Service issues tickets and runs tunnel sessions.
type Service struct {
	opts Options

	mu       sync.Mutex
	tickets  map[string]ticket
	order    []string
	sessions map[*session]struct{}
}

func NewService(opts Options) *Service {
	if opts.TicketTTL <= 0 {
		opts.TicketTTL = defaultTicketTTL
	}
	if opts.ConnectTimeout <= 0 {
		opts.ConnectTimeout = 10 * time.Second
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = 10 * time.Minute
	}
	if opts.Resolve == nil {
		opts.Resolve = defaultResolver
	}
	return &Service{opts: opts, tickets: make(map[string]ticket), sessions: make(map[*session]struct{})}
}

// IssueTicket creates a single-use ticket for owner (the issuing session id).
func (s *Service) IssueTicket(owner string) protocol.NetTunnelTicket {
	var b [32]byte
	_, _ = rand.Read(b[:])
	tok := base64.RawURLEncoding.EncodeToString(b[:])
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeLocked(now)
	for len(s.tickets) >= defaultMaxTickets && len(s.order) > 0 {
		delete(s.tickets, s.order[0])
		s.order = s.order[1:]
	}
	exp := now.Add(s.opts.TicketTTL)
	s.tickets[tok] = ticket{owner: owner, expires: exp}
	s.order = append(s.order, tok)
	return protocol.NetTunnelTicket{Ticket: tok, ExpiresAt: exp.UTC()}
}

func (s *Service) purgeLocked(now time.Time) {
	kept := s.order[:0]
	for _, tok := range s.order {
		t, ok := s.tickets[tok]
		if !ok {
			continue
		}
		if !now.Before(t.expires) {
			delete(s.tickets, tok)
			continue
		}
		kept = append(kept, tok)
	}
	s.order = kept
}

// RedeemTicket consumes a ticket; it is deleted on lookup whether or not it is still valid.
func (s *Service) RedeemTicket(tok string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tickets[tok]
	if !ok {
		return "", false
	}
	delete(s.tickets, tok)
	if !time.Now().Before(t.expires) {
		return "", false
	}
	return t.owner, true
}

// RevokeOwner drops an owner's unused tickets and closes its sessions.
func (s *Service) RevokeOwner(owner string) {
	s.mu.Lock()
	for tok, t := range s.tickets {
		if t.owner == owner {
			delete(s.tickets, tok)
		}
	}
	var victims []*session
	for sess := range s.sessions {
		if sess.owner == owner {
			victims = append(victims, sess)
		}
	}
	s.mu.Unlock()
	for _, sess := range victims {
		sess.shutdown()
	}
}

// ActiveSessions returns the number of running tunnel sessions.
func (s *Service) ActiveSessions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// Serve runs a tunnel session on transport until the socket closes.
func (s *Service) Serve(ctx context.Context, transport relay.Transport, owner string) {
	sess := newSession(ctx, s.opts, transport, owner)
	s.mu.Lock()
	s.sessions[sess] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.sessions, sess)
		s.mu.Unlock()
	}()
	sess.run()
}

// Close drops all tickets and closes every session.
func (s *Service) Close() {
	s.mu.Lock()
	s.tickets = make(map[string]ticket)
	s.order = nil
	victims := make([]*session, 0, len(s.sessions))
	for sess := range s.sessions {
		victims = append(victims, sess)
	}
	s.mu.Unlock()
	for _, sess := range victims {
		sess.shutdown()
	}
}
