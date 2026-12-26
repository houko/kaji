package state

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// daemonConfigSave serializes the saves of the active daemon's config. It is touched only on the UI thread.
type daemonConfigSave struct {
	// busy is true from the first unconfirmed edit until the last save's reply is handled.
	busy bool
	// host is the host the edits were made for; a reply that arrives after the active host changed is dropped.
	host string
	// inFlight is true while a save is out to the daemon, and sent numbers it, so a reply from before a reset is told apart.
	inFlight bool
	sent     uint64
	// unsent is true when the local config holds edits that no sent save carries yet.
	unsent bool
	// afters and errLabel belong to the unsent edits; they move to the save that sends them.
	afters   []func(protocol.DaemonConfig)
	errLabel string
	// confirmed is the last config the daemon confirmed (or the config shown before the first unconfirmed edit).
	confirmed protocol.DaemonConfig
	// mirrors are field updates mirrored from daemon pushes since the in-flight save was sent; they are reapplied over its reply.
	mirrors []func(*protocol.DaemonConfig)
}

// ConfigKnown reports whether DaemonConfig holds what the active host's daemon keeps, rather than nothing yet or the config of the host the app left (tracked).
func (s *AppState) ConfigKnown() bool {
	host := s.ActiveHostID.Get()
	return host != "" && s.cfgReadHost.Get() == host
}

// UpdateDaemonConfig edits the active daemon's config and saves it; after, when not nil, runs on the UI thread with the daemon's reply once a save carrying this edit succeeded. Call it on the UI thread.
func (s *AppState) UpdateDaemonConfig(edit func(*protocol.DaemonConfig), after func(saved protocol.DaemonConfig)) {
	s.UpdateDaemonConfigLabeled("", edit, after)
}

// UpdateDaemonConfigLabeled is UpdateDaemonConfig with errLabel, when not empty, put before the error of a failed save in its notice.
//
// An edit made before DaemonConfig holds a read of the active host's config (the app just connected, or switched hosts) waits for one, read here if need be, and then applies over it: a save sends the whole config, so one built on the empty or the previous host's config would overwrite the daemon's other settings.
//
// The edit applies to the local DaemonConfig signal at once, so the UI shows it and the next edit builds on it. Saves go out one at a time, in order; edits made while a save is out are coalesced into one next save of the then current local config. Rule for writing back: a reply (or, on error, the last config the daemon confirmed) is written to the local signal only if no newer edit is pending, that is, no edit was made after the reply's save was sent; otherwise the local signal keeps the newer edit and the next save carries it. A failed save is always notified.
func (s *AppState) UpdateDaemonConfigLabeled(errLabel string, edit func(*protocol.DaemonConfig), after func(saved protocol.DaemonConfig)) {
	if s.Client() == nil {
		return
	}
	host := s.ActiveHostID.GetUntracked()
	if s.cfgReadHost.GetUntracked() != host {
		// Edits still waiting for a host the app left would otherwise go to this one.
		if len(s.cfgWaiting) > 0 && s.cfgWaiting[0].host != host {
			s.cfgWaiting = nil
		}
		s.cfgWaiting = append(s.cfgWaiting, waitingConfigEdit{host: host, errLabel: errLabel, edit: edit, after: after})
		if len(s.cfgWaiting) == 1 {
			s.readDaemonConfigForEdits(host)
		}
		return
	}
	q := &s.cfgSave
	if q.busy && q.host != host {
		*q = daemonConfigSave{}
	}
	cfg := s.DaemonConfig.GetUntracked()
	if !q.busy {
		*q = daemonConfigSave{busy: true, host: host, confirmed: cfg}
	}
	edit(&cfg)
	s.DaemonConfig.Set(cfg)
	q.unsent = true
	q.errLabel = errLabel
	if after != nil {
		q.afters = append(q.afters, after)
	}
	if !q.inFlight {
		s.sendDaemonConfig()
	}
}

// waitingConfigEdit is an UpdateDaemonConfigLabeled call waiting for the config of host, the one active when it was made, to be read.
type waitingConfigEdit struct {
	host     string
	errLabel string
	edit     func(*protocol.DaemonConfig)
	after    func(protocol.DaemonConfig)
}

