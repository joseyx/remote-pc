package vtscreen

// The parser is xterm.js's EscapeSequenceParser: the same transition table, built by the same
// calls, and the same actions, so every sequence ends where it ends in the Cockpit. A malformed
// sequence included: a non-ASCII character inside an escape sequence ends it and is dropped, a
// cancel (CAN, SUB) or an ESC ends any string, a BEL ends an OSC string but not a DCS one.

type action uint8

const (
	actIgnore action = iota
	actError
	actPrint
	actExecute
	actOSCStart
	actOSCPut
	actOSCEnd
	actCSIDispatch
	actParam
	actCollect
	actESCDispatch
	actClear
	actDCSHook
	actDCSPut
	actDCSUnhook
)

const (
	stGround = iota
	stEscape
	stEscapeIntermediate
	stCSIEntry
	stCSIParam
	stCSIIntermediate
	stCSIIgnore
	stSOSPMAPCString
	stOSCString
	stDCSEntry
	stDCSParam
	stDCSIgnore
	stDCSIntermediate
	stDCSPassthrough
)

// nonASCIIPrintable is the table's column for every code point from U+00A0 up.
const nonASCIIPrintable = 0xa0

// transitionTable holds, for each state and code (state<<8 | code), the action and the next state
// (action<<4 | state).
type transitionTable [4095]uint8

func (t *transitionTable) add(code, state int, act action, next int) {
	t[state<<8|code] = uint8(act)<<4 | uint8(next)
}

func (t *transitionTable) addMany(codes []int, state int, act action, next int) {
	for _, c := range codes {
		t.add(c, state, act, next)
	}
}

// span is the codes from lo up to hi, hi excluded.
func span(lo, hi int) []int {
	s := make([]int, 0, hi-lo)
	for c := lo; c < hi; c++ {
		s = append(s, c)
	}
	return s
}

var transitions = buildTransitions()

