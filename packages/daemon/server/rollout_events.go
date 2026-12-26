//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// rolloutCheck is how often the daemon looks whether a rollout ended. Only a changed file is read.
	rolloutCheck = 2 * time.Second
	// maxRolloutError bounds the error of an event, which can be the output of a build. Its end names the cause.
	maxRolloutError = 2000
)

// rolloutRecord is the part of a rollout.State that the events need. The packages behind that type are for the computer that builds, so the daemon reads the file itself.
type rolloutRecord struct {
	Commit     string                     `json:"commit"`
	Version    string                     `json:"version"`
	Phase      string                     `json:"phase"`
	Error      string                     `json:"error"`
	StartedAt  time.Time                  `json:"startedAt"`
	FinishedAt *time.Time                 `json:"finishedAt"`
	Nodes      []protocol.HookRolloutNode `json:"nodes"`
}

// key names the end of a rollout. A finished one is checked again and again, and can wait for a node and be done once more, which is no news.
func (r *rolloutRecord) key() string {
	if r == nil || r.FinishedAt == nil || r.Phase != "done" && r.Phase != "failed" {
		return ""
	}
	return r.Commit + " " + r.StartedAt.UTC().Format(time.RFC3339Nano) + " " + r.Phase
}

func (r *rolloutRecord) event() protocol.HookEvent {
	typ := protocol.HookRolloutDone
	if r.Phase == "failed" {
		typ = protocol.HookRolloutFailed
	}
	out := &protocol.HookRollout{Commit: r.Commit, Version: r.Version, Error: lastRunes(r.Error, maxRolloutError), StartedAt: r.StartedAt, FinishedAt: *r.FinishedAt, Nodes: r.Nodes}
	for i := range out.Nodes {
		out.Nodes[i].Detail = lastRunes(out.Nodes[i].Detail, maxRolloutError)
	}
	return protocol.HookEvent{Type: typ, Rollout: out}
}

func lastRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return "…" + string(r[len(r)-n:])
	}
	return s
}

// watchRollouts publishes the end of every `kaji rollout` whose state is in home. That runs in a process of its own and replaces this daemon on the way, so it leaves its state in a file, and the last end that was published is in one too. The end of a rollout from before the first watch is not published.
func watchRollouts(log *slog.Logger, home string, every time.Duration, publish func(protocol.HookEvent)) (stop func()) {
	file, seenFile := filepath.Join(home, "rollouts", "state.json"), filepath.Join(home, "rollout-events.json")
	var seen struct {
		Last string `json:"last"`
	}
	first := true
	if b, err := os.ReadFile(seenFile); err == nil && json.Unmarshal(b, &seen) == nil {
		first = false
	}
	var read time.Time
	check := func() {
		info, err := os.Stat(file)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				// The first rollout of this computer is news.
				first = false
			}
			return
		}
		if info.ModTime().Equal(read) {
			return
		}
		b, err := os.ReadFile(file)
		var state struct {
			Rollout *rolloutRecord `json:"rollout"`
		}
		if err == nil {
			err = json.Unmarshal(b, &state)
		}
		if err != nil {
			log.Warn("rollout events: read the state", "error", err)
			read = info.ModTime()
			return
		}
		read = info.ModTime()
		key, quiet := state.Rollout.key(), first
		first = false
		if key == seen.Last && !quiet || key == "" && !quiet {
			return
		}
		if key != "" && !quiet {
			publish(state.Rollout.event())
		}
		seen.Last = key
		if b, err = json.Marshal(seen); err == nil {
			err = config.WriteFileAtomic(seenFile, b, 0o600)
		}
		if err != nil {
			log.Warn("rollout events: save what was sent", "error", err)
		}
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			check()
			select {
			case <-quit:
				return
			case <-t.C:
			}
		}
	}()
	return func() {
		close(quit)
		<-done
	}
}
