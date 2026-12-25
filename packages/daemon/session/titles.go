//go:build !js

package session

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TitleRequest is what a title generator gets: the session's first prompt and reply, its directory and the model it runs on.
type TitleRequest struct {
	Cwd            string
	Prompt         string
	Reply          string
	Provider       string
	Model          string
	ThinkingOption string
}

// TitleGenerator drafts a session title with the metadata generation model.
type TitleGenerator func(ctx context.Context, req TitleRequest) (string, error)

var (
	// ErrUserTitle refuses to replace a title the user chose without force.
	ErrUserTitle = errors.New("the title was set by the user; regenerate with force to replace it")
	// ErrTitleChanged reports a title renamed while a new one was being generated; the rename wins.
	ErrTitleChanged = errors.New("the title changed while a new one was being generated")
)

// autoTitleTimeout bounds one background title generation, leaving the generator's own deadline room to report.
const autoTitleTimeout = 6 * time.Minute

// SetTitleGenerator registers the model that writes session titles after the first turn and on regenerate. Without one, sessions keep the title cut from their first prompt.
func (m *Manager) SetTitleGenerator(gen TitleGenerator) {
	m.titleGen.Store(&gen)
}

func (m *Manager) titleGenerator() TitleGenerator {
	if p := m.titleGen.Load(); p != nil {
		return *p
	}
	return nil
}

// titleSourceFor is who a new session's title counts as set by: the config's explicit source, else the user when the request named the session.
func titleSourceFor(cfg protocol.SessionConfig) protocol.TitleSource {
	switch {
	case cfg.TitleSource != "":
		return cfg.TitleSource
	case strings.TrimSpace(cfg.Title) != "":
		return protocol.TitleSourceUser
	}
	return protocol.TitleSourceAuto
}

// demoProviderID is Kaji's scripted demo agent; its canned conversations are not worth a model call, so they keep the title cut from the prompt until the user regenerates it.
const demoProviderID = "demo"

// promptTitle is the title a session gets from a prompt: the prompt's first line, else the name of its first attachment. Clients name a pasted file at random, so such a name is no title.
func promptTitle(text string, attachments []protocol.SessionAttachment) string {
	if strings.TrimSpace(text) == "" && len(attachments) > 0 && !strings.HasPrefix(attachments[0].Name, "pasted-") {
		text = attachments[0].Name
	}
	return protocol.DeriveSessionTitle(text)
}

// scheduleAutoTitle generates a title in the background after a completed turn of a session whose title Kaji still owns, once per session per daemon run. Side chats keep the title cut from their question.
func (m *Manager) scheduleAutoTitle(snap protocol.SessionSnapshot) {
	if snap.SideChatOf != "" || snap.Provider == demoProviderID || snap.UserTitled() || m.titleGenerator() == nil {
		return
	}
	la, ok := m.lookup(snap.ID)
	if !ok {
		return
	}
	la.mu.Lock()
	tried := la.titleTried
	la.titleTried = true
	la.mu.Unlock()
	if tried {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), autoTitleTimeout)
		defer cancel()
		if err := m.autoTitle(ctx, snap); err != nil {
			log.Printf("session %s: keeping its title: %v", snap.ID, err)
		}
	}()
}

// autoTitle replaces the title cut from the first prompt with a generated one, unless someone renamed the session meanwhile. A title generated earlier or reported by the provider is left alone.
func (m *Manager) autoTitle(ctx context.Context, snap protocol.SessionSnapshot) error {
	prompt, reply, err := m.store.FirstExchange(snap.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(prompt) == "" || (snap.Title != protocol.DeriveSessionTitle(prompt) && !protocol.IsDefaultSessionTitle(snap.Title)) {
		return nil
	}
	title, err := m.generateTitle(ctx, snap, prompt, reply)
	if err != nil {
		return err
	}
	_, err = m.applyGeneratedTitle(snap.ID, snap.Title, title, false)
	if errors.Is(err, ErrTitleChanged) || errors.Is(err, ErrUserTitle) {
		return nil
	}
	return err
}

// RegenerateTitle replaces a session's title with one generated from its first prompt and reply. A user-set title is refused with ErrUserTitle unless force is set; the new title is Kaji's (auto) either way.
func (m *Manager) RegenerateTitle(ctx context.Context, sessionID string, force bool) (protocol.SessionSnapshot, error) {
	snap, ok := m.Get(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	if snap.UserTitled() && !force {
		return protocol.SessionSnapshot{}, ErrUserTitle
	}
	prompt, reply, err := m.store.FirstExchange(sessionID)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	if strings.TrimSpace(prompt) == "" {
		return protocol.SessionSnapshot{}, errors.New("the session has no prompt to title it from yet")
	}
	title, err := m.generateTitle(ctx, snap, prompt, reply)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	return m.applyGeneratedTitle(sessionID, snap.Title, title, force)
}

func (m *Manager) generateTitle(ctx context.Context, snap protocol.SessionSnapshot, prompt, reply string) (string, error) {
	gen := m.titleGenerator()
	if gen == nil {
		return "", errors.New("title generation is not available")
	}
	title, err := gen(ctx, TitleRequest{Cwd: snap.Cwd, Prompt: prompt, Reply: reply, Provider: snap.Provider, Model: snap.Model, ThinkingOption: snap.ThinkingOption})
	if err != nil {
		return "", err
	}
	if title = strings.TrimSpace(title); title == "" {
		return "", errors.New("the model returned an empty title")
	}
	return title, nil
}

// applyGeneratedTitle sets title as Kaji's title when the session still has the title expect (compare-and-set), so a rename made while the model ran is kept.
func (m *Manager) applyGeneratedTitle(sessionID, expect, title string, force bool) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	switch {
	case la.deleted:
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	case la.snap.Title != expect:
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, ErrTitleChanged
	case la.snap.UserTitled() && !force:
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, ErrUserTitle
	}
	la.snap.Title = title
	la.snap.TitleSource = protocol.TitleSourceAuto
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}