// readDaemonConfigForEdits reads host's config for the edits waiting on it. A failed read drops them with a notice, as they have no config to apply to; a read that lands after the active host changed does nothing.
func (s *AppState) readDaemonConfigForEdits(host string) {
	cl := s.Client()
	if cl == nil {
		s.cfgWaiting = nil
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cfg, err := cl.GetDaemonConfig(ctx)
		s.Scope.Post(func() {
			if s.ActiveHostID.GetUntracked() != host || s.cfgReadHost.GetUntracked() == host {
				return
			}
			if err != nil {
				s.cfgWaiting = nil
				s.NotifyError(err.Error())
				return
			}
			s.applyDaemonConfigRead(cfg)
		})
	}()
}

// sendDaemonConfig sends the current local config, carrying every unsent edit.
func (s *AppState) sendDaemonConfig() {
	q := &s.cfgSave
	cl := s.Client()
	if cl == nil || s.ActiveHostID.GetUntracked() != q.host {
		*q = daemonConfigSave{}
		return
	}
	cfg := s.DaemonConfig.GetUntracked()
	afters, errLabel := q.afters, q.errLabel
	s.cfgSaveSeq++
	seq := s.cfgSaveSeq
	q.inFlight, q.sent, q.unsent, q.afters, q.errLabel, q.mirrors = true, seq, false, nil, "", nil
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := cl.SetDaemonConfig(ctx, cfg)
		s.Scope.Post(func() { s.daemonConfigSaved(seq, saved, err, afters, errLabel) })
	}()
}

// daemonConfigSaved handles the reply of the in-flight save, following the write-back rule of UpdateDaemonConfigLabeled.
func (s *AppState) daemonConfigSaved(seq uint64, saved protocol.DaemonConfig, err error, afters []func(protocol.DaemonConfig), errLabel string) {
	q := &s.cfgSave
	if !q.inFlight || q.sent != seq {
		// A save from before the active host changed; the queue was reset since.
		return
	}
	if s.ActiveHostID.GetUntracked() != q.host {
		// The active host changed while the save was out; the local config is the new host's now.
		*q = daemonConfigSave{}
		return
	}
	q.inFlight = false
	if err != nil {
		msg := err.Error()
		if errLabel != "" {
			msg = errLabel + ": " + msg
		}
		s.NotifyError(msg)
	} else {
		for _, m := range q.mirrors {
			m(&saved)
		}
		q.confirmed = saved
	}
	q.mirrors = nil
	if q.unsent {
		s.sendDaemonConfig()
	} else {
		s.DaemonConfig.Set(q.confirmed)
		*q = daemonConfigSave{}
	}
	if err == nil {
		for _, after := range afters {
			after(saved)
		}
	}
}

// mirrorDaemonConfig applies a field update that a daemon push or another RPC's reply reports, such as the keep-awake mode, to the local config. While saves are unconfirmed it also applies to the confirmed config and over the in-flight save's reply, so neither a reply nor an error restore drops it.
func (s *AppState) mirrorDaemonConfig(edit func(*protocol.DaemonConfig)) {
	cfg := s.DaemonConfig.GetUntracked()
	edit(&cfg)
	s.DaemonConfig.Set(cfg)
	if q := &s.cfgSave; q.busy {
		edit(&q.confirmed)
		if q.inFlight {
			q.mirrors = append(q.mirrors, edit)
		}
	}
}

// applyDaemonConfigRead applies a whole config read from the daemon. While edits are unconfirmed it only replaces the confirmed config, as the pending edits stay shown and the last save's reply brings the daemon's state. Edits waiting for a read of this host apply over it then; those for a host the app left are dropped.
func (s *AppState) applyDaemonConfigRead(cfg protocol.DaemonConfig) {
	if q := &s.cfgSave; q.busy && q.host == s.ActiveHostID.GetUntracked() {
		q.confirmed = cfg
	} else {
		*q = daemonConfigSave{}
		s.DaemonConfig.Set(cfg)
	}
	s.cfgReadHost.Set(s.ActiveHostID.GetUntracked())
	waiting := s.cfgWaiting
	s.cfgWaiting = nil
	for _, w := range waiting {
		if w.host == s.cfgReadHost.GetUntracked() {
			s.UpdateDaemonConfigLabeled(w.errLabel, w.edit, w.after)
		}
	}
}
