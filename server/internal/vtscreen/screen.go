// Package vtscreen keeps the visible screen of a terminal from its output stream, so Orbit can read
// what a terminal shows (an agent's permission prompt or question, the last lines of a stuck run)
// without a client attached.
//
// It is a port of what decides the text on screen in xterm.js 5.3.0, the terminal of Orbit's
// Cockpit, as the Cockpit configures it: its escape-sequence parser (the same transition table and
// actions), the handler of every sequence that moves the cursor or changes text, its UTF-8
// decoding and its character widths. Following xterm.js handler for handler, quirks included,
// means Orbit reads the screen the person sees in the Cockpit; testdata/xterm checks the two
// against each other. Colors and other attributes are dropped, except DECSCA's protection, which
// decides what a selective erase keeps.
//
// Where it departs from xterm.js, on purpose:
//   - Emoji take two columns, as ConPTY and the programs that write them count them; xterm.js
//     5.3 gives them one (see width.go).
//   - Lines that scroll off the top are not kept: only the screen is. A few handlers count rows
//     from the top of the scrollback, and those count as xterm.js does (see buffer.ybase).
//   - Where xterm.js throws and drops the rest of a write (ED 1 on the last row, at its last
//     column, with nothing scrolled off yet), the screen goes on.
//   - The combining marks on one character are capped at maxCombining bytes, and REP repeats a
//     character no more times than it takes to fill the screen and come back to the same state.
//   - Resize keeps text from the top left, without reflowing it.
//
// A Screen is not safe for concurrent use.
package vtscreen

import (
	"strings"
	"unicode/utf8"
)

// Size limits: a client cannot make a screen allocate without bound.
const (
	MaxCols = 1000
	MaxRows = 500
)

// scrollback is how many lines the Cockpit keeps above the screen: xterm.js's default.
const scrollback = 1000

// maxCombining caps the bytes of a character and the combining marks written after it.
const maxCombining = 256

type cell struct {
	code  rune    // 0: no character
	width uint8   // 1, or 2 for a wide character; 0 for its right half, or for a zero-width character written at the first column
	prot  bool    // protected by DECSCA: a selective erase keeps it
	comb  *string // a character and the combining marks on it; code is 0 then
}

// nullCell is an empty cell: what a line starts with and what an erase leaves.
var nullCell = cell{width: 1}

func (c cell) hasContent() bool { return c.code != 0 || c.comb != nil }

type line struct {
	cells   []cell
	wrapped bool // the line continues the one above (xterm.js's isWrapped)
}

func newLine(cols int) *line {
	l := &line{cells: make([]cell, cols)}
	l.reset()
	return l
}

func (l *line) reset() {
	for i := range l.cells {
		l.cells[i] = nullCell
	}
	l.wrapped = false
}

// at and set ignore a column off the line, as xterm.js's typed arrays do.
func (l *line) at(i int) cell {
	if i < 0 || i >= len(l.cells) {
		return cell{}
	}
	return l.cells[i]
}

func (l *line) set(i int, c cell) {
	if i >= 0 && i < len(l.cells) {
		l.cells[i] = c
	}
}

// buffer is the normal screen or the alternate one. Each has its own scroll region, tab stops and
// saved cursor, as in xterm.js.
type buffer struct {
	lines       []*line
	top, bottom int // the scroll region, 0-based and inclusive
	tabs        [MaxCols + 1]bool
	saved       savedCursor
	scrollback  int // lines xterm.js keeps above this screen: the Cockpit's for the normal one, none for the alternate one

	// ybase counts the lines scrolled off the top, up to scrollback: xterm.js's ybase, which
	// some of its handlers count rows from.
	ybase int
	// aboveCode is the last character of the line right above the screen, while ybase > 0.
	aboveCode rune
}

type savedCursor struct {
	x, y    int // y counts from the top of the scrollback, as in xterm.js
	prot    bool
	charset *charset
}

func newBuffer(cols, rows, scrollback int) *buffer {
	b := &buffer{lines: make([]*line, rows), bottom: rows - 1, scrollback: scrollback}
	for i := range b.lines {
		b.lines[i] = newLine(cols)
	}
	b.resetTabStops(cols)
	return b
}

