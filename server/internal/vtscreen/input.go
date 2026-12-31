package vtscreen

import "unicode/utf16"

// The handlers below are xterm.js's InputHandler and BufferLine, one for one and in the same
// order of steps, since the order is what decides the edge cases: what a pending wrap does to each
// operation, where a cut wide character goes, which line a wrap flag lands on.

// execute runs a C0 or C1 control. BEL and the rest have nothing to show.
func (s *Screen) execute(c rune) {
	switch c {
	case 0x08: // BS
		s.backspace()
	case 0x09: // HT
		s.tab()
	case 0x0a, 0x0b, 0x0c: // LF, VT, FF
		s.lineFeed()
	case 0x0d: // CR
		s.x = 0
	case 0x0e: // SO
		s.setgLevel(1)
	case 0x0f: // SI
		s.setgLevel(0)
	case 0x84: // IND
		s.index()
	case 0x85: // NEL
		s.nextLine()
	case 0x88: // HTS
		s.tabSet()
	}
}

// escDispatch runs an ESC sequence: id is its intermediate bytes and its final byte.
func (s *Screen) escDispatch(id uint32) {
	inter, final := rune(id>>8), rune(id&0xff)
	switch inter {
	case 0:
		switch final {
		case '7': // DECSC
			s.saveCursor()
		case '8': // DECRC
			s.restoreCursor()
		case 'D': // IND
			s.index()
		case 'E': // NEL
			s.nextLine()
		case 'H': // HTS
			s.tabSet()
		case 'M': // RI
			s.reverseIndex()
		case 'c': // RIS
			s.reset()
		case 'n': // LS2
			s.setgLevel(2)
		case 'o', '|': // LS3, LS3R
			s.setgLevel(3)
		case '}': // LS2R
			s.setgLevel(2)
		case '~': // LS1R
			s.setgLevel(1)
		}
	case '%':
		if final == '@' || final == 'G' {
			s.selectDefaultCharset()
		}
	case '#':
		if final == '8' { // DECALN
			s.screenAlignmentPattern()
		}
	case '(', ')', '*', '+', '-', '.', '/':
		if _, ok := charsets[final]; ok {
			s.selectCharset(inter, final)
		}
	}
}

// csiDispatch runs a CSI sequence: id is its private prefix, its intermediate bytes and its final
// byte. Queries, colors and the like have nothing to show, but for the protection SGR 0 clears.
func (s *Screen) csiDispatch(id uint32) {
	p := &s.params
	final := rune(id & 0xff)
	switch id >> 8 {
	case 0:
		switch final {
		case '@': // ICH
			s.insertChars(p.count(0))
		case 'A': // CUU
			s.cursorUp(p.count(0))
		case 'B': // CUD
			s.cursorDown(p.count(0))
		case 'C', 'a': // CUF, HPR
			s.moveCursor(p.count(0), 0)
		case 'D': // CUB
			s.moveCursor(-p.count(0), 0)
		case 'E': // CNL
			s.cursorDown(p.count(0))
			s.x = 0
		case 'F': // CPL
			s.cursorUp(p.count(0))
			s.x = 0
		case 'G', '`': // CHA, HPA
			s.setCursor(p.count(0)-1, s.y)
		case 'H': // CUP; the windowsMode heuristic goes first
			s.windowsWrap()
			s.cursorPosition()
		case 'f': // HVP
			s.cursorPosition()
		case 'I': // CHT
			s.forwardTabs(p.count(0))
		case 'J': // ED
			s.eraseInDisplay(p.get(0), false)
		case 'K': // EL
			s.eraseInLine(p.get(0), false)
		case 'L': // IL
			s.insertLines(p.count(0))
		case 'M': // DL
			s.deleteLines(p.count(0))
		case 'P': // DCH
			s.deleteChars(p.count(0))
		case 'S': // SU
			s.buf.shiftUp(s.buf.top, s.buf.bottom, p.count(0))
		case 'T': // SD
			s.buf.shiftDown(s.buf.top, s.buf.bottom, p.count(0))
		case 'X': // ECH
			s.eraseChars(p.count(0))
		case 'Z': // CBT
			s.backwardTabs(p.count(0))
		case 'b': // REP
			s.repeatPreceding(p.count(0))
		case 'd': // VPA
			s.setCursor(s.x, p.count(0)-1)
		case 'e': // VPR
			s.moveCursor(0, p.count(0))
		case 'g': // TBC
			s.tabClear(p.get(0))
		case 'h': // SM
			s.setModes(true)
		case 'l': // RM
			s.setModes(false)
		case 'm': // SGR
			s.charAttributes()
		case 'r': // DECSTBM
			s.setScrollRegion()
		case 's': // SCOSC
			s.saveCursor()
		case 'u': // SCORC
			s.restoreCursor()
		}
	case '?':
		switch final {
		case 'J': // DECSED
			s.eraseInDisplay(p.get(0), true)
		case 'K': // DECSEL
			s.eraseInLine(p.get(0), true)
		case 'h': // DECSET
			s.setPrivateModes(true)
		case 'l': // DECRST
			s.setPrivateModes(false)
		}
	case ' ':
		switch final {
		case '@': // SL
			s.scrollColumns(0, p.count(0), false)
		case 'A': // SR
			s.scrollColumns(0, p.count(0), true)
		}
	case '\'':
		switch final {
		case '}': // DECIC
			s.scrollColumns(s.x, p.count(0), true)
		case '~': // DECDC
			s.scrollColumns(s.x, p.count(0), false)
		}
	case '!':
		if final == 'p' { // DECSTR
			s.softReset()
		}
	case '"':
		if final == 'q' { // DECSCA
			switch p.get(0) {
			case 1:
				s.prot = true
			case 0, 2:
				s.prot = false
			}
		}
	}
}

