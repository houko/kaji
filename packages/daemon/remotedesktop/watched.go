package remotedesktop

// ScreenWatched reports whether a client sees this computer's own screen or a session operates it. A phone or tablet attached to the computer has a screen of its own.
func (s *Service) ScreenWatched() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.controllers) > 0 {
		return true
	}
	for _, st := range s.streams {
		if !st.display.IsDevice() {
			return true
		}
	}
	return false
}
