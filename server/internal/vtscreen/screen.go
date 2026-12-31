// Package vtscreen keeps the visible screen of a terminal from its output stream, so Orbit can read
// what a terminal shows (an agent's permission prompt or question, the last lines of a stuck run)
// without a client attached.
//
// It understands the subset of VT/xterm sequences that terminals actually receive here. On Windows
// that is what ConPTY sends: ConPTY renders the console itself and writes only cursor positioning
// (CUP, CUF), line and screen erase (EL, ED, ECH), colors (SGR), cursor visibility and a few modes,
// whatever the program wrote. Elsewhere the program's own output arrives as is, so the common xterm
// set is covered too: relative cursor moves, insert and delete, scroll regions, the alternate screen
// and DEC line drawing. Colors and other attributes are dropped: only the text matters.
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

// maxStringLen caps an OSC or DCS string, so one that is never terminated does not hide the rest of
// the output. Window titles and hyperlinks are far shorter.
const maxStringLen = 64 * 1024

type cell struct {
	r    rune // 0 is a blank
	cont bool // the right half of the wide character in the cell before
}

type cursor struct {
	x, y int
}

// buffer is the main screen or the alternate one. Each keeps its own saved cursor and scroll
// region, as in xterm.js.
type buffer struct {
	grid        [][]cell
	saved       cursor
	top, bottom int // scroll region, 0-based and inclusive
}

func newBuffer(cols, rows int) *buffer {
	return &buffer{grid: blankGrid(cols, rows), bottom: rows - 1}
}

// Screen is the visible screen of one terminal.
type Screen struct {
	cols, rows int
	main, alt  *buffer
	buf        *buffer // main or alt

	x, y        int  // the cursor, shared by both buffers
	wrapPending bool // the cursor sits past the last column: the next character wraps first
	autowrap    bool
	lineDrawing bool // G0 is DEC special graphics (ESC ( 0)
	last        rune // the character printed right before the current sequence, for REP
	repChar     rune // last, as it was when the sequence being parsed started

	// parser
	state   parserState
	params  []int
	param   int
	hasNum  bool
	prefix  byte // CSI private prefix: '?', '>', '<' or '='
	inter   []byte
	strEsc  bool   // an ESC inside an OSC or DCS string: a following '\' ends it
	strLen  int    // bytes of the current string so far
	pending []byte // an incomplete UTF-8 sequence from the end of the last write
}

type parserState int

const (
	stGround parserState = iota
	stEscape
	stEscInter // ESC followed by intermediate bytes
	stCSI
	stString // OSC, DCS, SOS, PM or APC: skipped until BEL or ST
)

// New returns a blank screen of cols by rows, clamped to 1..MaxCols and 1..MaxRows.
func New(cols, rows int) *Screen {
	s := &Screen{autowrap: true}
	s.cols, s.rows = clampSize(cols, rows)
	s.main, s.alt = newBuffer(s.cols, s.rows), newBuffer(s.cols, s.rows)
	s.buf = s.main
	return s
}

func clampSize(cols, rows int) (int, int) {
	if cols < 1 {
		cols = 1
	}
	if cols > MaxCols {
		cols = MaxCols
	}
	if rows < 1 {
		rows = 1
	}
	if rows > MaxRows {
		rows = MaxRows
	}
	return cols, rows
}

func blankGrid(cols, rows int) [][]cell {
	g := make([][]cell, rows)
	for i := range g {
		g[i] = make([]cell, cols)
	}
	return g
}

// Size returns the screen's columns and rows.
func (s *Screen) Size() (cols, rows int) { return s.cols, s.rows }

// Resize changes the screen's size. Text keeps its place from the top left; when rows shrink below
// the cursor, the top lines go first, so the cursor's line stays on screen, as in xterm. The scroll
// region resets to the whole screen.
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
		b.grid = resizeGrid(b.grid, cols, rows, n)
		b.saved = clampCursor(b.saved, cols, rows)
		b.top, b.bottom = 0, rows-1
	}
	s.cols, s.rows = cols, rows
	s.y -= shift
	s.x, s.y = clamp(s.x, 0, cols-1), clamp(s.y, 0, rows-1)
	s.wrapPending = false
}