// clear blanks the alternate buffer when the normal one comes back: xterm.js's Buffer.clear. The
// saved cursor stays.
func (b *buffer) clear(cols, rows int) {
	for _, l := range b.lines {
		l.reset()
	}
	b.top, b.bottom = 0, rows-1
	b.ybase = 0
	b.resetTabStops(cols)
}

// resetTabStops puts a tab stop every 8 columns.
func (b *buffer) resetTabStops(cols int) {
	b.tabs = [MaxCols + 1]bool{}
	for x := 0; x < cols; x += 8 {
		b.tabs[x] = true
	}
}

// extendTabStops adds stops every 8 columns past the last one, after a resize.
func (b *buffer) extendTabStops(cols int) {
	x := cols
	if !b.tabs[x] {
		x = b.prevStop(x, cols)
	}
	for ; x < cols; x += 8 {
		b.tabs[x] = true
	}
}

func (b *buffer) nextStop(x, cols int) int {
	e := x + 1
	for e < cols && !b.tabs[e] {
		e++
	}
	return clamp(e, 0, cols-1)
}

func (b *buffer) prevStop(x, cols int) int {
	e := x - 1
	for e > 0 && !b.tabs[e] {
		e--
	}
	return clamp(e, 0, cols-1)
}

// shiftUp moves lines top+n..bottom up by n and blanks the n lines freed at the bottom.
func (b *buffer) shiftUp(top, bottom, n int) {
	for n = min(n, bottom-top+1); n > 0; n-- {
		freed := b.lines[top]
		copy(b.lines[top:bottom], b.lines[top+1:bottom+1])
		freed.reset()
		b.lines[bottom] = freed
	}
}

// shiftDown moves lines top..bottom-n down by n and blanks the n lines freed at the top.
func (b *buffer) shiftDown(top, bottom, n int) {
	for n = min(n, bottom-top+1); n > 0; n-- {
		freed := b.lines[bottom]
		copy(b.lines[top+1:bottom+1], b.lines[top:bottom])
		freed.reset()
		b.lines[top] = freed
	}
}

// Screen is the visible screen of one terminal.
type Screen struct {
	cols, rows int
	main, alt  *buffer
	buf        *buffer // main or alt
	x, y       int     // the cursor; x is cols right after a character went to the last column

	insert      bool // IRM
	convertEol  bool // LNM: a line feed returns to the first column too; like xterm.js's option of the same name, a reset keeps it
	origin      bool // DECOM
	wraparound  bool // DECAWM
	reverseWrap bool // xterm's reverse wraparound (mode ?45)
	prot        bool // DECSCA: what is written now is protected

	charset *charset    // the one in use: gsets[glevel], unless DECRC brought back another
	gsets   [4]*charset // G0..G3
	glevel  int

	// the parser
	state     int
	params    params
	collect   uint32 // a CSI's private prefix and intermediate bytes, or an ESC's, one per byte
	preceding rune   // what REP repeats: xterm.js's precedingCodepoint
	pending   []byte // an incomplete UTF-8 sequence from the end of the last write
	decoded   []rune
}

// New returns a blank screen of cols by rows, clamped to 1..MaxCols and 1..MaxRows.
func New(cols, rows int) *Screen {
	s := &Screen{}
	s.cols, s.rows = clampSize(cols, rows)
	s.reset()
	return s
}

// reset is RIS (ESC c): everything goes back to how a new screen starts, but the size and LNM.
func (s *Screen) reset() {
	s.main = newBuffer(s.cols, s.rows, scrollback)
	s.alt = newBuffer(s.cols, s.rows, 0)
	s.buf = s.main
	s.x, s.y = 0, 0
	s.insert, s.origin, s.reverseWrap, s.prot = false, false, false, false
	s.wraparound = true
	s.resetCharsets()
	s.state = stGround
	s.clearParams()
	s.preceding = 0
}

