package protocol

import (
	"errors"
	"fmt"
	"time"
)

const (
	MsgSessionLaterAddReq     = "session.later.add.request"
	MsgSessionLaterAddResp    = "session.later.add.response"
	MsgSessionLaterChangeReq  = "session.later.change.request"
	MsgSessionLaterChangeResp = "session.later.change.response"
)

// MaxLaterMessages bounds how many messages of one session wait for their time.
const MaxLaterMessages = 20

// LaterMessage is a message the daemon sends to a session at a time the user chose. Until then it is not part of the session's work: the session reads as idle, and its queue does not wait for it.
type LaterMessage struct {
	ID          string              `json:"id"`
	Text        string              `json:"text"`
	Attachments []SessionAttachment `json:"attachments,omitempty"`
	SendAt      time.Time           `json:"sendAt"`
	CreatedAt   time.Time           `json:"createdAt"`
	// Error says why the message could not be sent when its time came. It then waits for the user, who can send or withdraw it.
	Error string `json:"error,omitempty"`
}

// LaterAddRequest keeps a message until SendAt.
type LaterAddRequest struct {
	SessionID   string              `json:"sessionId"`
	Text        string              `json:"text"`
	Attachments []SessionAttachment `json:"attachments,omitempty"`
	SendAt      time.Time           `json:"sendAt"`
}

// What a LaterChangeRequest does with the message.
const (
	LaterSendNow  = "send_now"
	LaterWithdraw = "withdraw"
)

// LaterChangeRequest sends a waiting message now or withdraws it.
type LaterChangeRequest struct {
	SessionID string `json:"sessionId"`
	MessageID string `json:"messageId"`
	Action    string `json:"action"`
}

// LaterResponse returns the session after either request.
type LaterResponse struct {
	Session SessionSnapshot `json:"session"`
}

// Validate checks a message to be sent later against the time now.
func (r LaterAddRequest) Validate(now time.Time) error {
	switch {
	case r.Text == "" && len(r.Attachments) == 0:
		return errors.New("the message is empty")
	case !r.SendAt.After(now):
		return errors.New("the time to send the message must be in the future")
	case r.SendAt.Sub(now) > MaxSnoozeAhead:
		return fmt.Errorf("a message can wait at most %d days", int(MaxSnoozeAhead/(24*time.Hour)))
	}
	return nil
}
