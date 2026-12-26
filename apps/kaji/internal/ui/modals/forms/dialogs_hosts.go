package forms

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AnyTLSForm holds what the AnyTLS tab of the add computer dialog asks for. The phone's sheet uses the last two for a pasted anytls:// link.
type AnyTLSForm struct {
	Server, Password, Fingerprint, Daemon, Credential *core.Signal[string]
}

func (f AnyTLSForm) Reset() {
	for _, v := range []*core.Signal[string]{f.Server, f.Password, f.Fingerprint, f.Daemon, f.Credential} {
		v.Set("")
	}
}

func (f AnyTLSForm) Host(name string) state.AnyTLSHost {
	return state.AnyTLSHost{Name: name, Server: f.Server.GetUntracked(), Password: f.Password.GetUntracked(), Fingerprint: f.Fingerprint.GetUntracked(), Daemon: f.Daemon.GetUntracked(), Credential: f.Credential.GetUntracked()}
}

// SessionMoveStartText names the button that starts a move or a copy to host.
func SessionMoveStartText(cx *core.Scope, copies bool, host string) string {
	if copies {
		return locales.SessionMoveStartCopy(cx, host)
	}
	return locales.SessionMoveStartMove(cx, host)
}

// SessionMoveCounts reports whether e has anything to count, which a checkout that could not be read (not a repository) has not.
func SessionMoveCounts(e protocol.SessionMoveEstimate) bool {
	return e.Files > 0 || e.Bytes > 0 || len(e.Blockers) == 0
}

// SessionMoveSummary says how much a move carries.
func SessionMoveSummary(cx *core.Scope, e protocol.SessionMoveEstimate) string {
	parts := []string{locales.SessionMoveFiles(cx, e.Files), state.FormatBytes(uint64(max(e.Bytes, 0)))}
	if e.Commits > 0 {
		parts = append(parts, locales.SessionMoveCommits(cx, e.Commits))
	}
	return strings.Join(parts, " · ")
}

// SessionMoveBlockerText says why a session cannot move, in the user's language.
func SessionMoveBlockerText(cx *core.Scope, est protocol.SessionMoveEstimate, b protocol.SessionMoveBlocker, host string) string {
	switch b.Code {
	case protocol.SessionMoveBlockBusy:
		return locales.SessionMoveBlockBusy(cx)
	case protocol.SessionMoveBlockMoved:
		return locales.SessionMoveBlockMoved(cx, b.Detail)
	case protocol.SessionMoveBlockNotRepo:
		return locales.SessionMoveBlockNotRepo(cx)
	case protocol.SessionMoveBlockNoRemote:
		return locales.SessionMoveBlockNoRemote(cx)
	case protocol.SessionMoveBlockLFS:
		return locales.SessionMoveBlockLFS(cx)
	case protocol.SessionMoveBlockSubmodules:
		return locales.SessionMoveBlockSubmodules(cx)
	case protocol.SessionMoveBlockConflicts:
		return locales.SessionMoveBlockConflicts(cx)
	case protocol.SessionMoveBlockTooLarge:
		return locales.SessionMoveBlockTooLarge(cx, state.FormatBytes(uint64(max(est.Bytes, 0))), state.FormatBytes(uint64(est.LimitBytes)))
	case protocol.SessionMoveBlockTooManyFiles:
		return locales.SessionMoveBlockTooManyFiles(cx, locales.SessionMoveFiles(cx, est.Files), strconv.Itoa(est.LimitFiles))
	case protocol.SessionMoveBlockHostOffline:
		return locales.SessionMoveBlockHostOffline(cx, host)
	case protocol.SessionMoveBlockProviderMissing:
		return locales.SessionMoveBlockProviderMissing(cx, b.Detail, host)
	case protocol.SessionMoveBlockProjectMissing:
		return locales.SessionMoveBlockProjectMissing(cx, host)
	case protocol.SessionMoveBlockBranchDiverged:
		return locales.SessionMoveBlockBranchDiverged(cx, b.Detail, host)
	}
	return b.Detail
}

// SessionMovePhase says what a move is doing.
func SessionMovePhase(cx *core.Scope, s protocol.SessionMoveSnapshot) string {
	switch s.Phase {
	case protocol.SessionMovePreparing:
		return locales.SessionMovePreparing(cx)
	case protocol.SessionMoveSending:
		return locales.SessionMoveSending(cx, s.HostName)
	case protocol.SessionMoveImporting:
		return locales.SessionMoveImporting(cx, s.HostName)
	case protocol.SessionMoveDone:
		return locales.SessionMoveDone(cx, s.HostName)
	case protocol.SessionMoveCanceled:
		return locales.SessionMoveCanceled(cx)
	}
	return locales.SessionMoveFailed(cx)
}

// SessionMovePercent is how much of a move has been sent.
func SessionMovePercent(s protocol.SessionMoveSnapshot) float32 {
	if s.Phase == protocol.SessionMoveDone {
		return 100
	}
	if s.TotalBytes <= 0 {
		return 0
	}
	return 100 * float32(s.SentBytes) / float32(s.TotalBytes)
}

// SessionMoveUncounted reports whether a move is in a phase whose length is not known.
func SessionMoveUncounted(s protocol.SessionMoveSnapshot) bool {
	return s.Phase == protocol.SessionMovePreparing || s.Phase == protocol.SessionMoveImporting
}

// SessionMoveSpeed says how much has been sent, and how fast.
func SessionMoveSpeed(cx *core.Scope, s protocol.SessionMoveSnapshot) string {
	return locales.SessionMoveProgress(cx, state.FormatBytes(uint64(s.SentBytes)), state.FormatBytes(uint64(s.TotalBytes)), state.FormatBytes(uint64(s.BytesPerSec)))
}
