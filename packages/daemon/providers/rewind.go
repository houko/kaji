//go:build !js

package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ErrRewindUnsupported reports that a provider cannot natively rewind its session for the requested mode. Nothing was changed, so the caller can fall back to starting a new provider session seeded with the remaining chat history.
var ErrRewindUnsupported = errors.New("provider cannot rewind this session natively")

// RewindRequest describes a conversation rewind in provider-neutral terms. Kaji timelines do not carry provider-native message ids, so the cut is expressed as the number of trailing user prompts (turns) the provider session must drop.
type RewindRequest struct {
	Cwd             string
	Model           string
	ProviderSession *protocol.SessionPersistenceHandle
	// Mode is "conversation" or "both"; "both" means Kaji restores files itself as well.
	Mode string
	// DropTurns is how many trailing user prompts, counted from the end of the session, are removed.
	DropTurns int
	// TargetText is the text of the first removed prompt. Providers that can read their transcript use it to confirm the cut lands on the same prompt the timeline shows; empty skips the check.
	TargetText string
	// Launch is the provider profile's launch override, filled in by the registry's profile wrapper so the rewind reaches the same binary, environment and session store as the profile's turns.
	Launch LaunchOverride
}

// ConversationRewinder is implemented by providers that can rewind their own persisted session, so the next turn resumes a session that no longer contains the removed turns. Implementations must not change the original session when they return an error, except where documented.
type ConversationRewinder interface {
	RewindConversation(ctx context.Context, req RewindRequest) (*protocol.SessionPersistenceHandle, error)
}

// promptMatchesTarget reports whether a provider-side prompt is the one the Kaji timeline row holds. Kaji may prefix a chat-history handoff and append an attachments block to what it sends, so the provider prompt contains the row text rather than equalling it.
func promptMatchesTarget(providerPrompt, target string) bool {
	target = strings.TrimSpace(target)
	if target == "" {
		return true
	}
	return strings.Contains(providerPrompt, target)
}

const (
	chatHistoryOpenTag  = "<chat-history-summary>"
	chatHistoryCloseTag = "</chat-history-summary>"
)

// VoiceCallTag opens the note after a prompt that the user spoke in a voice call.
const VoiceCallTag = "<kaji-voice-call>"

// stripChatHistoryHandoff removes the chat-history block Kaji prefixes to the first prompt of a forked, rewound or switched agent.
func stripChatHistoryHandoff(prompt string) string {
	if !strings.HasPrefix(prompt, chatHistoryOpenTag) {
		return prompt
	}
	i := strings.Index(prompt, chatHistoryCloseTag)
	if i < 0 {
		return prompt
	}
	return strings.TrimLeft(prompt[i+len(chatHistoryCloseTag):], "\n")
}
