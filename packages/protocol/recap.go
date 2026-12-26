package protocol

import "time"

// SessionRecap says in a sentence or two where a session stands, for a user who comes back to it. The metadata model writes it from the beginning and the end of the conversation; it is never part of the timeline and no agent sees it.
type SessionRecap struct {
	Text string `json:"text"`
	// Ask is what the user wanted from the session in the first place, in a few words; empty when its beginning does not say.
	Ask string `json:"ask,omitempty"`
	// Epoch and Sequence are the end of the timeline the recap covers.
	Epoch     int       `json:"epoch"`
	Sequence  int64     `json:"sequence"`
	CreatedAt time.Time `json:"createdAt"`
}

// CurrentRecap returns the recap while nothing has happened since it was written, and nil otherwise.
func (a SessionSnapshot) CurrentRecap() *SessionRecap {
	if a.Recap == nil || a.ActiveTurnID != "" || a.Recap.Epoch != a.Epoch || a.Recap.Sequence != a.LastSequence {
		return nil
	}
	return a.Recap
}
