package vtscreen

// charset maps ASCII characters to what they show as; 0 leaves one unchanged. A nil *charset is
// ASCII itself.
type charset [0x80]rune

// charsetPairs builds a charset from pairs of characters: each ASCII one and what it shows as.
func charsetPairs(pairs string) *charset {
	cs := new(charset)
	rs := []rune(pairs)
	for i := 0; i+1 < len(rs); i += 2 {
		cs[rs[i]] = rs[i+1]
	}
	return cs
}

// charsets are xterm.js's CHARSETS, by the final character that designates each (ESC ( 0 and
// the like). xterm.js maps Dutch '[' to "ij" and keeps only its first character.
var charsets = func() map[rune]*charset {
	finnish := charsetPairs("[Ä\\Ö]Å^Ü`é{ä|ö}å~ü")
	norwegian := charsetPairs("@Ä[Æ\\Ø]Å^Ü`ä{æ|ø}å~ü")
	swedish := charsetPairs("@É[Ä\\Ö]Å^Ü`é{ä|ö}å~ü")
	return map[rune]*charset{
		// DEC special graphics, the line drawing set
		'0': charsetPairs("`◆a▒b␉c␌d␍e␊f°g±h␤i␋j┘k┐l┌m└n┼o⎺p⎻q─r⎼s⎽t├u┤v┴w┬x│y≤z≥{π|≠}£~·"),
		'B': nil, // ASCII
		// The national sets: British, Dutch, Finnish, French, French Canadian, German, Italian,
		// Norwegian and Danish, Spanish, Swedish and Swiss.
		'A': charsetPairs("#£"),
		'4': charsetPairs("#£@¾[i\\½]|{¨|f}¼~´"),
		'C': finnish, '5': finnish,
		'R': charsetPairs("#£@à[°\\ç]§{é|ù}è~¨"),
		'Q': charsetPairs("@à[â\\ç]ê^î`ô{é|ù}è~û"),
		'K': charsetPairs("@§[Ä\\Ö]Ü{ä|ö}ü~ß"),
		'Y': charsetPairs("#£@§[°\\ç]é`ù{à|ò}è~ì"),
		'E': norwegian, '6': norwegian,
		'Z': charsetPairs("#£@§[¡\\Ñ]¿{°|ñ}ç"),
		'H': swedish, '7': swedish,
		'=': charsetPairs("#ù@à[é\\ç]ê^î_è`ô{ä|ö}ü~û"),
	}
}()

// gLevels are the G0..G3 slots that ESC ( ) * + - . designate.
var gLevels = map[rune]int{'(': 0, ')': 1, '*': 2, '+': 3, '-': 1, '.': 2}

// setgLevel shifts to G0..G3 (SI, SO, LS2, LS3 and the like).
func (s *Screen) setgLevel(g int) {
	s.glevel = g
	s.charset = s.gsets[g]
}

func (s *Screen) setgCharset(g int, cs *charset) {
	s.gsets[g] = cs
	if s.glevel == g {
		s.charset = cs
	}
}

func (s *Screen) resetCharsets() {
	s.charset, s.gsets, s.glevel = nil, [4]*charset{}, 0
}

// selectCharset designates a charset (ESC ( 0, ESC ) B and so on); ESC / designates nothing.
func (s *Screen) selectCharset(inter, final rune) {
	if inter == '/' {
		return
	}
	s.setgCharset(gLevels[inter], charsets[final])
}

func (s *Screen) selectDefaultCharset() {
	s.setgLevel(0)
	s.setgCharset(0, nil)
}