func resizeGrid(g [][]cell, cols, rows, shift int) [][]cell {
	out := blankGrid(cols, rows)
	for y := 0; y < rows; y++ {
		src := y + shift
		if src >= len(g) {
			break
		}
		row := g[src]
		n := copy(out[y], row)
		// A wide character cut in half at the new right edge goes.
		if n > 0 && n < len(row) && row[n].cont {
			out[y][n-1] = cell{}
		}
	}
	return out
}

func clampCursor(c cursor, cols, rows int) cursor {
	return cursor{x: clamp(c.x, 0, cols-1), y: clamp(c.y, 0, rows-1)}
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

// Lines returns the text of every row, top to bottom, without trailing spaces.
func (s *Screen) Lines() []string {
	out := make([]string, s.rows)
	var b strings.Builder
	for y, row := range s.buf.grid {
		b.Reset()
		for _, c := range row {
			switch {
			case c.cont:
			case c.r == 0:
				b.WriteByte(' ')
			default:
				b.WriteRune(c.r)
			}
		}
		out[y] = strings.TrimRight(b.String(), " ")
	}
	return out
}

// Cursor returns the cursor's column and row, 0-based. While a wrap is pending (a character was
// just written to the last column) the column is one past the last, as xterm.js reports it.
func (s *Screen) Cursor() (x, y int) {
	if s.wrapPending {
		return s.cols, s.y
	}
	return s.x, s.y
}

// Write feeds terminal output to the screen. A sequence may be split across writes.
func (s *Screen) Write(p []byte) {
	if len(s.pending) > 0 {
		p = append(s.pending, p...)
		s.pending = nil
	}
	for i := 0; i < len(p); {
		b := p[i]
		if b < utf8.RuneSelf || s.state != stGround {
			s.byte(b)
			i++
			continue
		}
		if !utf8.FullRune(p[i:]) {
			s.pending = append([]byte(nil), p[i:]...)
			return
		}
		r, n := utf8.DecodeRune(p[i:])
		s.print(r)
		i += n
	}
}

func (s *Screen) byte(b byte) {
	switch s.state {
	case stGround:
		if b < 0x20 || b == 0x7f {
			s.control(b)
			return
		}
		s.print(rune(b))
	case stEscape:
		s.escape(b)
	case stEscInter:
		if b >= 0x20 && b <= 0x2f {
			s.inter = append(s.inter, b)
			return
		}
		if b == 0x1b {
			s.startEscape()
			return
		}
		if b < 0x20 {
			s.control(b)
			return
		}
		s.escDispatch(b)
		s.state = stGround
	case stCSI:
		s.csiByte(b)
	case stString:
		s.strLen++
		switch {
		case b == 0x07, s.strEsc && b == '\\':
			s.state = stGround
		case s.strLen > maxStringLen:
			s.state = stGround // never terminated: give the text back to the screen
		default:
			s.strEsc = b == 0x1b
		}
	}
}

func (s *Screen) control(b byte) {
	if b != 0x1b {
		s.last = 0
	}
	switch b {
	case 0x08: // BS
		if s.x > 0 {
			s.x--
		}
		s.wrapPending = false
	case 0x09: // HT
		s.tab(1)
	case 0x0a, 0x0b, 0x0c: // LF, VT, FF
		s.lineFeed()
	case 0x0d: // CR
		s.x = 0
		s.wrapPending = false
	case 0x1b:
		s.startEscape()
	}
}

func (s *Screen) startEscape() {
	s.state = stEscape
	s.inter = s.inter[:0]
	// REP repeats only a character printed right before it, as in xterm.js.
	s.repChar, s.last = s.last, 0
}

func (s *Screen) escape(b byte) {
	switch {
	case b == '[':
		s.state = stCSI
		s.params = s.params[:0]
		s.param, s.hasNum, s.prefix = 0, false, 0
		s.inter = s.inter[:0]
		return
	case b == ']' || b == 'P' || b == 'X' || b == '^' || b == '_':
		s.state = stString
		s.strEsc, s.strLen = false, 0
		return
	case b >= 0x20 && b <= 0x2f:
		s.inter = append(s.inter, b)
		s.state = stEscInter
		return
	case b == 0x1b:
		return
	case b < 0x20:
		s.control(b)
		return
	}
	s.state = stGround
	s.escDispatch(b)
}

func (s *Screen) escDispatch(final byte) {
	if len(s.inter) > 0 {
		if s.inter[0] == '(' { // G0 character set
			s.lineDrawing = final == '0'
		}
		return
	}
	switch final {
	case '7': // DECSC
		s.saveCursor()
	case '8': // DECRC
		s.restoreCursor()
	case 'D': // IND
		s.lineFeed()
	case 'E': // NEL
		s.x = 0
		s.lineFeed()
	case 'M': // RI
		s.reverseIndex()
	case 'c': // RIS
		cols, rows := s.cols, s.rows
		*s = *New(cols, rows)
	}
}

func (s *Screen) csiByte(b byte) {
	switch {
	case b >= '0' && b <= '9':
		if s.param < 100000 {
			s.param = s.param*10 + int(b-'0')
		}
		s.hasNum = true
	case b == ';':
		s.pushParam()
	case b == ':': // a sub-parameter (SGR colors): only SGR has them, and it is ignored
	case b >= '<' && b <= '?':
		if len(s.params) == 0 && !s.hasNum && len(s.inter) == 0 {
			s.prefix = b
		}
	case b >= 0x20 && b <= 0x2f:
		s.inter = append(s.inter, b)
	case b >= 0x40 && b <= 0x7e:
		s.pushParam()
		s.state = stGround
		s.csiDispatch(b)
	case b == 0x1b:
		s.startEscape()
	case b < 0x20:
		s.control(b)
	}
}

func (s *Screen) pushParam() {
	if s.hasNum {
		s.params = append(s.params, s.param)
	} else {
		s.params = append(s.params, -1) // omitted: each sequence has its own default
	}
	s.param, s.hasNum = 0, false
}

// arg is parameter i, or def when it is missing, omitted or 0 (for counts, 0 means 1).
func (s *Screen) arg(i, def int) int {
	if i >= len(s.params) || s.params[i] <= 0 {
		return def
	}
	return s.params[i]
}

// raw is parameter i, or def when it is missing or omitted (0 stays 0).
func (s *Screen) raw(i, def int) int {
	if i >= len(s.params) || s.params[i] < 0 {
		return def
	}
	return s.params[i]
}

func (s *Screen) csiDispatch(final byte) {
	if len(s.inter) > 0 {
		return // DECSCUSR (" q") and the like: no text
	}
	if s.prefix == '?' {
		if final == 'h' || final == 'l' {
			for i := range s.params {
				s.privateMode(s.raw(i, 0), final == 'h')
			}
		}
		return
	}
	if s.prefix != 0 {
		return // queries and xterm extensions
	}
	switch final {
	case '@': // ICH
		s.insertChars(s.arg(0, 1))
	case 'A': // CUU
		s.moveUp(s.arg(0, 1))
	case 'B', 'e': // CUD, VPR
		s.moveDown(s.arg(0, 1))
	case 'C', 'a': // CUF, HPR
		s.setX(s.x + s.arg(0, 1))
	case 'D': // CUB
		s.setX(s.x - s.arg(0, 1))
	case 'E': // CNL
		s.moveDown(s.arg(0, 1))
		s.x = 0
	case 'F': // CPL
		s.moveUp(s.arg(0, 1))
		s.x = 0
	case 'G', '`': // CHA, HPA
		s.setX(s.arg(0, 1) - 1)
	case 'H', 'f': // CUP, HVP
		s.y = clamp(s.arg(0, 1)-1, 0, s.rows-1)
		s.setX(s.arg(1, 1) - 1)
	case 'I': // CHT
		s.tab(s.arg(0, 1))
	case 'J': // ED
		s.eraseDisplay(s.raw(0, 0))
	case 'K': // EL
		s.eraseLine(s.raw(0, 0))
	case 'L': // IL
		s.insertLines(s.arg(0, 1))
	case 'M': // DL
		s.deleteLines(s.arg(0, 1))
	case 'P': // DCH
		s.deleteChars(s.arg(0, 1))
	case 'S': // SU
		s.scrollUp(s.buf.top, s.buf.bottom, s.arg(0, 1))
	case 'T': // SD; with more parameters it is xterm's mouse highlight tracking
		if len(s.params) <= 1 {
			s.scrollDown(s.buf.top, s.buf.bottom, s.arg(0, 1))
		}
	case 'X': // ECH
		n := s.arg(0, 1)
		s.clearCells(s.y, s.x, s.x+n)
		s.wrapPending = false
	case 'Z': // CBT; nothing while a wrap is pending, as in xterm.js
		if s.wrapPending {
			break
		}
		for n := s.arg(0, 1); n > 0 && s.x > 0; n-- {
			s.x = (s.x - 1) / 8 * 8
		}
		s.wrapPending = false
	case 'b': // REP; xterm.js repeats no wide character
		if r := s.repChar; r != 0 && runeWidth(r) == 1 {
			for n := s.arg(0, 1); n > 0; n-- {
				s.print(r)
			}
			s.last = 0 // a REP right after this one repeats nothing
		}
	case 'd': // VPA
		s.y = clamp(s.arg(0, 1)-1, 0, s.rows-1)
		s.wrapPending = false
	case 'r': // DECSTBM
		top, bottom := s.arg(0, 1)-1, s.arg(1, s.rows)-1
		if bottom > s.rows-1 {
			bottom = s.rows - 1
		}
		if top < bottom {
			s.buf.top, s.buf.bottom = top, bottom
			s.x, s.y = 0, 0
			s.wrapPending = false
		}
	case 's': // SCOSC (with parameters it is DECSLRM, which is not supported)
		if len(s.params) <= 1 && s.raw(0, -1) < 0 {
			s.saveCursor()
		}
	case 'u': // SCORC
		s.restoreCursor()
	}
}

func (s *Screen) privateMode(mode int, on bool) {
	switch mode {
	case 7: // DECAWM; a pending wrap stays pending, as in xterm.js
		s.autowrap = on
	case 47, 1047, 1049: // alternate screen; 1049 also saves and restores the cursor
		if on {
			if mode == 1049 {
				s.saveCursor()
			}
			s.useAlt(true)
		} else {
			s.useAlt(false)
			if mode == 1049 {
				s.restoreCursor()
			}
		}
	}
}

// useAlt switches to the alternate buffer or back, as xterm.js does: the cursor stays where it is,
// and the alternate buffer starts blank each time, with its whole screen as scroll region.
func (s *Screen) useAlt(on bool) {
	if on == (s.buf == s.alt) {
		return
	}
	if on {
		clearGrid(s.alt.grid)
		s.alt.top, s.alt.bottom = 0, s.rows-1
		s.buf = s.alt
		return
	}
	s.buf = s.main
}

func clearGrid(g [][]cell) {
	for _, row := range g {
		clearRow(row)
	}
}

// saveCursor and restoreCursor use the current buffer's slot (DECSC, DECRC, SCOSC, SCORC).
func (s *Screen) saveCursor() {
	s.buf.saved = cursor{s.x, s.y}
}

func (s *Screen) restoreCursor() {
	s.x, s.y = s.buf.saved.x, s.buf.saved.y
	s.wrapPending = false
}

func (s *Screen) setX(x int) {
	s.x = clamp(x, 0, s.cols-1)
	s.wrapPending = false
}

// moveUp stops at the top margin when it starts at or below it, and moveDown at the bottom margin
// when it starts at or above it, as in xterm.
func (s *Screen) moveUp(n int) {
	limit := 0
	if s.y >= s.buf.top {
		limit = s.buf.top
	}
	s.y = clamp(s.y-n, limit, s.rows-1)
	s.wrapPending = false
}

func (s *Screen) moveDown(n int) {
	limit := s.rows - 1
	if s.y <= s.buf.bottom {
		limit = s.buf.bottom
	}
	s.y = clamp(s.y+n, 0, limit)
	s.wrapPending = false
}

func (s *Screen) tab(n int) {
	if s.wrapPending {
		return // the cursor is already past the last tab stop
	}
	for ; n > 0; n-- {
		next := (s.x/8 + 1) * 8
		if next > s.cols-1 {
			next = s.cols - 1
		}
		s.x = next
	}
}

func (s *Screen) lineFeed() {
	switch {
	case s.y == s.buf.bottom:
		s.scrollUp(s.buf.top, s.buf.bottom, 1)
	case s.y < s.rows-1:
		s.y++
	}
	s.wrapPending = false
}

func (s *Screen) reverseIndex() {
	switch {
	case s.y == s.buf.top:
		s.scrollDown(s.buf.top, s.buf.bottom, 1)
	case s.y > 0:
		s.y--
	}
	s.wrapPending = false
}

// scrollUp moves rows top+n..bottom up by n and blanks the n rows freed at the bottom.
func (s *Screen) scrollUp(top, bottom, n int) {
	if n > bottom-top+1 {
		n = bottom - top + 1
	}
	g := s.buf.grid
	for y := top; y <= bottom; y++ {
		if y+n <= bottom {
			g[y], g[y+n] = g[y+n], g[y]
		}
	}
	for y := bottom - n + 1; y <= bottom; y++ {
		clearRow(g[y])
	}
}

// scrollDown moves rows top..bottom-n down by n and blanks the n rows freed at the top.
func (s *Screen) scrollDown(top, bottom, n int) {
	if n > bottom-top+1 {
		n = bottom - top + 1
	}
	g := s.buf.grid
	for y := bottom; y >= top; y-- {
		if y-n >= top {
			g[y], g[y-n] = g[y-n], g[y]
		}
	}
	for y := top; y < top+n; y++ {
		clearRow(g[y])
	}
}

func clearRow(row []cell) {
	for i := range row {
		row[i] = cell{}
	}
}

func (s *Screen) insertLines(n int) {
	if s.y < s.buf.top || s.y > s.buf.bottom {
		return
	}
	s.scrollDown(s.y, s.buf.bottom, n)
	s.x = 0
	s.wrapPending = false
}

func (s *Screen) deleteLines(n int) {
	if s.y < s.buf.top || s.y > s.buf.bottom {
		return
	}
	s.scrollUp(s.y, s.buf.bottom, n)
	s.x = 0
	s.wrapPending = false
}

func (s *Screen) insertChars(n int) {
	row := s.buf.grid[s.y]
	s.fixWideAt(s.y, s.x)
	if n > s.cols-s.x {
		n = s.cols - s.x
	}
	copy(row[s.x+n:], row[s.x:s.cols-n])
	for i := s.x; i < s.x+n; i++ {
		row[i] = cell{}
	}
	if last := row[s.cols-1]; last.r != 0 && runeWidth(last.r) == 2 {
		row[s.cols-1] = cell{} // pushed half off the edge
	}
	s.wrapPending = false
}

func (s *Screen) deleteChars(n int) {
	row := s.buf.grid[s.y]
	s.fixWideAt(s.y, s.x)
	if n > s.cols-s.x {
		n = s.cols - s.x
	}
	copy(row[s.x:], row[s.x+n:])
	for i := s.cols - n; i < s.cols; i++ {
		row[i] = cell{}
	}
	if row[s.x].cont {
		row[s.x] = cell{}
	}
	s.wrapPending = false
}

// eraseDisplay and eraseLine keep a pending wrap, and count the cursor one past the last column
// meanwhile, as xterm.js does: an erase to the right right after a full row keeps its last character.
// ConPTY clears the rest of a row this way after writing it.
func (s *Screen) eraseDisplay(mode int) {
	x := s.eraseX()
	switch mode {
	case 0:
		s.clearCells(s.y, x, s.cols)
		for y := s.y + 1; y < s.rows; y++ {
			clearRow(s.buf.grid[y])
		}
	case 1:
		for y := 0; y < s.y; y++ {
			clearRow(s.buf.grid[y])
		}
		s.clearCells(s.y, 0, x+1)
	case 2, 3:
		for y := range s.buf.grid {
			clearRow(s.buf.grid[y])
		}
	}
}

func (s *Screen) eraseLine(mode int) {
	x := s.eraseX()
	switch mode {
	case 0:
		s.clearCells(s.y, x, s.cols)
	case 1:
		s.clearCells(s.y, 0, x+1)
	case 2:
		clearRow(s.buf.grid[s.y])
	}
}

func (s *Screen) eraseX() int {
	if s.wrapPending {
		return s.cols
	}
	return s.x
}

// clearCells blanks columns from..to-1 of row y, with the halves of wide characters it cuts.
func (s *Screen) clearCells(y, from, to int) {
	from, to = clamp(from, 0, s.cols), clamp(to, 0, s.cols)
	if from >= to {
		return
	}
	s.fixWideAt(y, from)
	s.fixWideAt(y, to)
	row := s.buf.grid[y]
	for i := from; i < to; i++ {
		row[i] = cell{}
	}
}

// breakWide removes the wide character that column c is part of, if any.
func breakWide(row []cell, c int) {
	if row[c].cont && c > 0 {
		row[c-1] = cell{}
		row[c] = cell{}
	}
	if c+1 < len(row) && row[c+1].cont {
		row[c] = cell{}
		row[c+1] = cell{}
	}
}

// fixWideAt splits a wide character that a change starting at column x would cut: when x is its
// right half, the left half goes too.
func (s *Screen) fixWideAt(y, x int) {
	if x <= 0 || x >= s.cols {
		return
	}
	row := s.buf.grid[y]
	if row[x].cont {
		row[x-1] = cell{}
		row[x] = cell{}
	}
}

func (s *Screen) print(r rune) {
	if s.lineDrawing && r >= 0x5f && r <= 0x7e {
		r = decGraphics[r-0x5f]
	}
	w := runeWidth(r)
	if w == 0 {
		return // combining marks and other zero-width characters: dropped
	}
	if s.wrapPending {
		if s.autowrap {
			s.x = 0
			s.lineFeed()
		}
		s.wrapPending = false
	}
	if w == 2 && s.x == s.cols-1 {
		if !s.autowrap || s.cols < 2 {
			return
		}
		s.buf.grid[s.y][s.x] = cell{}
		s.x = 0
		s.lineFeed()
	}
	row := s.buf.grid[s.y]
	// Overwriting either half of a wide character removes the whole of it.
	breakWide(row, s.x)
	breakWide(row, s.x+w-1)
	row[s.x] = cell{r: r}
	if w == 2 {
		row[s.x+1] = cell{cont: true}
	}
	s.last = r
	s.x += w
	if s.x >= s.cols {
		s.x = s.cols - 1
		s.wrapPending = true
	}
}

// decGraphics maps 0x5f..0x7e of the DEC special graphics set (ESC ( 0) to Unicode.
var decGraphics = [...]rune{
	' ', '◆', '▒', '␉', '␌', '␍', '␊', '°', '±', '␤', '␋', '┘', '┐', '┌', '└', '┼',
	'⎺', '⎻', '─', '⎼', '⎽', '├', '┤', '┴', '┬', '│', '≤', '≥', 'π', '≠', '£', '·',
}