// print writes a run of characters at the cursor: InputHandler.print. Each code is a character,
// or for REP the raw content of the cell it repeats (see preceding).
func (s *Screen) print(run []rune) {
	b, cols := s.buf, s.cols
	l := b.lines[s.y]
	blank := cell{width: 1, prot: s.prot}
	// Writing over the right half of a wide character blanks its left half.
	if s.x > 0 && l.at(s.x-1).width == 2 {
		l.set(s.x-1, blank)
	}
	for _, v := range run {
		w := codeWidth(v)
		ch := v & 0x1fffff
		if v < 0x7f && s.charset != nil {
			if m := s.charset[v]; m != 0 {
				ch = m
			}
		}
		if w == 0 && s.x > 0 {
			// A combining mark joins the character before it.
			if l.at(s.x-1).width != 0 {
				l.addCombining(s.x-1, ch)
			} else {
				l.addCombining(s.x-2, ch)
			}
			continue
		}
		if s.x+w-1 >= cols {
			if s.wraparound {
				for ; s.x < cols; s.x++ {
					l.cells[s.x] = blank
				}
				s.x = 0
				s.y++
				if s.y == b.bottom+1 {
					s.y--
					s.scroll(true)
				} else {
					if s.y >= s.rows {
						s.y = s.rows - 1
					}
					b.lines[s.y].wrapped = true
				}
				l = b.lines[s.y]
			} else {
				s.x = cols - 1
				if w == 2 {
					continue // a wide character that does not fit is dropped
				}
			}
		}
		if s.insert {
			l.insertCells(s.x, w, s.prot)
			if l.cells[cols-1].width == 2 {
				l.cells[cols-1] = blank
			}
		}
		l.set(s.x, cell{code: ch, width: uint8(w), prot: s.prot})
		s.x++
		if w == 2 {
			l.set(s.x, cell{prot: s.prot})
			s.x++
		}
	}
	// What REP repeats: the cell before the cursor, unless it is wide or out of the BMP. xterm.js
	// keeps that cell's raw content, so a repeat is not mapped through the charset again.
	switch c := l.at(s.x - 1); {
	case c.width == 2 || c.comb == nil && c.code > 0xffff:
		s.preceding = 0
	case c.comb != nil:
		s.preceding = firstCodeUnit(*c.comb)
	default:
		s.preceding = c.code | rune(c.width)<<22
	}
	// A right half left without its character is blanked.
	if s.x < cols {
		if c := l.at(s.x); c.width == 0 && !c.hasContent() {
			l.set(s.x, blank)
		}
	}
}

// codeWidth is the width print gives a code: xterm.js's wcwidth, which counts the raw cell content
// REP repeats (a code past Unicode) as one column.
func codeWidth(v rune) int {
	if v > 0x10ffff {
		return 1
	}
	return runeWidth(v)
}

// firstCodeUnit is the first UTF-16 code unit of s, as JavaScript's charCodeAt(0).
func firstCodeUnit(s string) rune {
	for _, r := range s {
		if r > 0xffff {
			hi, _ := utf16.EncodeRune(r)
			return hi
		}
		return r
	}
	return 0
}

