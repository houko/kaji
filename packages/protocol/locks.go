package protocol

import "time"

// Session messages of session locks.
const (
	MsgSessionLockListReq     = "session.lock.list.request"
	MsgSessionLockListResp    = "session.lock.list.response"
	MsgSessionLockAcquireReq  = "session.lock.acquire.request"
	MsgSessionLockAcquireResp = "session.lock.acquire.response"
	MsgSessionLockReleaseReq  = "session.lock.release.request"
	MsgSessionLockReleaseResp = "session.lock.release.response"
)

// SessionLockRequest names a lock and the session that takes or gives it up. Resource is a free-form name shared by every session of the host, such as "android-emulator"; empty means the repository containing Cwd, one lock for all its worktrees.
type SessionLockRequest struct {
	// SessionID is the acting session. A release without one is the user's: it takes the lock from whoever holds it.
	SessionID string `json:"sessionId,omitempty"`
	Resource  string `json:"resource,omitempty"`
	// Cwd picks the repository; empty is the session's working directory.
	Cwd string `json:"cwd,omitempty"`
	// Reason tells the other sessions what the lock is held for.
	Reason string `json:"reason,omitempty"`
	// NoWait leaves the queue alone when another session holds the lock.
	NoWait bool `json:"noWait,omitempty"`
}

// SessionLockClaim is one session holding a lock or waiting for it. Since is when it got the lock, or joined the queue.
type SessionLockClaim struct {
	SessionID string    `json:"sessionId"`
	Title     string    `json:"title,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	Since     time.Time `json:"since"`
}

// SessionLock is a held lock with the sessions waiting for it, next one first. Repo is the main checkout of a repository lock and empty for a named resource.
type SessionLock struct {
	Name   string             `json:"name"`
	Repo   string             `json:"repo,omitempty"`
	Holder SessionLockClaim   `json:"holder"`
	Queue  []SessionLockClaim `json:"queue,omitempty"`
}

// SessionLockAcquireResult says whether the session holds the lock now. Position is its place in the queue, 1 being next, and 0 when it does not wait.
type SessionLockAcquireResult struct {
	Acquired bool        `json:"acquired"`
	Position int         `json:"position,omitempty"`
	Lock     SessionLock `json:"lock"`
	Guidance string      `json:"guidance"`
}

// SessionLockReleaseResult says whether there was a claim to give up; Next is the session that holds the lock now.
type SessionLockReleaseResult struct {
	Name     string            `json:"name"`
	Released bool              `json:"released"`
	Next     *SessionLockClaim `json:"next,omitempty"`
}
