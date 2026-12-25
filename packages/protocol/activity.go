package protocol

// ActivityKind is what a session does at the moment, finer than its SessionStatus. It is an open string: a client reads a kind it does not know as ActivityWorking.
type ActivityKind string

const (
	// ActivityWorking is a running turn that does nothing more specific: the model thinks or writes its reply, or a tool runs that has no kind of its own.
	ActivityWorking ActivityKind = "working"
	// ActivityWriting changes files.
	ActivityWriting ActivityKind = "writing"
	// ActivityTesting runs tests.
	ActivityTesting ActivityKind = "testing"
	// ActivityBuilding compiles or bundles.
	ActivityBuilding ActivityKind = "building"
	// ActivityReading reads or searches files or pages.
	ActivityReading ActivityKind = "reading"
	// ActivityCommand runs any other command.
	ActivityCommand ActivityKind = "command"
	// ActivityWaiting goes on once something else happens: the user answers, another session or a subagent ends, a lock is free, a usage limit resets, or a command that only waits returns.
	ActivityWaiting ActivityKind = "waiting"
	// ActivityIdle does nothing.
	ActivityIdle ActivityKind = "idle"
)

// activityRank orders kinds by how much they say about work that does several things at once, the most telling highest. Unknown kinds rank lowest.
var activityRank = map[ActivityKind]int{
	ActivityTesting:  8,
	ActivityBuilding: 7,
	ActivityWriting:  6,
	ActivityWaiting:  5,
	ActivityCommand:  4,
	ActivityReading:  3,
	ActivityWorking:  2,
	ActivityIdle:     1,
}

// MoreTelling returns the kind that says more about work that does both a and b.
func MoreTelling(a, b ActivityKind) ActivityKind {
	if activityRank[b] > activityRank[a] {
		return b
	}
	return a
}

// SessionActivity is what a session does at the moment. Its snapshot's Activity only tells what a running turn does, so waiting and idle are read from the rest of the snapshot, and a daemon that does not send Activity still gives working, waiting or idle.
func SessionActivity(a SessionSnapshot) ActivityKind {
	switch {
	case a.Archived || a.Status == SessionStatusClosed:
		return ActivityIdle
	case SessionNeedsInput(a), a.WaitingOn != nil, a.UsageLimit.WaitingForReset() && a.Status == SessionStatusError:
		return ActivityWaiting
	case inTurn(a):
		if activityRank[a.Activity] > 0 {
			return a.Activity
		}
		return ActivityWorking
	case hasRunningSubagent(a):
		return ActivityWaiting
	}
	return ActivityIdle
}