// repeatPreceding is REP. Past the point where every cell it can reach holds the character, the
// screen comes back to the same state every cols characters, so a huge count costs no more than
// that; a combining mark stops at the cap on combining marks.
func (s *Screen) repeatPreceding(n int) {
	v := s.preceding
	if v == 0 {
		return
	}
	if codeWidth(v) == 0 {
		n = min(n, maxCombining)
	} else if limit := (2*s.rows + 3) * s.cols; n > limit {
		n = limit + (n-limit)%s.cols
	}
	run := make([]rune, n)
	for i := range run {
		run[i] = v
	}
	s.print(run)
}

func (l *line) addCombining(i int, r rune) {
	if i < 0 || i >= len(l.cells) {
		return
	}
	c := &l.cells[i]
	switch {
	case c.comb != nil:
		if len(*c.comb) < maxCombining {
			comb := *c.comb + string(r)
			c.comb = &comb
		}
	case c.code != 0:
		comb := string(c.code) + string(r)
		c.code, c.comb = 0, &comb
	default:
		// On an empty cell the mark becomes a character of its own, one column wide.
		*c = cell{code: r, width: 1, prot: c.prot}
	}
}

// insertCells inserts n blank cells at pos, pushing the rest of the line right: BufferLine.insertCells.
// The blanks are protected when prot is.
func (l *line) insertCells(pos, n int, prot bool) {
	length := len(l.cells)
	pos %= length
	blank := cell{width: 1, prot: prot}
	if pos > 0 && l.cells[pos-1].width == 2 {
		l.cells[pos-1] = blank
	}
	if n < length-pos {
		copy(l.cells[pos+n:], l.cells[pos:length-n])
		for i := pos; i < pos+n; i++ {
			l.cells[i] = blank
		}
	} else {
		for i := pos; i < length; i++ {
			l.cells[i] = blank
		}
	}
	if l.cells[length-1].width == 2 {
		l.cells[length-1] = blank
	}
}

// deleteCells deletes n cells at pos, pulling the rest of the line left: BufferLine.deleteCells.
func (l *line) deleteCells(pos, n int, prot bool) {
	length := len(l.cells)
	pos %= length
	blank := cell{width: 1, prot: prot}
	if n < length-pos {
		copy(l.cells[pos:], l.cells[pos+n:])
		for i := length - n; i < length; i++ {
			l.cells[i] = blank
		}
	} else {
		for i := pos; i < length; i++ {
			l.cells[i] = blank
		}
	}
	if pos > 0 && l.cells[pos-1].width == 2 {
		l.cells[pos-1] = blank
	}
	if c := l.cells[pos]; c.width == 0 && !c.hasContent() {
		l.cells[pos] = blank
	}
}

// replaceCells blanks columns start..end-1, and the halves of wide characters the range cuts; a
// selective erase (respectProtect) keeps protected cells. BufferLine.replaceCells.
func (l *line) replaceCells(start, end int, respectProtect bool) {
	length := len(l.cells)
	keep := func(i int) bool { return respectProtect && l.cells[i].prot }
	if start > 0 && start-1 < length && l.cells[start-1].width == 2 && !keep(start-1) {
		l.cells[start-1] = nullCell
	}
	if end > 0 && end < length && l.cells[end-1].width == 2 && !keep(end) {
		l.cells[end] = nullCell
	}
	for i := max(start, 0); i < end && i < length; i++ {
		if !keep(i) {
			l.cells[i] = nullCell
		}
	}
}

// fill sets every cell of the line to c; a selective erase keeps protected cells.
func (l *line) fill(c cell, respectProtect bool) {
	for i := range l.cells {
		if !respectProtect || !l.cells[i].prot {
			l.cells[i] = c
		}
	}
}

// restrict keeps the cursor on screen, or in the scroll region in origin mode, with x up to maxX:
// _restrictCursor.
func (s *Screen) restrict(maxX int) {
	s.x = min(maxX, max(0, s.x))
	if s.origin {
		s.y = min(s.buf.bottom, max(s.buf.top, s.y))
	} else {
		s.y = min(s.rows-1, max(0, s.y))
	}
}