// buildTransitions is xterm.js's VT500_TRANSITION_TABLE, call for call.
func buildTransitions() *transitionTable {
	t := new(transitionTable)
	for i := range t {
		t[i] = uint8(actError)<<4 | stGround
	}
	printables := span(0x20, 0x7f)
	executables := append(append(span(0x00, 0x18), 0x19), span(0x1c, 0x20)...)
	t.addMany(printables, stGround, actPrint, stGround)
	for state := stGround; state <= stDCSPassthrough; state++ {
		t.addMany([]int{0x18, 0x1a, 0x99, 0x9a}, state, actExecute, stGround)
		t.addMany(span(0x80, 0x90), state, actExecute, stGround)
		t.addMany(span(0x90, 0x98), state, actExecute, stGround)
		t.add(0x9c, state, actIgnore, stGround)
		t.add(0x1b, state, actClear, stEscape)
		t.add(0x9d, state, actOSCStart, stOSCString)
		t.addMany([]int{0x98, 0x9e, 0x9f}, state, actIgnore, stSOSPMAPCString)
		t.add(0x9b, state, actClear, stCSIEntry)
		t.add(0x90, state, actClear, stDCSEntry)
	}
	t.addMany(executables, stGround, actExecute, stGround)
	t.addMany(executables, stEscape, actExecute, stEscape)
	t.add(0x7f, stEscape, actIgnore, stEscape)
	t.addMany(executables, stOSCString, actIgnore, stOSCString)
	t.addMany(executables, stCSIEntry, actExecute, stCSIEntry)
	t.add(0x7f, stCSIEntry, actIgnore, stCSIEntry)
	t.addMany(executables, stCSIParam, actExecute, stCSIParam)
	t.add(0x7f, stCSIParam, actIgnore, stCSIParam)
	t.addMany(executables, stCSIIgnore, actExecute, stCSIIgnore)
	t.addMany(executables, stCSIIntermediate, actExecute, stCSIIntermediate)
	t.add(0x7f, stCSIIntermediate, actIgnore, stCSIIntermediate)
	t.addMany(executables, stEscapeIntermediate, actExecute, stEscapeIntermediate)
	t.add(0x7f, stEscapeIntermediate, actIgnore, stEscapeIntermediate)
	t.add(0x5d, stEscape, actOSCStart, stOSCString)
	t.addMany(printables, stOSCString, actOSCPut, stOSCString)
	t.add(0x7f, stOSCString, actOSCPut, stOSCString)
	t.addMany([]int{0x9c, 0x1b, 0x18, 0x1a, 0x07}, stOSCString, actOSCEnd, stGround)
	t.addMany(span(0x1c, 0x20), stOSCString, actIgnore, stOSCString)
	t.addMany([]int{0x58, 0x5e, 0x5f}, stEscape, actIgnore, stSOSPMAPCString)
	t.addMany(printables, stSOSPMAPCString, actIgnore, stSOSPMAPCString)
	t.addMany(executables, stSOSPMAPCString, actIgnore, stSOSPMAPCString)
	t.add(0x9c, stSOSPMAPCString, actIgnore, stGround)
	t.add(0x7f, stSOSPMAPCString, actIgnore, stSOSPMAPCString)
	t.add(0x5b, stEscape, actClear, stCSIEntry)
	t.addMany(span(0x40, 0x7f), stCSIEntry, actCSIDispatch, stGround)
	t.addMany(span(0x30, 0x3c), stCSIEntry, actParam, stCSIParam)
	t.addMany([]int{0x3c, 0x3d, 0x3e, 0x3f}, stCSIEntry, actCollect, stCSIParam)
	t.addMany(span(0x30, 0x3c), stCSIParam, actParam, stCSIParam)
	t.addMany(span(0x40, 0x7f), stCSIParam, actCSIDispatch, stGround)
	t.addMany([]int{0x3c, 0x3d, 0x3e, 0x3f}, stCSIParam, actIgnore, stCSIIgnore)
	t.addMany(span(0x20, 0x40), stCSIIgnore, actIgnore, stCSIIgnore)
	t.add(0x7f, stCSIIgnore, actIgnore, stCSIIgnore)
	t.addMany(span(0x40, 0x7f), stCSIIgnore, actIgnore, stGround)
	t.addMany(span(0x20, 0x30), stCSIEntry, actCollect, stCSIIntermediate)
	t.addMany(span(0x20, 0x30), stCSIIntermediate, actCollect, stCSIIntermediate)
	t.addMany(span(0x30, 0x40), stCSIIntermediate, actIgnore, stCSIIgnore)
	t.addMany(span(0x40, 0x7f), stCSIIntermediate, actCSIDispatch, stGround)
	t.addMany(span(0x20, 0x30), stCSIParam, actCollect, stCSIIntermediate)
	t.addMany(span(0x20, 0x30), stEscape, actCollect, stEscapeIntermediate)
	t.addMany(span(0x20, 0x30), stEscapeIntermediate, actCollect, stEscapeIntermediate)
	t.addMany(span(0x30, 0x7f), stEscapeIntermediate, actESCDispatch, stGround)
	t.addMany(span(0x30, 0x50), stEscape, actESCDispatch, stGround)
	t.addMany(span(0x51, 0x58), stEscape, actESCDispatch, stGround)
	t.addMany([]int{0x59, 0x5a, 0x5c}, stEscape, actESCDispatch, stGround)
	t.addMany(span(0x60, 0x7f), stEscape, actESCDispatch, stGround)
	t.add(0x50, stEscape, actClear, stDCSEntry)
	t.addMany(executables, stDCSEntry, actIgnore, stDCSEntry)
	t.add(0x7f, stDCSEntry, actIgnore, stDCSEntry)
	t.addMany(span(0x1c, 0x20), stDCSEntry, actIgnore, stDCSEntry)
	t.addMany(span(0x20, 0x30), stDCSEntry, actCollect, stDCSIntermediate)
	t.addMany(span(0x30, 0x3c), stDCSEntry, actParam, stDCSParam)
	t.addMany([]int{0x3c, 0x3d, 0x3e, 0x3f}, stDCSEntry, actCollect, stDCSParam)
	t.addMany(executables, stDCSIgnore, actIgnore, stDCSIgnore)
	t.addMany(span(0x20, 0x80), stDCSIgnore, actIgnore, stDCSIgnore)
	t.addMany(span(0x1c, 0x20), stDCSIgnore, actIgnore, stDCSIgnore)
	t.addMany(executables, stDCSParam, actIgnore, stDCSParam)
	t.add(0x7f, stDCSParam, actIgnore, stDCSParam)
	t.addMany(span(0x1c, 0x20), stDCSParam, actIgnore, stDCSParam)
	t.addMany(span(0x30, 0x3c), stDCSParam, actParam, stDCSParam)
	t.addMany([]int{0x3c, 0x3d, 0x3e, 0x3f}, stDCSParam, actIgnore, stDCSIgnore)
	t.addMany(span(0x20, 0x30), stDCSParam, actCollect, stDCSIntermediate)
	t.addMany(executables, stDCSIntermediate, actIgnore, stDCSIntermediate)
	t.add(0x7f, stDCSIntermediate, actIgnore, stDCSIntermediate)
	t.addMany(span(0x1c, 0x20), stDCSIntermediate, actIgnore, stDCSIntermediate)
	t.addMany(span(0x20, 0x30), stDCSIntermediate, actCollect, stDCSIntermediate)
	t.addMany(span(0x30, 0x40), stDCSIntermediate, actIgnore, stDCSIgnore)
	t.addMany(span(0x40, 0x7f), stDCSIntermediate, actDCSHook, stDCSPassthrough)
	t.addMany(span(0x40, 0x7f), stDCSParam, actDCSHook, stDCSPassthrough)
	t.addMany(span(0x40, 0x7f), stDCSEntry, actDCSHook, stDCSPassthrough)
	t.addMany(executables, stDCSPassthrough, actDCSPut, stDCSPassthrough)
	t.addMany(printables, stDCSPassthrough, actDCSPut, stDCSPassthrough)
	t.add(0x7f, stDCSPassthrough, actIgnore, stDCSPassthrough)
	t.addMany([]int{0x1b, 0x9c, 0x18, 0x1a}, stDCSPassthrough, actDCSUnhook, stGround)
	t.add(nonASCIIPrintable, stGround, actPrint, stGround)
	t.add(nonASCIIPrintable, stOSCString, actOSCPut, stOSCString)
	t.add(nonASCIIPrintable, stCSIIgnore, actIgnore, stCSIIgnore)
	t.add(nonASCIIPrintable, stDCSIgnore, actIgnore, stDCSIgnore)
	t.add(nonASCIIPrintable, stDCSPassthrough, actDCSPut, stDCSPassthrough)
	return t
}

