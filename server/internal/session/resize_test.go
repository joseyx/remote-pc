package session

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// repaintPTY stands in for a ConPTY terminal: what the program writes comes out of Read, and every
// Resize repaints the screen, even to the same size, as ConPTY does (a Cockpit or phone resizes a
// terminal each time it shows it).
type repaintPTY struct {
	out  chan []byte
	done chan struct{}
	once sync.Once
}

func newRepaintPTY() *repaintPTY {
	return &repaintPTY{out: make(chan []byte, 16), done: make(chan struct{})}
}

func (p *repaintPTY) Read(b []byte) (int, error) {
	select {
	case data := <-p.out:
		return copy(b, data), nil
	case <-p.done:
		return 0, io.EOF
	}
}

func (p *repaintPTY) Write(b []byte) (int, error) { return len(b), nil }

func (p *repaintPTY) Close() error {
	p.once.Do(func() { close(p.done) })
	return nil
}

func (p *repaintPTY) Resize(cols, rows uint16) error {
	p.out <- []byte(fmt.Sprintf("\x1b[H\x1b[2Jscreen %dx%d", cols, rows))
	return nil
}

func (p *repaintPTY) ProcessID() int { return 0 }

func (p *repaintPTY) Wait() (int, error) {
	<-p.done
	return 0, nil
}

// startRepaintSession runs the read loop of an idle agent terminal on p. The returned channel
// gets each chunk once the loop is done with it (activity included).
func startRepaintSession(t *testing.T, p *repaintPTY) (*Session, chan []byte) {
	t.Helper()
	seen := make(chan []byte, 16)
	s := &Session{
		ID:        "resize-1",
		Name:      "Antigravity (Brif)",
		Role:      "agy",
		IsRunning: true,
		pty:       p,
		buffer:    newRingBuffer(64 * 1024),
		listeners: map[chan []byte]struct{}{seen: {}},
	}
	go s.readLoop()
	t.Cleanup(func() { _ = p.Close() })
	return s, seen
}

// waitChunk waits until the read loop has handled a chunk containing want.
func waitChunk(t *testing.T, seen chan []byte, want string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case data := <-seen:
			if strings.Contains(string(data), want) {
				return
			}
		case <-deadline:
			t.Fatalf("the read loop never handled %q", want)
		}
	}
}

func TestResize_TheRepaintIsNotActivity(t *testing.T) {
	p := newRepaintPTY()
	s, seen := startRepaintSession(t, p)

	// A new size, the same size again (ConPTY repaints anyway), then another size.
	for _, size := range [][2]uint16{{90, 25}, {90, 25}, {131, 37}} {
		if err := s.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		waitChunk(t, seen, fmt.Sprintf("screen %dx%d", size[0], size[1]))
		if info := s.ToInfo(); info.LastOutputAt != nil || info.ActivityState != ActivityStateIdle {
			t.Fatalf("after a resize to %dx%d: lastOutputAt=%v activity=%q, want no output and idle",
				size[0], size[1], info.LastOutputAt, info.ActivityState)
		}
	}
	if !strings.Contains(string(s.GetHistory()), "screen 131x37") {
		t.Fatal("the repaint must still reach the history and the screen")
	}
}

func TestResize_TheProgramsOutputStillCounts(t *testing.T) {
	p := newRepaintPTY()
	s, seen := startRepaintSession(t, p)

	p.out <- []byte("thinking...") // no resize: the program writing
	waitChunk(t, seen, "thinking")
	if s.ToInfo().LastOutputAt == nil {
		t.Fatal("the program's output must count as activity")
	}

	// Back-date the last output, so any new activity shows whatever the clock's resolution.
	old := time.Now().Add(-time.Hour).UnixNano()
	s.lastOutputUnix.Store(old)
	if err := s.Resize(90, 25); err != nil {
		t.Fatal(err)
	}
	waitChunk(t, seen, "screen 90x25")
	if got := s.lastOutputUnix.Load(); got != old {
		t.Fatalf("the repaint moved the last output to %v", time.Unix(0, got))
	}

	// Once the resize is older than ResizeEchoWindow, the program's output counts again.
	s.mu.Lock()
	s.resizedAt = s.resizedAt.Add(-ResizeEchoWindow - time.Millisecond)
	s.resizeRunFrom = s.resizedAt
	s.mu.Unlock()
	p.out <- []byte("done")
	waitChunk(t, seen, "done")
	if got := s.lastOutputUnix.Load(); got == old {
		t.Fatal("output after the repaint settled must count as activity")
	}
}

func TestResizeEcho_WindowAndRunCap(t *testing.T) {
	note := func(s *Session, at time.Time) {
		s.mu.Lock()
		s.noteResize(at)
		s.mu.Unlock()
	}
	t0 := time.Now()
	ms := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }

	s := &Session{}
	if s.resizeEcho(t0) {
		t.Fatal("output with no resize is not an echo")
	}
	note(s, t0)
	for _, c := range []struct {
		at   time.Time
		want bool
	}{
		{ms(10), true},
		{t0.Add(ResizeEchoWindow), true},
		{t0.Add(ResizeEchoWindow + time.Millisecond), false},
	} {
		if got := s.resizeEcho(c.at); got != c.want {
			t.Errorf("one resize at 0, output at %v: echo=%v, want %v", c.at.Sub(t0), got, c.want)
		}
	}

	// A drag resizes every 0.5 s: the run hides output for at most ResizeEchoMax, so an agent at
	// work keeps counting as active while a window is dragged.
	drag := &Session{}
	for n := 0; n <= 1500; n += 500 {
		note(drag, ms(n))
	}
	if !drag.resizeEcho(ms(1510)) {
		t.Error("output 1.51 s into a drag, 10 ms after a resize, should be its echo")
	}
	note(drag, ms(2000))
	if drag.resizeEcho(t0.Add(ResizeEchoMax + time.Millisecond)) {
		t.Errorf("output %v into a drag should count: the run is capped at ResizeEchoMax", ResizeEchoMax+time.Millisecond)
	}

	// A pause longer than ResizeEchoWindow ends the run: the next resize starts a new one.
	next := t0.Add(2*time.Second + ResizeEchoWindow + time.Millisecond)
	note(drag, next)
	if !drag.resizeEcho(next.Add(10 * time.Millisecond)) {
		t.Error("a resize after a pause starts a new run, and its repaint is an echo")
	}
}