// setCursor moves the cursor to x, y; in origin mode y counts from the top of the scroll region.
func (s *Screen) setCursor(x, y int) {
	if s.origin {
		y += s.buf.top
	}
	s.x, s.y = x, y
	s.restrict(s.cols - 1)
}

// moveCursor moves the cursor by dx, dy. In origin mode xterm.js adds the top of the scroll region
// to the row again: so does this.
func (s *Screen) moveCursor(dx, dy int) {
	s.restrict(s.cols - 1)
	s.setCursor(s.x+dx, s.y+dy)
}

// cursorUp stops at the top margin when it starts at or below it; cursorDown at the bottom margin.
func (s *Screen) cursorUp(n int) {
	if d := s.y - s.buf.top; d >= 0 {
		s.moveCursor(0, -min(d, n))
	} else {
		s.moveCursor(0, -n)
	}
}

func (s *Screen) cursorDown(n int) {
	if d := s.buf.bottom - s.y; d >= 0 {
		s.moveCursor(0, min(d, n))
	} else {
		s.moveCursor(0, n)
	}
}

func (s *Screen) cursorPosition() {
	x := 0
	if s.params.n >= 2 {
		x = s.params.count(1) - 1
	}
	s.setCursor(x, s.params.count(0)-1)
}

// windowsWrap is xterm.js's windowsMode heuristic, which the Cockpit turns on: at each line feed
// and CUP, the cursor's line counts as the continuation of the one above when that one ends in a
// character. Reverse wraparound reads it.
func (s *Screen) windowsWrap() {
	b := s.buf
	var above rune
	switch {
	case s.y > 0:
		above = b.lines[s.y-1].lastCode()
	case b.ybase > 0:
		above = b.aboveCode
	default:
		return
	}
	b.lines[s.y].wrapped = above != 0 && above != ' '
}

func (s *Screen) lineFeed() {
	if s.convertEol {
		s.x = 0
	}
	s.y++
	switch {
	case s.y == s.buf.bottom+1:
		s.y--
		s.scroll(false)
	case s.y >= s.rows:
		s.y = s.rows - 1
	default:
		s.buf.lines[s.y].wrapped = false
	}
	if s.x >= s.cols {
		s.x--
	}
	s.windowsWrap()
}

// scroll moves the scroll region up a line, as at a line feed on its last line. When the region
// starts at the top of the normal buffer, its first line goes to the scrollback.
func (s *Screen) scroll(wrapped bool) {
	b := s.buf
	if b.top == 0 && b.scrollback > 0 {
		b.aboveCode = b.lines[0].lastCode()
		b.ybase = min(b.ybase+1, b.scrollback)
	}
	b.shiftUp(b.top, b.bottom, 1)
	b.lines[b.bottom].wrapped = wrapped
}

func (s *Screen) index() {
	s.restrict(s.cols - 1)
	s.y++
	if s.y == s.buf.bottom+1 {
		s.y--
		s.scroll(false)
	} else if s.y >= s.rows {
		s.y = s.rows - 1
	}
	s.restrict(s.cols - 1)
}

func (s *Screen) nextLine() {
	s.x = 0
	s.index()
}

func (s *Screen) reverseIndex() {
	s.restrict(s.cols - 1)
	if s.y == s.buf.top {
		s.buf.shiftDown(s.buf.top, s.buf.bottom, 1)
		return
	}
	s.y--
	s.restrict(s.cols - 1)
}

func (s *Screen) backspace() {
	if !s.reverseWrap {
		s.restrict(s.cols - 1)
		if s.x > 0 {
			s.x--
		}
		return
	}
	s.restrict(s.cols)
	b := s.buf
	if s.x > 0 {
		s.x--
	} else if s.y > b.top && s.y <= b.bottom && b.lines[s.y].wrapped {
		// Back to the end of the line this one continues.
		b.lines[s.y].wrapped = false
		s.y--
		s.x = s.cols - 1
		if c := b.lines[s.y].at(s.x); c.width != 0 && !c.hasContent() {
			s.x--
		}
	}
	s.restrict(s.cols - 1)
}

func (s *Screen) tab() {
	if s.x >= s.cols {
		return
	}
	s.x = s.buf.nextStop(s.x, s.cols)
}

// forwardTabs and backwardTabs stop early once the cursor stops moving: the result is the same.
func (s *Screen) forwardTabs(n int) {
	if s.x >= s.cols {
		return
	}
	for ; n > 0; n-- {
		x := s.buf.nextStop(s.x, s.cols)
		if x == s.x {
			break
		}
		s.x = x
	}
}

