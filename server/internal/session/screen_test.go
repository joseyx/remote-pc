package session

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// drawPTY repaints on every Resize as ConPTY does, drawing a row as wide as the new size, and
// returns from Resize only once the read loop has handled the repaint, as a fast ConPTY can.
type drawPTY struct {
	*repaintPTY
	t    *testing.T
	seen chan []byte
}

func (p *drawPTY) Resize(cols, rows uint16) error {
	tag := fmt.Sprintf("screen %dx%d", cols, rows)
	p.out <- []byte("\x1b[H\x1b[2J" + strings.Repeat("=", int(cols)) + "\r\n" + tag)
	waitChunk(p.t, p.seen, tag)
	return nil
}

func startScreenSession(t *testing.T) (*Session, *drawPTY) {
	t.Helper()
	seen := make(chan []byte, 16)
	p := &drawPTY{repaintPTY: newRepaintPTY(), t: t, seen: seen}
	s := &Session{
		ID:        "screen-1",
		Role:      "claude",
		IsRunning: true,
		Cols:      90,
		Rows:      25,
		pty:       p,
		buffer:    newRingBuffer(64 * 1024),
		listeners: map[chan []byte]struct{}{seen: {}},
	}
	go s.readLoop()
	t.Cleanup(func() { _ = p.Close() })
	return s, p
}

func TestScreen_FollowsTheTerminalsOutput(t *testing.T) {
	s, p := startScreenSession(t)
	if lines := s.ScreenLines(); lines != nil {
		t.Fatalf("before any output, ScreenLines = %q, want nil", lines)
	}
	p.out <- []byte("hello\r\nwor")
	p.out <- []byte("ld\x1b[1;1HH")
	waitChunk(t, p.seen, "ld")
	lines := s.ScreenLines()
	if len(lines) != 25 {
		t.Fatalf("the screen has %d rows, want the terminal's 25", len(lines))
	}
	if lines[0] != "Hello" || lines[1] != "world" {
		t.Errorf("screen starts %q, %q; want %q, %q", lines[0], lines[1], "Hello", "world")
	}
}

// A client resizes a terminal every time it shows it, and ConPTY repaints the whole screen right
// away: the screen must already have the new size when that repaint is read, or the repaint is
// drawn at the old width and wraps.
func TestScreen_ResizeDrawsTheRepaintAtTheNewSize(t *testing.T) {
	s, p := startScreenSession(t)
	p.out <- []byte("prompt> ")
	waitChunk(t, p.seen, "prompt")

	if err := s.Resize(131, 37); err != nil {
		t.Fatal(err)
	}
	lines := s.ScreenLines()
	if len(lines) != 37 {
		t.Fatalf("the screen has %d rows, want 37", len(lines))
	}
	if lines[0] != strings.Repeat("=", 131) || lines[1] != "screen 131x37" {
		t.Errorf("the repaint was not drawn at the new size:\n%s", strings.Join(lines[:3], "\n"))
	}
}

// After Orbit restarts, a terminal's screen comes from the history it kept, so a prompt that was
// open still shows before the terminal writes anything new.
func TestScreen_RestoredTerminalShowsItsHistory(t *testing.T) {
	s := &Session{Cols: 40, Rows: 5, buffer: newRingBuffer(64 * 1024)}
	s.buffer.Write([]byte("old output\r\n\x1b[?1049h\x1b[H Do you want to proceed?\r\n > 1. Yes\r\n   2. No"))
	s.seedScreen()
	lines := s.ScreenLines()
	if len(lines) != 5 || lines[0] != " Do you want to proceed?" || lines[1] != " > 1. Yes" {
		t.Errorf("restored screen = %q", lines)
	}

	empty := &Session{Cols: 40, Rows: 5, buffer: newRingBuffer(1024)}
	empty.seedScreen()
	if lines := empty.ScreenLines(); lines != nil {
		t.Errorf("a terminal with no history has screen %q, want nil", lines)
	}
}

// slowResizePTY holds its first Resize until released, as a busy ConPTY can, and records the sizes
// it ends up applying, in order.
type slowResizePTY struct {
	*repaintPTY
	entered, release chan struct{}
	mu               sync.Mutex
	calls            int
	applied          []string
}

func (p *slowResizePTY) Resize(cols, rows uint16) error {
	p.mu.Lock()
	p.calls++
	first := p.calls == 1
	p.mu.Unlock()
	if first {
		close(p.entered)
		<-p.release
	}
	p.mu.Lock()
	p.applied = append(p.applied, fmt.Sprintf("%dx%d", cols, rows))
	p.mu.Unlock()
	return nil
}

// Two clients resizing one terminal at once must leave the screen and the PTY at the same size,
// the size of whichever call came last, even when the first is still inside the PTY call.
func TestScreen_ConcurrentResizesLeaveTheScreenAtThePTYsSize(t *testing.T) {
	seen := make(chan []byte, 16)
	p := &slowResizePTY{repaintPTY: newRepaintPTY(), entered: make(chan struct{}), release: make(chan struct{})}
	s := &Session{ID: "screen-2", IsRunning: true, Cols: 90, Rows: 25, pty: p,
		buffer: newRingBuffer(64 * 1024), listeners: map[chan []byte]struct{}{seen: {}}}
	go s.readLoop()
	t.Cleanup(func() { _ = p.Close() })
	p.out <- []byte("prompt> ")
	waitChunk(t, seen, "prompt")

	errs := make(chan error, 2)
	go func() { errs <- s.Resize(100, 30) }()
	<-p.entered
	go func() { errs <- s.Resize(140, 40) }()
	time.Sleep(50 * time.Millisecond) // time for the second call to run ahead, if it can
	close(p.release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}

	p.mu.Lock()
	applied := p.applied
	p.mu.Unlock()
	s.screenMu.Lock()
	cols, rows := s.screen.Size()
	s.screenMu.Unlock()
	if screen := fmt.Sprintf("%dx%d", cols, rows); len(applied) != 2 || applied[1] != screen || screen != "140x40" {
		t.Errorf("the PTY was sized %v and the screen ended %s; want both last at the second call's 140x40", applied, screen)
	}
}