func clampSize(cols, rows int) (int, int) {
	return clamp(cols, 1, MaxCols), clamp(rows, 1, MaxRows)
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Size returns the screen's columns and rows.
func (s *Screen) Size() (cols, rows int) { return s.cols, s.rows }

// Resize changes the screen's size. Text keeps its place from the top left; when rows shrink below
// the cursor, the top lines go first, so the cursor's line stays on screen, as in xterm.js. The
// scroll region resets to the whole screen.
func (s *Screen) Resize(cols, rows int) {
	cols, rows = clampSize(cols, rows)
	if cols == s.cols && rows == s.rows {
		return
	}
	shift := 0
	if s.y >= rows {
		shift = s.y - rows + 1
	}
	for _, b := range []*buffer{s.main, s.alt} {
		n := 0
		if b == s.buf {
			n = shift // the cursor's buffer shifts; the other one keeps its top
		}
		b.resize(cols, rows, n)
	}
	s.cols, s.rows = cols, rows
	s.x = min(s.x, cols-1)
	s.y = clamp(s.y-shift, 0, rows-1)
}

func (b *buffer) resize(cols, rows, shift int) {
	lines := make([]*line, rows)
	for y := range lines {
		if src := y + shift; src < len(b.lines) {
			lines[y] = b.lines[src].resized(cols)
		} else {
			lines[y] = newLine(cols)
		}
	}
	b.lines = lines
	b.top, b.bottom = 0, rows-1
	b.saved.x = min(b.saved.x, cols-1)
	b.saved.y = max(b.saved.y-shift, 0)
	b.extendTabStops(cols)
}

func (l *line) resized(cols int) *line {
	if cols == len(l.cells) {
		return l
	}
	n := newLine(cols)
	n.wrapped = l.wrapped
	copy(n.cells, l.cells)
	// A wide character cut in half at the new right edge goes.
	if cols < len(l.cells) && n.cells[cols-1].width == 2 {
		n.cells[cols-1] = nullCell
	}
	return n
}

// Lines returns the text of every row, top to bottom, without trailing spaces, as xterm.js's
// translateToString gives it.
func (s *Screen) Lines() []string {
	out := make([]string, s.rows)
	var b strings.Builder
	for y, l := range s.buf.lines {
		b.Reset()
		end := l.trimmedLength()
		for x := 0; x < end; {
			c := l.cells[x]
			switch {
			case c.comb != nil:
				b.WriteString(*c.comb)
			case c.code != 0:
				b.WriteRune(c.code)
			default:
				b.WriteByte(' ')
			}
			x += max(int(c.width), 1)
		}
		out[y] = strings.TrimRight(b.String(), " ")
	}
	return out
}

// trimmedLength is where a line's text ends: after its last character, counting that one's width.
func (l *line) trimmedLength() int {
	for x := len(l.cells) - 1; x >= 0; x-- {
		if c := l.cells[x]; c.hasContent() {
			return min(x+int(c.width), len(l.cells))
		}
	}
	return 0
}

// lastCode is the character in a line's last column, as the windowsMode heuristic reads it: for
// a combined character, its last code unit.
func (l *line) lastCode() rune {
	c := l.cells[len(l.cells)-1]
	if c.comb != nil {
		r, _ := utf8.DecodeLastRuneInString(*c.comb)
		return r
	}
	return c.code
}

// Cursor returns the cursor's column and row, 0-based. Right after a character went to the last
// column, the column is one past it.
func (s *Screen) Cursor() (x, y int) { return s.x, s.y }

// Write feeds terminal output to the screen. A sequence or a UTF-8 character may be split across
// writes.
func (s *Screen) Write(p []byte) {
	if len(s.pending) > 0 {
		p = append(s.pending, p...)
		s.pending = nil
	}
	var rest []byte
	s.decoded, rest = decode(s.decoded[:0], p)
	if len(rest) > 0 {
		s.pending = append([]byte(nil), rest...)
	}
	s.parse(s.decoded)
	if cap(s.decoded) > 1<<16 {
		s.decoded = nil // a burst of output does not keep its buffer
	}
}
