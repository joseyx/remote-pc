package vtscreen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type golden struct {
	Streams []struct {
		Cols, Rows int
		Input      string
		snapshot
	}
	Fixtures []struct {
		Name       string
		Cols, Rows int
		Cuts       []struct {
			Upto int
			snapshot
		}
	}
}

type snapshot struct {
	Lines []string
	X, Y  int
	Alt   bool
}

func loadGolden(t *testing.T) golden {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "xterm", "golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Streams) == 0 || len(g.Fixtures) == 0 {
		t.Fatal("golden.json has no cases")
	}
	return g
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (s *Screen) snap() snapshot {
	x, y := s.Cursor()
	return snapshot{Lines: s.Lines(), X: x, Y: y, Alt: s.buf == s.alt}
}

// sameAs reports how got differs from xterm.js's want, or "" when they agree. xterm.js pads rows
// with spaces; Lines trims them.
func sameAs(got, want snapshot) string {
	var diffs []string
	for i := range got.Lines {
		if w := strings.TrimRight(want.Lines[i], " "); got.Lines[i] != w {
			diffs = append(diffs, fmt.Sprintf("row %d: got %q, xterm.js %q", i, got.Lines[i], w))
		}
	}
	if got.X != want.X || got.Y != want.Y {
		diffs = append(diffs, fmt.Sprintf("cursor: got %d,%d, xterm.js %d,%d", got.X, got.Y, want.X, want.Y))
	}
	if got.Alt != want.Alt {
		diffs = append(diffs, fmt.Sprintf("alternate buffer: got %v, xterm.js %v", got.Alt, want.Alt))
	}
	return strings.Join(diffs, "; ")
}

// TestMatchesXtermJS checks the screen against xterm.js 5.3.0, the terminal of Orbit's Cockpit, on
// the same output: random streams of every supported sequence, and two captures of real agents
// through ConPTY (agy at a permission prompt; Claude Code at a permission prompt, then a
// question) at every 250 bytes. testdata/xterm/gen.py and render.html regenerate golden.json.
func TestMatchesXtermJS(t *testing.T) {
	g := loadGolden(t)
	for i, c := range g.Streams {
		s := New(c.Cols, c.Rows)
		s.Write([]byte(c.Input))
		if d := sameAs(s.snap(), c.snapshot); d != "" {
			t.Errorf("stream %d (%dx%d) %q: %s", i, c.Cols, c.Rows, c.Input, d)
		}
	}
	for _, f := range g.Fixtures {
		data := readFixture(t, f.Name)
		for _, cut := range f.Cuts {
			s := New(f.Cols, f.Rows)
			s.Write(data[:cut.Upto])
			if d := sameAs(s.snap(), cut.snapshot); d != "" {
				t.Errorf("%s up to byte %d: %s", f.Name, cut.Upto, d)
			}
		}
	}
}

// Output arrives in chunks of any size: a sequence or a UTF-8 character may be split across reads.
func TestWrite_SplitAnywhereGivesTheSameScreen(t *testing.T) {
	for _, f := range loadGolden(t).Fixtures {
		data := readFixture(t, f.Name)
		whole := New(f.Cols, f.Rows)
		whole.Write(data)
		for _, size := range []int{1, 2, 3, 7, 4096} {
			s := New(f.Cols, f.Rows)
			for i := 0; i < len(data); i += size {
				s.Write(data[i:min(i+size, len(data))])
			}
			if got, want := strings.Join(s.Lines(), "\n"), strings.Join(whole.Lines(), "\n"); got != want {
				t.Errorf("%s in chunks of %d bytes:\n%s\nwant\n%s", f.Name, size, got, want)
			}
		}
	}
}

