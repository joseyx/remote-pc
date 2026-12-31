package session

import "orbit/internal/vtscreen"

// The screen of each terminal, kept from its output so Orbit can read what the terminal shows (an
// agent's permission prompt or question, the last lines of a run) with no client attached. It sees
// all the output, the repaint after a resize included: a repaint is not activity (see resizeEcho),
// but it is what the terminal shows.

// writeScreen feeds output to the terminal's screen, making the screen at the terminal's size on
// the first write.
func (s *Session) writeScreen(data []byte) {
	s.screenMu.Lock()
	defer s.screenMu.Unlock()
	if s.screen == nil {
		s.mu.RLock()
		cols, rows := s.Cols, s.Rows
		s.mu.RUnlock()
		if cols == 0 {
			cols = 120 // startPTY's default size
		}
		if rows == 0 {
			rows = 30
		}
		s.screen = vtscreen.New(int(cols), int(rows))
	}
	s.screen.Write(data)
}

// resizeScreen gives the screen the terminal's new size. Resize calls it before resizing the PTY,
// so the repaint that answers the resize is drawn at the new size.
func (s *Session) resizeScreen(cols, rows uint16) {
	s.screenMu.Lock()
	defer s.screenMu.Unlock()
	if s.screen != nil {
		s.screen.Resize(int(cols), int(rows))
	}
}

// seedScreen draws a restored terminal's history, the output it showed before Orbit restarted.
// Call it before the read loop starts.
func (s *Session) seedScreen() {
	if history := s.buffer.Tail(subscribeReplayMaxBytes); len(history) > 0 {
		s.writeScreen(history)
	}
}

// ScreenLines returns the text of each row the terminal shows, top to bottom and without trailing
// spaces, or nil while it has written nothing.
func (s *Session) ScreenLines() []string {
	s.screenMu.Lock()
	defer s.screenMu.Unlock()
	if s.screen == nil {
		return nil
	}
	return s.screen.Lines()
}