// Parameters are capped as in xterm.js: 32 of them, 32 sub-parameters in all, each at most
// maxParamValue. Digits past the cap are dropped.
const (
	maxParams     = 32
	maxSubParams  = 32
	maxParamValue = 0x7fffffff
)

// params are the numeric parameters of a CSI sequence, xterm.js's Params: an omitted parameter
// is 0, and sub-parameters (after ':') belong to the parameter before them.
type params struct {
	vals    [maxParams]int
	n       int
	sub     [maxSubParams]int
	subN    int
	subFrom [maxParams]int // sub[subFrom[i]:subTo[i]] are the sub-parameters of vals[i]
	subTo   [maxParams]int

	rejectDigits, rejectSubDigits, digitIsSub bool
}

func (p *params) reset() {
	p.n, p.subN = 0, 0
	p.rejectDigits, p.rejectSubDigits, p.digitIsSub = false, false, false
}

func (p *params) addParam(v int) {
	p.digitIsSub = false
	if p.n >= maxParams {
		p.rejectDigits = true
		return
	}
	p.subFrom[p.n], p.subTo[p.n] = p.subN, p.subN
	p.vals[p.n] = min(v, maxParamValue)
	p.n++
}

func (p *params) addSubParam(v int) {
	p.digitIsSub = true
	if p.n == 0 {
		return
	}
	if p.rejectDigits || p.subN >= maxSubParams {
		p.rejectSubDigits = true
		return
	}
	p.sub[p.subN] = min(v, maxParamValue)
	p.subN++
	p.subTo[p.n-1]++
}

func (p *params) addDigit(d int) {
	if p.rejectDigits || p.digitIsSub && p.rejectSubDigits {
		return
	}
	vals, n := p.vals[:], p.n
	if p.digitIsSub {
		vals, n = p.sub[:], p.subN
	}
	if n == 0 {
		return
	}
	if v := vals[n-1]; v != -1 {
		vals[n-1] = min(10*v+d, maxParamValue)
	} else {
		vals[n-1] = d
	}
}

// get is parameter i, 0 when it is missing.
func (p *params) get(i int) int {
	if i >= p.n {
		return 0
	}
	return p.vals[i]
}

