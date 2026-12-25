package git

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSharedReads(t *testing.T) {
	var g sharedReads
	started, stopped, answer := make(chan struct{}, 4), make(chan struct{}, 4), make(chan string)
	read := func(ctx context.Context) (any, error) {
		started <- struct{}{}
		select {
		case a := <-answer:
			return a, nil
		case <-ctx.Done():
			stopped <- struct{}{}
			return nil, ctx.Err()
		}
	}
	type result struct {
		val any
		err error
	}
	ask := func(ctx context.Context) chan result {
		out := make(chan result, 1)
		go func() {
			v, err := g.do(ctx, "repo", read)
			out <- result{v, err}
		}()
		return out
	}
	waiting := func(want int) {
		t.Helper()
		for range 1000 {
			g.mu.Lock()
			r := g.runs["repo"]
			ok := r != nil && r.waiting == want
			g.mu.Unlock()
			if ok {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("the read never had %d callers", want)
	}

	// One read answers both, also after the caller that began it gave up.
	first, leave := context.WithCancel(t.Context())
	a := ask(first)
	<-started
	b := ask(t.Context())
	waiting(2)
	leave()
	if r := <-a; !errors.Is(r.err, context.Canceled) {
		t.Fatalf("the caller that left got %v, %v", r.val, r.err)
	}
	answer <- "status"
	if r := <-b; r.val != "status" || r.err != nil {
		t.Fatalf("the caller that stayed got %v, %v", r.val, r.err)
	}

	// Nobody waits any more: the read stops, and the next caller gets one of its own.
	only, leave := context.WithCancel(t.Context())
	c := ask(only)
	<-started
	leave()
	<-c
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("a read nobody waits for goes on")
	}
	d := ask(t.Context())
	<-started
	answer <- "new"
	if r := <-d; r.val != "new" || r.err != nil {
		t.Fatalf("the next caller got %v, %v", r.val, r.err)
	}
	if len(started) != 0 {
		t.Fatal("a caller that shares a read began another")
	}
}