// The captures cut where each agent waits on the user: the screen shows the whole dialog, as the
// person at the terminal sees it.
func TestWrite_AgentPromptsReadAsOnScreen(t *testing.T) {
	agy := readFixture(t, "agy-permission.bin")
	s := New(120, 32)
	s.Write(agy)
	wantRows(t, "agy", s.Lines(), map[int]string{
		17: "Requesting permission for:",
		18: "   echo orbit-prompt-test",
		20: "Run this command?",
		21: "> 1. Yes, run command",
		22: "  2. Yes, and always allow in this conversation for commands that start with 'echo orbit-prompt-test'",
		24: "  4. No, cancel",
		26: "  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
	})

	claude := readFixture(t, "claude-prompts.bin")
	s = New(120, 34)
	s.Write(claude[:4273]) // the Bash permission prompt
	wantRows(t, "claude permission", s.Lines(), map[int]string{
		19: " Bash command",
		23: ` node -e "setTimeout(()=>console.log(9),20000)"`,
		26: " Do you want to proceed?",
		27: " > 1. Yes",
		30: "   4. No",
		32: " tab to amend · ctrl+x r to report unwanted prompt · esc to cancel",
	})
	s = New(120, 34)
	s.Write(claude) // then its question
	wantRows(t, "claude question", s.Lines(), map[int]string{
		25: "  Tea or coffee?",
		26: "  > 1. Tea",
		27: "       You prefer tea.",
		30: "    3. Type something else",
	})
}

func wantRows(t *testing.T, name string, lines []string, want map[int]string) {
	t.Helper()
	for row, w := range want {
		if lines[row] != w {
			t.Errorf("%s row %d = %q, want %q\nscreen:\n%s", name, row, lines[row], w, strings.Join(lines, "\n"))
			return
		}
	}
}

func TestResize_KeepsTheCursorLineAndClampsTheSize(t *testing.T) {
	s := New(10, 4)
	s.Write([]byte("one\r\ntwo\r\nthree\r\nfour"))
	s.Resize(6, 2)
	if got := strings.Join(s.Lines(), "|"); got != "three|four" {
		t.Errorf("after shrinking, lines = %q, want the cursor's line and the one above", got)
	}
	if x, y := s.Cursor(); x != 4 || y != 1 {
		t.Errorf("cursor = %d,%d, want 4,1", x, y)
	}
	s.Write([]byte("!"))
	if got := s.Lines()[1]; got != "four!" {
		t.Errorf("writing after the resize gives %q, want %q", got, "four!")
	}

	s.Resize(100000, 0)
	if cols, rows := s.Size(); cols != MaxCols || rows != 1 {
		t.Errorf("size = %dx%d, want %dx1", cols, rows, MaxCols)
	}
	if New(-3, 999999).rows != MaxRows {
		t.Error("New does not clamp the rows")
	}
}

func TestResize_CutsAWideCharacterAtTheNewEdge(t *testing.T) {
	s := New(10, 2)
	s.Write([]byte("abcd漢字"))
	s.Resize(5, 2)
	if got := s.Lines()[0]; got != "abcd" {
		t.Errorf("after the resize, row = %q, want the half character gone", got)
	}
}

// A window title that never ends must not swallow the rest of the output.
func TestWrite_UnterminatedStringEndsAtItsCap(t *testing.T) {
	s := New(20, 2)
	s.Write([]byte("\x1b]0;" + strings.Repeat("t", maxStringLen+10) + "visible"))
	// Past the cap the rest of the title prints as text: what matters is that the output after
	// it shows.
	if got := s.Lines()[0]; !strings.HasSuffix(got, "visible") {
		t.Errorf("row = %q, want the text after the capped title", got)
	}
	s = New(20, 2)
	s.Write([]byte("\x1b]8;;http://example\x1b\\link\x1b]8;;\x07!"))
	if got := s.Lines()[0]; got != "link!" {
		t.Errorf("hyperlink row = %q, want only its text", got)
	}
}

func TestWrite_AutowrapOffKeepsTheLastColumn(t *testing.T) {
	s := New(5, 2)
	s.Write([]byte("\x1b[?7labcdefg\x1b[?7h\r\n12345"))
	if got := strings.Join(s.Lines(), "|"); got != "abcdg|12345" {
		t.Errorf("lines = %q", got)
	}
}

func TestWrite_DecodesBytesThatAreNotUTF8(t *testing.T) {
	s := New(10, 1)
	s.Write([]byte("a\xffb\xe2\x94"))
	s.Write([]byte("\x80c")) // the end of "─"
	if got := s.Lines()[0]; got != "a\ufffdb─c" {
		t.Errorf("row = %q", got)
	}
}

// A capture replaced without regenerating golden.json would be compared only in part.
func TestGoldenCoversTheCaptures(t *testing.T) {
	for _, f := range loadGolden(t).Fixtures {
		data := readFixture(t, f.Name)
		if last := f.Cuts[len(f.Cuts)-1].Upto; last != len(data) {
			t.Errorf("%s: golden.json stops at byte %d of %d: regenerate it", f.Name, last, len(data))
		}
	}
}
