//go:build !js

package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TitleRequest is what a title generator gets: the agent's first prompt and reply, its directory and the model it runs on.
type TitleRequest struct {
	Cwd            string
	Prompt         string
	Reply          string
	Provider       string
	Model          string
	ThinkingOption string
}

// TitleGenerator drafts an agent title with the metadata generation model.
type TitleGenerator func(ctx context.Context, req TitleRequest) (string, error)

var (
	// ErrUserTitle refuses to replace a title the user chose without force.
	ErrUserTitle = errors.New("the title was set by the user; regenerate with force to replace it")
	// ErrTitleChanged reports a title renamed while a new one was being generated; the rename wins.
	ErrTitleChanged = errors.New("the title changed while a new one was being generated")
)

// autoTitleTimeout bounds one background title generation, leaving the generator's own deadline room to report.
const autoTitleTimeout = 6 * time.Minute

// SetTitleGenerator registers the model that writes agent titles after the first turn and on regenerate. Without one, agents keep the title cut from their first prompt.
func (m *Manager) SetTitleGenerator(gen TitleGenerator) {
	m.titleGen.Store(&gen)
}

func (m *Manager) titleGenerator() TitleGenerator {
	if p := m.titleGen.Load(); p != nil {
		return *p
	}
	return nil
}

// titleSourceFor is who a new agent's title counts as set by: the config's explicit source, else the user when the request named the agent.
func titleSourceFor(cfg protocol.AgentConfig) protocol.TitleSource {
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

// promptTitle is the title an agent gets from a prompt: the prompt's first line, else the name of its first attachment. Clients name a pasted file at random, so such a name is no title.
func promptTitle(text string, attachments []protocol.AgentAttachment) string {
	if strings.TrimSpace(text) == "" && len(attachments) > 0 && !strings.HasPrefix(attachments[0].Name, "pasted-") {
		text = attachments[0].Name
	}
	return protocol.DeriveAgentTitle(text)
}

// scheduleAutoTitle generates a title in the background after a completed turn of an agent whose title Kaji still owns, once per agent per daemon run. Side chats keep the title cut from their question.
func (m *Manager) scheduleAutoTitle(snap protocol.AgentSnapshot) {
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
			log.Printf("agent %s: keeping its title: %v", snap.ID, err)
		}
	}()
}

// autoTitle replaces the title cut from the first prompt with a generated one, unless someone renamed the agent meanwhile. A title generated earlier or reported by the provider is left alone.
func (m *Manager) autoTitle(ctx context.Context, snap protocol.AgentSnapshot) error {
	prompt, reply, err := m.store.FirstExchange(snap.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(prompt) == "" || (snap.Title != protocol.DeriveAgentTitle(prompt) && snap.Title != protocol.DefaultAgentTitle) {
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

// RegenerateTitle replaces an agent's title with one generated from its first prompt and reply. A user-set title is refused with ErrUserTitle unless force is set; the new title is Kaji's (auto) either way.
func (m *Manager) RegenerateTitle(ctx context.Context, agentID string, force bool) (protocol.AgentSnapshot, error) {
	snap, ok := m.Get(agentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	if snap.UserTitled() && !force {
		return protocol.AgentSnapshot{}, ErrUserTitle
	}
	prompt, reply, err := m.store.FirstExchange(agentID)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	if strings.TrimSpace(prompt) == "" {
		return protocol.AgentSnapshot{}, errors.New("the agent has no prompt to title it from yet")
	}
	title, err := m.generateTitle(ctx, snap, prompt, reply)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	return m.applyGeneratedTitle(agentID, snap.Title, title, force)
}

func (m *Manager) generateTitle(ctx context.Context, snap protocol.AgentSnapshot, prompt, reply string) (string, error) {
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

// applyGeneratedTitle sets title as Kaji's title when the agent still has the title expect (compare-and-set), so a rename made while the model ran is kept.
func (m *Manager) applyGeneratedTitle(agentID, expect, title string, force bool) (protocol.AgentSnapshot, error) {
	la, ok := m.lookup(agentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	switch {
	case la.deleted:
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	case la.snap.Title != expect:
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, ErrTitleChanged
	case la.snap.UserTitled() && !force:
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, ErrUserTitle
	}
	la.snap.Title = title
	la.snap.TitleSource = protocol.TitleSourceAuto
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}
