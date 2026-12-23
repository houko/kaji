package remotedesktop

import (
	"context"
	"fmt"
	"time"
)

// Video runs serve as owner's stream id and returns when it does. It is listed and stopped as every stream is: stopping it ends serve's context and waits for it.
func (s *Service) Video(owner Owner, id uint32, serve func(context.Context) error) error {
	if err := s.Admit(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := &stream{key: streamKey{client: owner.ClientID, id: id}, owner: owner, startedAt: time.Now(), cancel: cancel, done: make(chan struct{})}
	s.mu.Lock()
	if s.streams[st.key] != nil {
		s.mu.Unlock()
		return fmt.Errorf("remote desktop stream %d is already running", id)
	}
	s.streams[st.key] = st
	s.mu.Unlock()
	s.notify()
	var err error
	// The switch may have gone off before the stream was listed.
	if s.opts.Enabled() {
		err = serve(ctx)
	} else {
		err = ErrDisabled
	}
	close(st.done)
	if s.takeIf(st) {
		s.notify()
	}
	return err
}

// takeIf forgets st and reports whether it was still listed.
func (s *Service) takeIf(st *stream) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams[st.key] != st {
		return false
	}
	delete(s.streams, st.key)
	return true
}