func (s *Screen) backwardTabs(n int) {
	if s.x >= s.cols {
		return
	}
	for ; n > 0; n-- {
		x := s.buf.prevStop(s.x, s.cols)
		if x == s.x {
			break
		}
		s.x = x
	}
}

func (s *Screen) tabSet() { s.buf.tabs[s.x] = true }

func (s *Screen) tabClear(mode int) {
	switch mode {
	case 0:
		s.buf.tabs[s.x] = false
	case 3:
		s.buf.tabs = [MaxCols + 1]bool{}
	}
}

func (s *Screen) eraseInDisplay(mode int, respectProtect bool) {
	s.restrict(s.cols)
	b := s.buf
	switch mode {
	case 0:
		s.eraseInBufferLine(s.y, s.x, s.cols, s.x == 0, respectProtect)
		for y := s.y + 1; y < s.rows; y++ {
			b.lines[y].fill(nullCell, respectProtect)
			b.lines[y].wrapped = false
		}
	case 1:
		s.eraseInBufferLine(s.y, 0, s.x+1, true, respectProtect)
		if s.x+1 >= s.cols {
			// The next line no longer continues this one. xterm.js counts it from the top of the
			// scrollback, not of the screen; the alternate buffer, which has none, wraps to its top.
			row := s.y + 1 - b.ybase
			if b.scrollback == 0 {
				row = (s.y + 1) % s.rows
			}
			if row >= 0 && row < s.rows {
				b.lines[row].wrapped = false
			}
		}
		for y := s.y - 1; y >= 0; y-- {
			b.lines[y].fill(nullCell, respectProtect)
			b.lines[y].wrapped = false
		}
	case 2:
		for _, l := range b.lines {
			l.fill(nullCell, respectProtect)
			l.wrapped = false
		}
	case 3: // the scrollback only
		b.ybase = 0
	}
}

func (s *Screen) eraseInLine(mode int, respectProtect bool) {
	s.restrict(s.cols)
	switch mode {
	case 0:
		s.eraseInBufferLine(s.y, s.x, s.cols, s.x == 0, respectProtect)
	case 1:
		s.eraseInBufferLine(s.y, 0, s.x+1, false, respectProtect)
	case 2:
		s.eraseInBufferLine(s.y, 0, s.cols, true, respectProtect)
	}
}

func (s *Screen) eraseInBufferLine(y, from, to int, clearWrap, respectProtect bool) {
	l := s.buf.lines[y]
	l.replaceCells(from, to, respectProtect)
	if clearWrap {
		l.wrapped = false
	}
}

func (s *Screen) eraseChars(n int) {
	s.restrict(s.cols - 1)
	s.buf.lines[s.y].replaceCells(s.x, s.x+n, false)
}

func (s *Screen) insertChars(n int) {
	s.restrict(s.cols - 1)
	s.buf.lines[s.y].insertCells(s.x, n, false)
}

func (s *Screen) deleteChars(n int) {
	s.restrict(s.cols - 1)
	s.buf.lines[s.y].deleteCells(s.x, n, false)
}

func (s *Screen) insertLines(n int) {
	s.restrict(s.cols - 1)
	b := s.buf
	if s.y > b.bottom || s.y < b.top {
		return
	}
	b.shiftDown(s.y, b.bottom, n)
	s.x = 0
}

func (s *Screen) deleteLines(n int) {
	s.restrict(s.cols - 1)
	b := s.buf
	if s.y > b.bottom || s.y < b.top {
		return
	}
	b.shiftUp(s.y, b.bottom, n)
	s.x = 0
}

// scrollColumns inserts (SR, DECIC) or deletes (SL, DECDC) n columns at x on every line of the
// scroll region, while the cursor is in it. xterm.js does not keep the cursor's column on screen
// first: past the last column it wraps to the first.
func (s *Screen) scrollColumns(x, n int, insert bool) {
	b := s.buf
	if s.y > b.bottom || s.y < b.top {
		return
	}
	for y := b.top; y <= b.bottom; y++ {
		if insert {
			b.lines[y].insertCells(x, n, false)
		} else {
			b.lines[y].deleteCells(x, n, false)
		}
		b.lines[y].wrapped = false
	}
}

