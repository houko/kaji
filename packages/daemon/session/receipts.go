//go:build !js

package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	// ErrRequestKeyConflict reports a retried client message ID whose text or attachments differ from the first delivery.
	ErrRequestKeyConflict = errors.New("session_request_key_conflict")
	// ErrRequestOutcomeUnknown reports a message whose delivery started but was never confirmed (daemon stopped mid-send).
	ErrRequestOutcomeUnknown = errors.New("session_request_outcome_unknown")
	// ErrSessionIDConflict reports a caller-chosen session ID that is already registered.
	ErrSessionIDConflict = errors.New("session_id_conflict")
	// ErrNoProvider means a request names neither a provider nor a session profile and comes from no session whose provider it could take.
	ErrNoProvider = errors.New("no provider given: name a provider or a session profile")
)

// messageReceipts serializes deliveries per (session, client message ID) so concurrent retries cannot both run.
type messageReceipts struct {
	mu    sync.Mutex
	locks map[string]*receiptLock
}

type receiptLock struct {
	mu   sync.Mutex
	refs int
}

func newMessageReceipts() *messageReceipts {
	return &messageReceipts{locks: make(map[string]*receiptLock)}
}

func (r *messageReceipts) lock(sessionID, messageID string) func() {
	key := sessionID + "\x00" + messageID
	r.mu.Lock()
	l := r.locks[key]
	if l == nil {
		l = &receiptLock{}
		r.locks[key] = l
	}
	l.refs++
	r.mu.Unlock()
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		r.mu.Lock()
		l.refs--
		if l.refs == 0 {
			delete(r.locks, key)
		}
		r.mu.Unlock()
	}
}

// messageFingerprint identifies the request a client message ID was first used for.
func messageFingerprint(req protocol.SendSessionMessageRequest) string {
	b, _ := json.Marshal(struct {
		Text        string                       `json:"text"`
		Attachments []protocol.SessionAttachment `json:"attachments,omitempty"`
	}{req.Text, req.Attachments})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// withReceipt runs deliver at most once per client message ID and hands it that ID, which is "" for a message without one. A completed retry returns the session's current snapshot; a retry with different content is rejected. deliver must not send with a receipt again.
func (m *Manager) withReceipt(req protocol.SendSessionMessageRequest, deliver func(messageID string) (protocol.SessionSnapshot, error)) (protocol.SessionSnapshot, error) {
	messageID := protocol.NormalizeClientMessageID(req.ClientMessageID)
	if messageID == "" {
		return deliver("")
	}
	unlock := m.receipts.lock(req.SessionID, messageID)
	defer unlock()

	fp := messageFingerprint(req)
	existing, ok, err := m.store.GetMessageReceipt(req.SessionID, messageID)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	if ok {
		if existing.Fingerprint != fp {
			return protocol.SessionSnapshot{}, ErrRequestKeyConflict
		}
		if existing.State != store.MessageReceiptCompleted {
			return protocol.SessionSnapshot{}, ErrRequestOutcomeUnknown
		}
		snap, found := m.Get(req.SessionID)
		if !found {
			return protocol.SessionSnapshot{}, errors.New("session not found")
		}
		return snap, nil
	}

	if err := m.store.SaveMessageReceipt(req.SessionID, messageID, store.MessageReceipt{Fingerprint: fp, State: store.MessageReceiptPending}); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	snap, err := deliver(messageID)
	if err != nil {
		// A delivery only fails before the prompt is recorded or dispatched, so the same ID may be retried.
		_ = m.store.DeleteMessageReceipt(req.SessionID, messageID)
		return protocol.SessionSnapshot{}, err
	}
	if err := m.store.SaveMessageReceipt(req.SessionID, messageID, store.MessageReceipt{Fingerprint: fp, State: store.MessageReceiptCompleted}); err != nil {
		return snap, err
	}
	return snap, nil
}
