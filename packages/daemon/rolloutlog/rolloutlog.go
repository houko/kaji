//go:build !js

// Package rolloutlog keeps the last rollout events of a computer in its Kaji home. `kaji rollout` is a process of its own and replaces the daemon that would pass its events on, so they wait on disk until a daemon, whichever version it is by then, has read them.
package rolloutlog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// size is how many events are kept: those of several rollouts to a few dozen hosts.
	size = 200
	// maxError bounds an error, which can be the output of a build. Its end names the cause.
	maxError = 2000
)

// Path is the file of the log in home.
func Path(home string) string { return filepath.Join(home, "rollout-log.json") }

// Append adds an event of type eventType to the log in home.
func Append(home, eventType string, r protocol.HookRollout) error {
	lock, err := config.LockFile(Path(home)+".lock", 5*time.Second)
	if err != nil {
		return err
	}
	defer lock.Release()
	events, err := Read(home)
	if err != nil {
		// A damaged log must not stop the next events.
		events = nil
	}
	r.Error = lastRunes(r.Error, maxError)
	if r.Host != nil {
		h := *r.Host
		h.Reason = lastRunes(h.Reason, maxError)
		r.Host = &h
	}
	r.Hosts, r.Nodes = slices.Clone(r.Hosts), slices.Clone(r.Nodes)
	for i := range r.Hosts {
		r.Hosts[i].Reason = lastRunes(r.Hosts[i].Reason, maxError)
	}
	for i := range r.Nodes {
		r.Nodes[i].Detail = lastRunes(r.Nodes[i].Detail, maxError)
	}
	r.Describe(eventType)
	now := time.Now().UTC()
	if n := len(events); n > 0 && !now.After(events[n-1].Time) {
		// Readers go by the time, so it has to go up, whatever the clock does.
		now = events[n-1].Time.Add(time.Microsecond)
	}
	events = append(events, protocol.HookEvent{ID: uuid.NewString(), Type: eventType, Time: now, Rollout: &r})
	return devrelease.WriteJSON(Path(home), events[max(0, len(events)-size):])
}

func lastRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return "…" + string(r[len(r)-n:])
	}
	return s
}

// Read returns the events in home, the oldest first.
func Read(home string) ([]protocol.HookEvent, error) {
	data, err := os.ReadFile(Path(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var events []protocol.HookEvent
	if err := json.Unmarshal(data, &events); err != nil {
		return nil, fmt.Errorf("%s: %w", Path(home), err)
	}
	return events, nil
}

var (
	mergeSubject  = regexp.MustCompile(`^Merge pull request #(\d+) from `)
	squashSubject = regexp.MustCompile(`^(.*\S)\s+\(#(\d+)\)$`)
)

// Merged returns the pull request that a commit with this message merged into repository, by the subjects that GitHub gives such commits.
func Merged(repository, message string) (protocol.RolloutPullRequest, bool) {
	subject, body, _ := strings.Cut(strings.TrimSpace(message), "\n")
	var pr protocol.RolloutPullRequest
	if m := mergeSubject.FindStringSubmatch(subject); m != nil {
		pr.Number, _ = strconv.Atoi(m[1])
		pr.Title, _, _ = strings.Cut(strings.TrimSpace(body), "\n")
	} else if m := squashSubject.FindStringSubmatch(subject); m != nil {
		pr.Number, _ = strconv.Atoi(m[2])
		pr.Title = m[1]
	}
	if pr.Number == 0 {
		return pr, false
	}
	if repository != "" {
		pr.URL = fmt.Sprintf("https://github.com/%s/pull/%d", repository, pr.Number)
	}
	return pr, true
}
