//go:build !js && !ios && !android

package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
)

// Publication is the build that a Promoter offers to everybody else, or is about to. It is kept in publish.json, apart from the state of the rollouts, because it goes on beside them.
type Publication struct {
	Build Build `json:"build"`
	// Error is why the last try failed. It is tried again until it works or a newer build takes its place.
	Error string `json:"error,omitempty"`
	// Released is when the build became an official release.
	Released *time.Time `json:"released,omitempty"`
	// Since is the commit that was released before.
	Since string `json:"since,omitempty"`
}

func publicationPath(dir string) string { return filepath.Join(dir, "publish.json") }

// LoadPublication reads the publication in dir. It is nil before the first one.
func LoadPublication(dir string) (*Publication, error) {
	data, err := os.ReadFile(publicationPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p Publication
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", publicationPath(dir), err)
	}
	return &p, nil
}

// publisher uploads builds that work on the nodes and makes them official releases. The upload is a copy for everybody else, so no rollout ever waits for it, however slow the target is.
type publisher struct {
	dir      string
	target   Target
	promoter Promoter
	retry    time.Duration
	log      func(format string, args ...any)
	// queue holds the newest build that was offered. One that waits when the next one comes is left out.
	queue chan Build
	cur   *Publication
	// published reports a release.
	published func(ctx context.Context, p Publication)
}

// newPublisher returns the publisher for the target of r, or nil when the target is no Promoter.
func (r *Runner) newPublisher() (*publisher, error) {
	promoter, ok := r.Target.(Promoter)
	if !ok {
		return nil, nil
	}
	cur, err := LoadPublication(r.Dir)
	if err != nil {
		return nil, err
	}
	return &publisher{dir: r.Dir, target: r.Target, promoter: promoter, retry: r.Retry, log: r.Log, queue: make(chan Build, 1), cur: cur, published: r.tellPublished}, nil
}

// offer hands over a build without waiting. Only one goroutine may call it.
func (p *publisher) offer(b Build) {
	select {
	case <-p.queue:
	default:
	}
	p.queue <- b
}

// run publishes what is offered until ctx ends, beginning with what the last watch did not finish.
func (p *publisher) run(ctx context.Context) {
	for {
		p.publish(ctx)
		var again <-chan time.Time
		if p.cur != nil && p.cur.Released == nil {
			again = time.After(p.retry)
		}
		select {
		case <-ctx.Done():
			return
		case b := <-p.queue:
			p.take(b)
		case <-again:
		}
	}
}

func (p *publisher) take(b Build) {
	if p.cur == nil || p.cur.Build.Commit != b.Commit || p.cur.Build.Version != b.Version {
		next := &Publication{Build: b}
		if p.cur != nil {
			next.Since = p.cur.Since
			if p.cur.Released != nil {
				next.Since = p.cur.Build.Commit
			}
		}
		p.cur = next
	}
}

// publish tries the current publication once.
func (p *publisher) publish(ctx context.Context) {
	if p.cur == nil || p.cur.Released != nil || ctx.Err() != nil {
		return
	}
	p.save()
	version, before := p.cur.Build.Version, p.cur.Error
	if before == "" {
		p.log("uploading %s to %s", version, p.target)
	}
	uctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	b, err := p.promoter.Complete(uctx, p.cur.Build)
	if err == nil {
		p.cur.Build = b
		p.save()
		err = p.target.Upload(uctx, b)
	}
	if err == nil {
		err = p.promoter.Promote(uctx, p.cur.Build)
	}
	switch {
	case ctx.Err() != nil:
		return
	case err != nil:
		p.cur.Error = err.Error()
		if p.cur.Error != before {
			p.log("%s could not be uploaded to %s and is tried again: %v", version, p.target, err)
		}
	default:
		now := time.Now()
		p.cur.Error, p.cur.Released = "", &now
		p.log("%s is released", version)
	}
	p.save()
	if p.cur.Released != nil {
		p.published(ctx, *p.cur)
	}
}

func (p *publisher) save() {
	if err := devrelease.WriteJSON(publicationPath(p.dir), p.cur); err != nil {
		p.log("%v", err)
	}
}