func (s *Screen) setScrollRegion() {
	top, bottom := s.params.count(0), s.params.get(1)
	if s.params.n < 2 || bottom > s.rows || bottom == 0 {
		bottom = s.rows
	}
	if bottom > top {
		s.buf.top, s.buf.bottom = top-1, bottom-1
		s.setCursor(0, 0)
	}
}

func (s *Screen) saveCursor() {
	s.buf.saved = savedCursor{x: s.x, y: s.buf.ybase + s.y, prot: s.prot, charset: s.charset}
}

// restoreCursor brings back the saved cursor and charset. The row moves up with the lines that
// scrolled off since, as in xterm.js.
func (s *Screen) restoreCursor() {
	saved := s.buf.saved
	s.x, s.y = saved.x, max(saved.y-s.buf.ybase, 0)
	s.prot = saved.prot
	s.charset = saved.charset
	s.restrict(s.cols - 1)
}

func (s *Screen) setModes(on bool) {
	for i := 0; i < s.params.n; i++ {
		switch s.params.vals[i] {
		case 4: // IRM
			s.insert = on
		case 20: // LNM
			s.convertEol = on
		}
	}
}

func (s *Screen) setPrivateModes(on bool) {
	for i := 0; i < s.params.n; i++ {
		switch mode := s.params.vals[i]; mode {
		case 2: // DECANM: xterm.js resets the four charsets
			if on {
				for g := range s.gsets {
					s.setgCharset(g, nil)
				}
			}
		case 6: // DECOM
			s.origin = on
			s.setCursor(0, 0)
		case 7: // DECAWM; a pending wrap stays pending
			s.wraparound = on
		case 45: // reverse wraparound
			s.reverseWrap = on
		case 1048:
			if on {
				s.saveCursor()
			} else {
				s.restoreCursor()
			}
		case 47, 1047, 1049: // the alternate buffer; 1049 saves and restores the cursor too
			if on {
				if mode == 1049 {
					s.saveCursor()
				}
				s.buf = s.alt
			} else {
				if s.buf == s.alt {
					s.alt.clear(s.cols, s.rows)
					s.buf = s.main
				}
				if mode == 1049 {
					s.restoreCursor()
				}
			}
		}
	}
}

// softReset is DECSTR. The cursor, the tab stops and the screen stay.
func (s *Screen) softReset() {
	s.buf.top, s.buf.bottom = 0, s.rows-1
	s.prot = false
	s.insert, s.origin, s.reverseWrap = false, false, false
	s.wraparound = true
	s.resetCharsets()
	s.buf.saved = savedCursor{y: s.buf.ybase}
}

// screenAlignmentPattern is DECALN: the screen fills with E, from the top of the scroll region in
// origin mode. Past the last row, xterm.js wraps to the top of the alternate buffer, which keeps
// no scrollback, and stops in the normal one.
func (s *Screen) screenAlignmentPattern() {
	s.setCursor(0, 0)
	e := cell{code: 'E', width: 1, prot: s.prot}
	for t := 0; t < s.rows; t++ {
		y := s.y + t
		if y >= s.rows {
			if s.buf.scrollback > 0 {
				break
			}
			y -= s.rows
		}
		s.buf.lines[y].fill(e, false)
		s.buf.lines[y].wrapped = false
	}
	s.setCursor(0, 0)
}

// charAttributes is SGR, for what it does to protection: SGR 0 clears it, and the parameters of a
// color (38, 48, 58) are no SGR of their own.
func (s *Screen) charAttributes() {
	p := &s.params
	if p.n == 1 && p.vals[0] == 0 {
		s.prot = false
		return
	}
	for i := 0; i < p.n; i++ {
		switch p.vals[i] {
		case 0:
			s.prot = false
		case 38, 48, 58:
			i += s.colorParams(i)
		}
	}
}

// colorParams is how many parameters after i the color at i takes: the count of xterm.js's
// _extractColor.
func (s *Screen) colorParams(t int) int {
	p := &s.params
	a := [6]int{0, 0, -1, 0, 0, 0}
	r, n := 0, 0
	for {
		a[n+r] = p.vals[t+n]
		if len(p.subParams(t+n)) > 0 {
			break // a color in sub-parameters (38:2::r:g:b) is one parameter
		}
		if a[1] == 5 && n+r >= 2 || a[1] == 2 && n+r >= 5 {
			break
		}
		if a[1] != 0 {
			r = 1
		}
		n++
		if n+t >= p.n || n+r >= len(a) {
			break
		}
	}
	return n
}