// count is parameter i as a count: a missing or 0 one means 1.
func (p *params) count(i int) int {
	if v := p.get(i); v != 0 {
		return v
	}
	return 1
}

func (p *params) subParams(i int) []int { return p.sub[p.subFrom[i]:p.subTo[i]] }

// parse runs decoded output through the parser, xterm.js's EscapeSequenceParser.parse.
func (s *Screen) parse(data []rune) {
	for i := 0; i < len(data); i++ {
		c := data[i]
		code := int(c)
		if code >= nonASCIIPrintable {
			code = nonASCIIPrintable
		}
		t := transitions[s.state<<8|code]
		next := int(t & 15)
		switch action(t >> 4) {
		case actPrint:
			// A run of text prints at once.
			j := i + 1
			for j < len(data) && printable(data[j]) {
				j++
			}
			s.print(data[i:j])
			i = j - 1
		case actExecute:
			s.execute(c)
			s.preceding = 0
		case actCSIDispatch:
			s.csiDispatch(s.collect<<8 | uint32(c))
			s.preceding = 0
		case actParam:
			for {
				switch c {
				case ';':
					s.params.addParam(0)
				case ':':
					s.params.addSubParam(-1)
				default:
					s.params.addDigit(int(c - '0'))
				}
				if i+1 >= len(data) || data[i+1] < '0' || data[i+1] > ';' {
					break
				}
				i++
				c = data[i]
			}
		case actCollect:
			s.collect = s.collect<<8 | uint32(c)
		case actESCDispatch:
			s.escDispatch(s.collect<<8 | uint32(c))
			s.preceding = 0
		case actClear:
			s.clearParams()
		case actOSCEnd, actDCSUnhook:
			if c == 0x1b {
				next |= stEscape // the ESC starts the next sequence
			}
			s.clearParams()
			s.preceding = 0
		}
		s.state = next
	}
}

func printable(c rune) bool { return c >= 0x20 && c < 0x7f || c >= nonASCIIPrintable }

func (s *Screen) clearParams() {
	s.params.reset()
	s.params.addParam(0)
	s.collect = 0
}

// decode appends the code points of p to out, as xterm.js's Utf8ToUtf32 decodes them: a malformed
// sequence is dropped, as are surrogates, overlong forms and U+FEFF (no U+FFFD takes their
// place). It returns the bytes of a sequence cut at the end of p, to finish with the next write.
// xterm.js loses a character cut right after a continuation byte 0x80; here a cut never changes
// what is decoded.
func decode(out []rune, p []byte) ([]rune, []byte) {
	cont := func(i int) bool { return p[i]&0xc0 == 0x80 }
	for i := 0; i < len(p); {
		b := p[i]
		switch {
		case b < 0x80:
			out = append(out, rune(b))
			i++
		case b&0xe0 == 0xc0:
			if i+1 >= len(p) {
				return out, p[i:]
			}
			if !cont(i + 1) {
				i++
				continue
			}
			r := rune(b&0x1f)<<6 | rune(p[i+1]&0x3f)
			i += 2
			if r >= 0x80 {
				out = append(out, r)
			}
		case b&0xf0 == 0xe0:
			if i+1 >= len(p) {
				return out, p[i:]
			}
			if !cont(i + 1) {
				i++
				continue
			}
			if i+2 >= len(p) {
				return out, p[i:]
			}
			if !cont(i + 2) {
				i += 2
				continue
			}
			r := rune(b&0x0f)<<12 | rune(p[i+1]&0x3f)<<6 | rune(p[i+2]&0x3f)
			i += 3
			if r >= 0x800 && (r < 0xd800 || r > 0xdfff) && r != 0xfeff {
				out = append(out, r)
			}
		case b&0xf8 == 0xf0:
			k := 1
			for k <= 3 && i+k < len(p) && cont(i+k) {
				k++
			}
			if k <= 3 {
				if i+k >= len(p) {
					return out, p[i:]
				}
				i += k // the byte that is no continuation starts over
				continue
			}
			if r := rune(b&0x07)<<18 | rune(p[i+1]&0x3f)<<12 | rune(p[i+2]&0x3f)<<6 | rune(p[i+3]&0x3f); r >= 0x10000 && r <= 0x10ffff {
				out = append(out, r)
			}
			i += 4
		default: // a stray continuation byte, or 0xf8 and up
			i++
		}
	}
	return out, nil
}
