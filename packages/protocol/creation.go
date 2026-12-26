package protocol

import (
	"errors"
	"strings"
)

// Idempotent creation lifecycle (Paseo creation.subscribe / workspace.create.update / agent.create.update).
const (
	MsgCreationSubscribeReq  = "creation.subscribe.request"
	MsgCreationSubscribeResp = "creation.subscribe.response"
	MsgWorkspaceCreateUpdate = "workspace.create.update"
	MsgSessionCreateUpdate   = "session.create.update"
	// MsgPlacementUpdate tells the client that asked for a placed workspace, with Subscribe set, what the work waits for.
	MsgPlacementUpdate = "workspace.placement.update"
)

// MaxIdempotencyKeyLength bounds client-chosen creation keys, matching Paseo's protocol schema.
const MaxIdempotencyKeyLength = 512

// CreationKind names which resource a keyed creation request produces.
type CreationKind string

const (
	CreationKindWorkspace CreationKind = "workspace"
	CreationKindSession   CreationKind = "session"
)

// CreationPhase is the committed milestone of a keyed creation.
type CreationPhase string

const (
	CreationAccepted       CreationPhase = "accepted"
	CreationWorkspaceReady CreationPhase = "workspace_ready"
	CreationSessionReady   CreationPhase = "session_ready"
	CreationPromptStarted  CreationPhase = "prompt_started"
	CreationCompleted      CreationPhase = "completed"
	CreationFailed         CreationPhase = "failed"
)

// Terminal reports whether no further phase follows.
func (p CreationPhase) Terminal() bool {
	return p == CreationCompleted || p == CreationFailed
}

// CreationStage is the side-effecting step a creation was performing.
type CreationStage string

const (
	CreationStageWorkspace CreationStage = "workspace"
	CreationStageSession   CreationStage = "session"
	CreationStagePrompt    CreationStage = "prompt"
)

// CreationSnapshot is the persisted, revisioned state of one keyed creation request.
type CreationSnapshot struct {
	Kind           CreationKind     `json:"kind"`
	IdempotencyKey string           `json:"idempotencyKey"`
	Revision       int              `json:"revision"`
	Phase          CreationPhase    `json:"phase"`
	WorkspaceID    string           `json:"workspaceId,omitempty"`
	SessionID      string           `json:"sessionId,omitempty"`
	Workspace      *Workspace       `json:"workspace,omitempty"`
	Session        *SessionSnapshot `json:"session,omitempty"`
	Error          string           `json:"error,omitempty"`
	FailedStage    CreationStage    `json:"failedStage,omitempty"`
	OutcomeUnknown bool             `json:"outcomeUnknown,omitempty"`
}

// PlacementUpdate is one step of finding a host for new work.
type PlacementUpdate struct {
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
	// Message is a sentence for the user.
	Message string `json:"message"`
}

// CreationSubscribeRequest reads (and optionally follows) the creation registered under a key.
type CreationSubscribeRequest struct {
	Kind           CreationKind `json:"kind"`
	IdempotencyKey string       `json:"idempotencyKey"`
	// Subscribe defaults to true; false only reads the current snapshot.
	Subscribe *bool `json:"subscribe,omitempty"`
}

// CreationSubscribeResponse carries the current snapshot, or nil when the daemon never saw the key.
type CreationSubscribeResponse struct {
	Snapshot *CreationSnapshot `json:"snapshot"`
}

// NormalizeIdempotencyKey trims a creation key and rejects oversized ones.
func NormalizeIdempotencyKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if len(key) > MaxIdempotencyKeyLength {
		return "", errors.New("idempotencyKey exceeds 512 characters")
	}
	return key, nil
}

// NormalizeClientMessageID trims a client-chosen message ID; empty means the daemon assigns one.
func NormalizeClientMessageID(id string) string {
	return strings.TrimSpace(id)
}
