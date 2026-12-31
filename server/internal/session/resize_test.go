package session

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/agentstate"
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

// An agent without hooks reported done minutes ago. Opening its bubble repaints the terminal,
// which must keep the report; the program writing again, even within ResizeEchoWindow of that
// resize, must retire it.
func TestResize_RealOutputAfterTheRepaintRetiresAnOldReport(t *testing.T) {
	p := newRepaintPTY()
	s, seen := startRepaintSession(t, p)
	now := time.Now()
	s.lastOutputUnix.Store(now.Add(-3 * time.Minute).UnixNano()) // the work that ended in the report
	rep := &agentstate.Report{State: agentstate.ReportDone, At: now.Add(-2 * time.Minute)}
	state := func() agentstate.Result {
		t.Helper()
		sig := agentstate.Signals{Running: true, Report: rep}
		if last := s.ToInfo().LastOutputAt; last != nil {
			sig.LastOutput = *last
		}
		// Seen once the terminal is quiet again, past the working window.
		return agentstate.Compute(sig, time.Now().Add(agentstate.DefaultConfig.WorkingWindow+time.Second), agentstate.DefaultConfig)
	}

	if err := s.Resize(90, 25); err != nil { // the bubble is opened
		t.Fatal(err)
	}
	waitChunk(t, seen, "screen 90x25")
	if r := state(); r.Reason != agentstate.ReasonReportDone {
		t.Fatalf("after the repaint: %s (%s), want the done report kept", r.State, r.Reason)
	}

	time.Sleep(ResizeEchoPause + 50*time.Millisecond) // the repaint is over; still in the window
	p.out <- []byte("next task...")
	waitChunk(t, seen, "next task")
	if r := state(); r.Reason == agentstate.ReasonReportDone {
		t.Fatal("the program wrote after its report, so the report must no longer count")
	}
}

func TestResizeEcho_BurstPauseWindowAndRunCap(t *testing.T) {
	note := func(s *Session, at time.Time) {
		s.mu.Lock()
		s.noteResize(at)
		s.mu.Unlock()
	}
	t0 := time.Now()
	ms := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }
	type chunk struct {
		at   int // ms after t0
		want bool
	}
	check := func(name string, s *Session, chunks []chunk) {
		t.Helper()
		for _, c := range chunks {
			if got := s.resizeEcho(ms(c.at)); got != c.want {
				t.Errorf("%s: output at %d ms: echo=%v, want %v", name, c.at, got, c.want)
			}
		}
	}
	pause := int(ResizeEchoPause / time.Millisecond)

	if (&Session{}).resizeEcho(t0) {
		t.Fatal("output with no resize is not an echo")
	}

	// ConPTY repaints at 1 ms and Claude Code redraws at 16 ms (measured): one burst, the repaint.
	// Output after a pause is the program's, and so is what follows it.
	repaint := &Session{}
	note(repaint, t0)
	check("repaint", repaint, []chunk{{1, true}, {16, true}, {16 + pause + 1, false}, {16 + pause + 11, false}})

	// No output right after the resize: the first one, after a pause, is the program's.
	silent := &Session{}
	note(silent, t0)
	check("silent", silent, []chunk{{pause + 1, false}})

	// A program writing without pause (a spinner every 100 ms) counts again after ResizeEchoWindow.
	spinner := &Session{}
	note(spinner, t0)
	var spin []chunk
	for n := 100; n <= 1000; n += 100 {
		spin = append(spin, chunk{n, true})
	}
	check("spinner", spinner, append(spin, chunk{1100, false}))

	// A drag resizes every 0.5 s while an agent writes: the run hides output for at most
	// ResizeEchoMax, so an agent at work keeps counting as active while a window is dragged.
	drag := &Session{}
	for n := 0; n <= 2000; n += 100 { // in time order: a resize, then the output after it
		if n%500 == 0 {
			note(drag, ms(n))
		}
		check("drag", drag, []chunk{{n + 10, n+10 <= int(ResizeEchoMax/time.Millisecond)}})
	}

	// A pause longer than ResizeEchoWindow ends the run: the next resize starts a new one.
	next := 2000 + int(ResizeEchoWindow/time.Millisecond) + 1
	note(drag, ms(next))
	check("drag after a pause", drag, []chunk{{next + 1, true}})
}
