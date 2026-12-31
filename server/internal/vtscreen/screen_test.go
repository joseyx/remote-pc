package vtscreen

import (
	"bytes"
	"encoding/base64"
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
		B64        string // the bytes of a stream that is not valid UTF-8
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
	Widths      [][3]int // runs of code points xterm.js gives the same width: first, last, width
	Transitions string   // xterm.js's parser table, in base64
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

// TestMatchesXtermJS checks the screen against xterm.js 5.3.0 as the Cockpit configures it, on the
// same output: cases that pin one rule of each handler, random streams of every sequence, and two
// captures of real agents through ConPTY (agy at a permission prompt; Claude Code at a permission
// prompt, then a question) at every 250 bytes. testdata/xterm/gen.py and render.mjs regenerate
// golden.json.
func TestMatchesXtermJS(t *testing.T) {
	g := loadGolden(t)
	for i, c := range g.Streams {
		input := []byte(c.Input)
		if c.B64 != "" {
			input = decodeB64(t, c.B64)
		}
		s := New(c.Cols, c.Rows)
		s.Write(input)
		if d := sameAs(s.snap(), c.snapshot); d != "" {
			t.Errorf("stream %d (%dx%d) %q: %s", i, c.Cols, c.Rows, input, d)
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

func decodeB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The parser follows xterm.js's transition table: built the same way, it must come out the same.
func TestParserTableMatchesXtermJS(t *testing.T) {
	want := decodeB64(t, loadGolden(t).Transitions)
	if got := transitions[:]; !bytes.Equal(got, want) {
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("state %d, code %d: action %d to state %d, xterm.js action %d to state %d (of %d entries)",
					i>>8, i&0xff, got[i]>>4, got[i]&15, want[i]>>4, want[i]&15, len(want))
			}
		}
		t.Fatalf("the table has %d entries, xterm.js's %d", len(got), len(want))
	}
}

// Every code point takes the columns it takes in xterm.js, but for the emoji, which take two on
// purpose (see width.go).
func TestRuneWidthMatchesXtermJS(t *testing.T) {
	runs := loadGolden(t).Widths
	if len(runs) == 0 || runs[len(runs)-1][1] != 0x10ffff {
		t.Fatal("golden.json does not cover every code point")
	}
	bad := 0
	for _, run := range runs {
		for r := rune(run[0]); r <= rune(run[1]); r++ {
			want := run[2]
			if inTable(r, emoji) {
				if want != 1 {
					t.Errorf("U+%04X is in the emoji table, but xterm.js already gives it %d columns", r, want)
				}
				want = 2
			}
			if got := runeWidth(r); got != want && bad < 20 {
				bad++
				t.Errorf("runeWidth(U+%04X) = %d, xterm.js %d", r, got, want)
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

// A string that never ends (a window title, a hyperlink) hides what follows only up to the next
// escape sequence, as in xterm.js: ConPTY's output always has one soon.
func TestWrite_UnterminatedStringEndsAtTheNextEscape(t *testing.T) {
	s := New(20, 2)
	s.Write([]byte("\x1b]0;" + strings.Repeat("t", 100000) + "hidden"))
	s.Write([]byte("\x1b[Hvisible"))
	if got := s.Lines()[0]; got != "visible" {
		t.Errorf("row = %q, want the text after the title", got)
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

// As in xterm.js, a byte that is not UTF-8 is dropped; a character split across writes is whole.
func TestWrite_DecodesBytesThatAreNotUTF8(t *testing.T) {
	s := New(10, 1)
	s.Write([]byte("a\xffb\xe2\x94"))
	s.Write([]byte("\x80c")) // the end of "─"
	if got := s.Lines()[0]; got != "ab─c" {
		t.Errorf("row = %q", got)
	}
}

// A huge REP count ends as the same characters printed one by one would, without printing them
// all: past filling the screen, the state repeats every row.
func TestRepeat_AHugeCountEndsAsPrintingThatMany(t *testing.T) {
	setups := []string{"", "\x1b[2;3r", "\x1b[2;3r\x1b[4;1H", "\x1b[?7l", "\x1b[4h", "\x1b[3;5H", "\x1b[?6h\x1b[2;3r"}
	for _, setup := range setups {
		for _, size := range [][2]int{{5, 4}, {7, 3}, {1, 1}} {
			cols, rows := size[0], size[1]
			limit := (2*rows + 3) * cols
			for _, n := range []int{1, limit - 1, limit, limit + 1, limit + cols + 2, 3*limit + 4} {
				rep, naive := New(cols, rows), New(cols, rows)
				rep.Write([]byte(fmt.Sprintf("%sa\x1b[%db", setup, n)))
				naive.Write([]byte(setup + strings.Repeat("a", n+1)))
				if d := sameAs(rep.snap(), naive.snap()); d != "" {
					t.Errorf("%q, REP %d on %dx%d: %s", setup, n, cols, rows, d)
				}
			}
		}
	}
	// 2147483648 characters fill every row of 80 columns, the last up to 2147483648 % 80 = 48.
	s := New(80, 24)
	s.Write([]byte("a\x1b[2147483647b"))
	if got, x, _ := s.Lines(), s.x, 0; got[22] != strings.Repeat("a", 80) || got[23] != strings.Repeat("a", 48) || x != 48 {
		t.Errorf("after REP 2147483647 the last rows are %q, %q and the cursor at column %d", got[22], got[23], x)
	}
}

// Combining marks pile on one cell only up to the cap.
func TestWrite_CombiningMarksAreCapped(t *testing.T) {
	s := New(10, 1)
	s.Write([]byte("a" + strings.Repeat("\u0301", 10000)))
	if got := len(s.Lines()[0]); got > maxCombining+4 {
		t.Errorf("the row is %d bytes, want the marks capped at %d", got, maxCombining)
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
