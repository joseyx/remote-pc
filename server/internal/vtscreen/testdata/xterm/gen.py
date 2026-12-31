"""Writes cases.json for TestMatchesXtermJS: cases that pin one rule each, random terminal output
built from every sequence the screen handles, and the ConPTY captures in testdata cut every 250
bytes. render.mjs renders them with the Cockpit's xterm.js into golden.json.

Usage: python gen.py cases.json && node render.mjs cases.json golden.json
"""
import base64
import json
import os
import random
import re
import sys

random.seed(20261231)
E = ESC = '\x1b'
BEL, CAN, SUB = '\x07', '\x18', '\x1a'
ST = E + '\\'
here = os.path.dirname(os.path.abspath(__file__))

# No emoji: the screen counts them two columns wide on purpose, xterm.js 5.3 one (see width.go).
NARROW = ['hola', 'orbit', 'x', 'agente', 'ŷ', 'añadir', '─────', 'Tea or coffee?', '1. Yes', '> 2. No', '⏺ ✻ ⎿',
          'cafe\u0301', 'n\u0303o', 'a\u200db']
WIDE = ['漢字', '日本語テキスト', '한국']
CHARSET_FINALS = '0AB4C5RQKYE6ZH7='
PRINTABLE = ''.join(chr(c) for c in range(0x20, 0x7f))


def num():
    return str(random.choice([0, 1, 1, 2, 3, 5, 8, 13, 40, 200]))


def ranges(name):
    """A table of width.go, as (lo, hi) pairs."""
    with open(os.path.join(here, '..', '..', 'width.go'), encoding='utf-8') as f:
        src = f.read()
    body = src.split('var ' + name + ' = []runeRange{')[1].split('\n}\n')[0]
    return [(int(a, 16), int(b, 16)) for a, b in re.findall(r'\{0x([0-9a-f]+), 0x([0-9a-f]+)\}', body)]


def piece(cols, rows, words):
    r = random.random()
    if r < 0.28:
        return random.choice(words) + random.choice(['', ' ', '  '])
    if r < 0.38:
        return random.choice(['\r\n', '\n', '\r', '\t', '\b', BEL, '\x0b', '\x0c', '\x0e', '\x0f', CAN, SUB, '\x7f'])
    if r < 0.42:  # C1 controls, as UTF-8 characters
        return random.choice(['\u0084', '\u0085', '\u0088', '\u009b' + num() + 'C', '\u009c', '\u009d0;t\u0007', '\u0090q\u009c'])
    seqs = [
        lambda: f'{E}[{random.randint(1, rows + 2)};{random.randint(1, cols + 5)}H', lambda: f'{E}[H', lambda: f'{E}[{num()};{num()}f',
        lambda: f'{E}[{num()}A', lambda: f'{E}[{num()}B', lambda: f'{E}[{num()}C', lambda: f'{E}[{num()}D',
        lambda: f'{E}[{num()}E', lambda: f'{E}[{num()}F', lambda: f'{E}[{num()}G', lambda: f'{E}[{num()}d',
        lambda: f'{E}[{num()}a', lambda: f'{E}[{num()}e', lambda: f'{E}[{num()}`',
        lambda: f'{E}[{random.choice(["", "0", "1", "2", "3"])}K', lambda: f'{E}[{random.choice(["", "0", "1", "2", "3"])}J',
        lambda: f'{E}[?{random.choice(["", "0", "1", "2"])}K', lambda: f'{E}[?{random.choice(["", "0", "1", "2"])}J',
        lambda: f'{E}[{num()}X', lambda: f'{E}[{num()}@', lambda: f'{E}[{num()}P',
        lambda: f'{E}[{num()}L', lambda: f'{E}[{num()}M', lambda: f'{E}[{num()}S', lambda: f'{E}[{num()}T',
        lambda: f'{E}[{num()} @', lambda: f'{E}[{num()} A', lambda: f"{E}[{num()}'}}", lambda: f"{E}[{num()}'~",
        lambda: f'{E}[{random.randint(1, rows)};{random.randint(1, rows)}r', lambda: f'{E}[r',
        lambda: f'{E}M', lambda: f'{E}D', lambda: f'{E}E', lambda: f'{E}7', lambda: f'{E}8', lambda: f'{E}H',
        lambda: f'{E}[s', lambda: f'{E}[u', lambda: f'{E}[{num()}b', lambda: f'{E}[{num()}I', lambda: f'{E}[{num()}Z',
        lambda: f'{E}[{random.choice(["", "0", "3"])}g',
        lambda: f'{E}[?1049h', lambda: f'{E}[?1049l', lambda: f'{E}[?47h', lambda: f'{E}[?47l', lambda: f'{E}[?1047h',
        lambda: f'{E}[?1047l', lambda: f'{E}[?1048h', lambda: f'{E}[?1048l',
        lambda: f'{E}[?7l', lambda: f'{E}[?7h', lambda: f'{E}[4h', lambda: f'{E}[4l', lambda: f'{E}[20h', lambda: f'{E}[20l',
        lambda: f'{E}[?6h', lambda: f'{E}[?6l', lambda: f'{E}[?45h', lambda: f'{E}[?45l', lambda: f'{E}[?2h',
        lambda: f'{E}#8', lambda: f'{E}[!p',
        lambda: f'{E}[{random.choice(["", "0", "1", "2"])}"q', lambda: f'{E}[1"q',
        lambda: f'{E}[?25l', lambda: f'{E}[1;31m', lambda: f'{E}[38;5;208m', lambda: f'{E}[38:2::1:2:3m', lambda: f'{E}[0m',
        lambda: f'{E}[48;2;0;0;0;1m', lambda: f'{E}[38;5;0m',
        lambda: f'{E}]0;title{BEL}', lambda: f'{E}]8;;http://x{ST}', lambda: f'{E}]0;cut{random.choice([CAN, SUB, E + "[C"])}',
        lambda: f'{E}P1$qm{random.choice([ST, BEL + ST, CAN])}', lambda: f'{E}X{random.choice(["sos", "é"])}{ST}', lambda: f'{E}_apc{ST}',
        lambda: f'{E}[2 q', lambda: f'{E}[>0q', lambda: f'{E}[?u', lambda: f'{E}[?2004h', lambda: f'{E}[?9001h', lambda: f'{E}[5n',
        lambda: f'{E}({random.choice(CHARSET_FINALS)}', lambda: f'{E}){random.choice(CHARSET_FINALS)}',
        lambda: f'{E}*{random.choice(CHARSET_FINALS)}', lambda: f'{E}+{random.choice(CHARSET_FINALS)}',
        lambda: f'{E}{random.choice("no|}~")}', lambda: f'{E}%G',
        lambda: f'{E}(0lqqk{E}(B', lambda: random.choice(['\u0301', '\u0303', '\u20d7', '\u200b', '\ufe0f']),
        lambda: f'{E}[{"".join(random.choice("0123456789;:") for _ in range(random.randint(0, 6)))}{random.choice("CHm")}',
        lambda: f'{E}[{random.choice(["?", ">", "!", "$", " "])}{num()}{random.choice("CJKhlp")}',
    ]
    return random.choice(seqs)()


ROWS4 = '1\r\n2\r\n3\r\n4'
TARGETED = [
    # REP repeats only the narrow character printed right before it.
    ('a' + E + '[2b', 7, 3), ('a' + E + '[1m' + E + '[2b', 7, 3), ('a' + E + '[2b' + E + '[2b', 7, 3),
    ('ab\r' + E + '[3b', 7, 3), ('a\n' + E + '[2b', 7, 3), ('日本' + E + '[3b', 20, 3),
    ('a\x7f' + E + '[2b', 7, 3), ('a' + E + '[2\x7fb', 7, 3), ('a\u0301' + E + '[3b', 7, 3), (E + '(0q' + E + '[3b', 7, 3),
    ('a' + E + '(0' + E + '[3b', 7, 3), ('1234567' + E + '[3b', 7, 3), (E + '[?7l1234567' + E + '[3b', 7, 3),
    # Tabs.
    (E + '[1Ix', 20, 3), ('abc' + E + '[2Ix', 20, 3), ('1234567\tx', 7, 3), ('abcdefghij' + E + '[1Zx', 20, 3),
    ('ab' + E + '[3Zx', 20, 3), ('\t\t\t\tx', 20, 3), ('abcdefghij' + E + '[0Zx', 20, 3), ('1234567' + E + '[2Zx', 7, 3),
    (E + '[5G' + E + 'H\r\tx', 20, 3), (E + '[3G' + E + 'H' + E + '[6G' + E + 'H\r\t\t\tx', 20, 3), (E + '[9G' + E + '[g\r\tx', 20, 3),
    (E + '[9G' + E + '[0g\r\t\tx', 30, 3), (E + '[3g\r\tx', 20, 3), (E + '[3g' + E + '[4G' + E + 'H\r' + E + '[3Ix', 20, 3),
    (E + '[15G' + E + '[2Zx', 20, 3), ('abc\u0088\r\tx', 20, 3), (E + '[?1049h' + E + '[3G' + E + 'H' + E + '[?1049l\r\tx', 20, 3),
    (E + '[3G' + E + 'H' + E + '[?1049h\r\tx', 20, 3), ('1234567' + E + 'H\r\t\tx', 7, 3), (E + '[3g\tx', 20, 3),
    # A pending wrap (a character written to the last column) against each operation.
    ('1234567\bx', 7, 3), ('1234567\rx', 7, 3), ('1234567\nx', 7, 3), ('1234567' + E + '[Cx', 7, 3),
    ('1234567' + E + '[Dx', 7, 3), ('1234567' + E + 'Ex', 7, 3), ('1234567' + E + '[Kx', 7, 3), ('1234567' + E + '[1Kx', 7, 3),
    ('1234567' + E + '[Jx', 7, 3), ('1234567' + E + '[@x', 7, 3), ('1234567' + E + '[Px', 7, 3), ('1234567' + E + '[Xx', 7, 3),
    ('1234567' + E + '7' + E + '8x', 7, 3), ('1234567' + E + '[s' + E + '[ux', 7, 3), ('1234567' + E + '[1Ex', 7, 3),
    ('\n1234567' + E + '[Ax', 7, 3), ('1234567\t', 7, 3), ('1234567' + E + '[7Gx', 7, 3), ('1234567' + E + '[1mx', 7, 3),
    ('1234567', 7, 3), ('123456日', 7, 3), ('12345日', 7, 3), ('12345日x', 7, 3), ('1234567' + E + '[?7lx', 7, 3),
    ('1234567' + E + '[Lx', 7, 3), ('1234567' + E + '[Mx', 7, 3), ('1234567' + E + '[2 @x', 7, 3), ("1234567" + E + "['}x", 7, 3),
    ("1234567" + E + "['~x", 7, 3), ('1234567' + E + 'Dx', 7, 3), ('1234567' + E + 'Mx', 7, 3), ('1234567\u0301', 7, 3),
    ('\n1234567' + E + '[?45h\b\bx', 7, 3), ('1234567' + E + '[3g' + E + 'Hx', 7, 3),
    # Scroll regions.
    (ROWS4 + E + '[2;3rX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[3;1H\nX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[4;1H\nX', 7, 4),
    (ROWS4 + E + '[2;3r' + E + '[2S', 7, 4), (ROWS4 + E + '[2;3r' + E + '[1;1H' + E + '[L', 7, 4), (ROWS4 + E + '[3;2rX', 7, 4),
    (ROWS4 + E + '[2;2rX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[2;1H' + E + 'MX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[1;1H' + E + 'MX', 7, 4),
    (ROWS4 + E + '[2;3r' + E + '[4;1H' + E + '[3AX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[1;1H' + E + '[9BX', 7, 4),
    (ROWS4 + E + '[2;3r' + E + '[3;1H' + E + '[2T', 7, 4), (ROWS4 + E + '[2;9rX', 7, 4), (ROWS4 + E + '[0;0rX', 7, 4),
    (ROWS4 + E + '[2;3r' + E + '[3;1H' + E + 'DX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[2;1H' + E + '[5M', 7, 4),
    (ROWS4 + E + '[2;3r' + E + '[?1049hX' + E + '[4;1H\nY' + E + '[?1049l' + E + '[3;1H\nZ', 7, 4),
    (ROWS4 + E + '[1;3T', 7, 4), (ROWS4 + E + '[2;3r' + E + '[3;1H1234567X', 7, 4), (ROWS4 + E + '[3r' + E + '[4;1H\nX', 7, 4),
    # Wide characters cut by an overwrite, an insert, a delete or an erase.
    ('日本' + E + '[1;2HX', 7, 3), ('日本' + E + '[1;3HX', 7, 3), ('a日本' + E + '[1;1H' + E + '[@', 7, 3), ('a日本' + E + '[1;2H' + E + '[P', 7, 3),
    ('日本' + E + '[1;2H' + E + '[X', 7, 3), ('日本x' + E + '[1;2H' + E + '[K', 7, 3), ('12345日' + E + '[1;1H' + E + '[@', 7, 3), ('ab日' + E + '[1;3H' + E + '[2P', 7, 3),
    ('日本' + E + '[1;2H' + E + '[1K', 7, 3), ('a日本' + E + '[1;3H' + E + '[2 @', 7, 3), ("日本" + E + "[1;2H" + E + "['}", 7, 3),
    ('日' + E + '[1;2H\u0301', 7, 3), ('日\u0301x', 7, 3), (E + '[?7l12345日本', 7, 3), (E + '[?7l123456日', 7, 3),
    # Cursor moves and erases at the edges.
    ('abc' + E + '[200Dx', 7, 3), ('abc' + E + '[0Gx', 7, 3), (E + '[0dx', 7, 3), ('abcdef' + E + '[1;3H' + E + '[1J', 7, 3),
    ('abcdef' + E + '[1;3H' + E + '[1K', 7, 3), ('abc' + E + 'cx', 7, 3), ('123' + E + '[1;1H' + E + '[2 qx', 7, 3),
    ('abc' + E + '[3J', 7, 3), ('abc\r\ndef' + E + '[1;7H' + E + '[1J', 7, 3), (E + '[5;1Hx', 7, 3), (E + '[;5Hx', 7, 3),
    (E + '[2147483647Cx', 7, 3), (E + '[99999999999Cx', 7, 3), (E + '[3:4Cx', 7, 3), (E + '[2;3:4Hx', 7, 3),
    (E + '[' + ';' * 40 + '5Hx', 7, 3), (E + '[' + '1;' * 31 + '1;5Hx', 7, 3), (E + '[' + '1;' * 32 + '5Hx', 7, 3),
    # The alternate buffer: each starts blank and keeps its own saved cursor.
    ('abc' + E + '[?1049hx' + E + '[?1049ly', 7, 3), ('abc' + E + '[?47hx' + E + '[?47ly', 7, 3), ('abc' + E + '[?1047hx' + E + '[?1047ly', 7, 3),
    (E + '[?1049hx' + E + '[?1049hy', 7, 3), ('ab' + E + '[?1049l' + 'x', 7, 3), ('a\nb' + E + '7' + E + '[?47h' + E + '[1;5H' + E + '8x', 7, 3),
    ('a' + E + '[?47hb' + E + '[?47hc' + E + '[?47l' + E + '[?47hd', 7, 3), (E + '[?47h' + E + '[2;3r' + E + '[?47l' + E + '[?47h' + E + '[3;1H\nX', 7, 4),
    ('ab' + E + '[?1048h' + E + '[2;5H' + E + '[?1048lx', 7, 3),
    # Autowrap off.
    (E + '[?7l123456789', 7, 3), (E + '[?7l123456日', 7, 3), (E + '[?7l1234567\r\n' + E + '[?7habcdefgh', 7, 3),
    # The parser: what ends a sequence or a string, and what a malformed one leaves.
    ('ab' + E + '[2' + CAN + 'Cx', 7, 3), ('ab' + E + '[2' + SUB + 'Cx', 7, 3), (E + ']0;t' + CAN + 'x', 7, 3), (E + ']0;t' + E + '[Hx', 7, 3),
    (E + 'P1$qm' + BEL + 'still' + ST + 'x', 20, 3), (E + 'Pq#0;2' + ST + 'ok', 7, 3), (E + 'P1$q' + CAN + 'x', 7, 3), ('\u0090q data\u009cok', 20, 3),
    (E + 'Xhidden' + ST + 'x', 7, 3), (E + '^pm' + BEL + 'still' + ST + 'x', 20, 3), (E + '_apc é more' + ST + 'x', 20, 3),
    ('\u009b2Cx', 7, 3), ('a\u0084b', 7, 3), ('a\u0085b', 7, 3), ('\u009d0;t\u009cx', 7, 3), ('a\u009cb', 7, 3), ('a\u0098sos\u009cb', 7, 3),
    (E + '[2éCx', 7, 3), (E + 'é x', 7, 3), (E + '[1?Cx', 7, 3), (E + '[1 !Cx', 7, 3), (E + '( 0q', 7, 3), (E + '[2$Cx', 7, 3),
    (E + '\x1b[2Cx', 7, 3), (E + '[2\nCx', 7, 3), (E + '[2\x7fCx', 7, 3), (E + '(\x7f0q', 7, 3), (E + ']0;\x7ftitle' + BEL + 'x', 7, 3),
    (E + '[?2Jx', 7, 3), ('ab' + E + '[?1;2Hx', 7, 3), (E + '[>1Cx', 7, 3), (E + '\\x', 7, 3), (E + 'Zx', 7, 3), (E + '[1;2 Cx', 7, 3),
    (']\x9c', 7, 3), ('a\ufeffb', 7, 3),
    # Modes: insert, line feed/new line, origin, reverse wraparound.
    ('abcdef' + E + '[1;3H' + E + '[4hXY' + E + '[4lZ', 7, 3), ('abcde日' + E + '[1;1H' + E + '[4hX', 7, 3), (E + '[4h1234567X', 7, 3),
    ('abcdefg' + E + '[1;3H' + E + '[4h日', 7, 3), (E + '[4h' + E + '[1"qab' + E + '[1;1Hx' + E + '[0"q' + E + '[?K', 7, 3),
    (E + '[20ha\nb' + E + '[20lc\nd', 7, 4), (E + '[20h' + E + 'ca\nb', 7, 3), (E + '[20h1234567\nx', 7, 3),
    (E + '[2;3r' + E + '[?6h' + E + '[1;1HX' + E + '[5;1HY', 7, 4), (E + '[2;4r' + E + '[?6h' + E + '[2;3H' + E + '[5GX', 7, 5),
    (E + '[2;4r' + E + '[?6h' + E + '[2;3H' + E + '[2CX', 7, 5), (E + '[2;4r' + E + '[?6h' + E + '[3AX', 7, 5),
    (E + '[2;4r' + E + '[?6h' + E + '[9BX', 7, 5), (E + '[2;4r' + E + '[?6h' + E + '[3dX', 7, 5), (E + '[2;4r' + E + '[?6h' + E + '[6;6HX', 7, 5),
    (E + '[2;4r' + E + '[?6h' + E + '[2J' + E + '[1KX', 7, 5), (E + '[2;4r' + E + '[?6hX' + E + '[?6lY', 7, 5), (E + '[?6h' + E + '[2;3r' + E + '[1A', 7, 4),
    (E + '[2;4r' + E + '[?6h' + E + '7' + E + '[?6l' + E + '8X', 7, 5), (E + '[2;4r' + E + '[?6h' + E + '[3;3H\bX', 7, 5),
    (E + '[?45h1234567xy\b\b\bZ', 7, 3), (E + '[?45h1234567\r\nx\b\b\bZ', 7, 3), (E + '[?45h1234567' + E + '[2;1H\bZ', 7, 3),
    (E + '[?45h123456' + E + '[2;1H\bZ', 7, 3), (E + '[?45h123456 ' + E + '[2;1H\bZ', 7, 3), (E + '[?45habc\bZ', 7, 3),
    (E + '[?45h12345日' + E + '[2;1H\bZ', 7, 3), (E + '[?45h1234567x' + E + '[2;3r' + E + '[2;1H\bZ', 7, 4),
    (E + '[?45h1234567x' + E + '[1;1H' + E + '[2;1H\b\bZ', 7, 3), (E + '[?45h1234567' + E + '[2;1H' + E + '[K\bZ', 7, 3),
    (E + '[?45h1234567' + E + '[2;1H' + E + '[1J' + E + '[2;1H\bZ', 7, 3), (E + '[?45h' + E + '[3;7Hx\n\n\bZ', 7, 3),
    # Selective erase keeps protected cells; SGR 0, DECSTR and RIS end the protection.
    (E + '[1"qAB' + E + '[0"qCD' + E + '[1;1H' + E + '[?K', 7, 3), (E + '[1"qAB' + E + '[0"qCD' + E + '[1;1H' + E + '[K', 7, 3),
    (E + '[1"qAB' + E + '[2"qCD' + E + '[1;1H' + E + '[?2J', 7, 3), (E + '[1"qAB\r\nCD' + E + '[0"qEF' + E + '[2;2H' + E + '[?1J', 7, 3),
    (E + '[1"qAB' + E + '[0"q\r\nCD' + E + '[1;1H' + E + '[?0J', 7, 3), (E + '[1"q' + E + '[0mAB' + E + '[H' + E + '[?K', 7, 3),
    (E + '[1"q' + E + '[38;5;0mAB' + E + '[H' + E + '[?K', 7, 3), (E + '[1"q' + E + '[38;2;0;0;0mAB' + E + '[H' + E + '[?K', 7, 3),
    (E + '[1"q' + E + '[38:2::0:0:0mAB' + E + '[H' + E + '[?K', 7, 3), (E + '[1"q' + E + '[1;0mAB' + E + '[H' + E + '[?K', 7, 3),
    (E + '[1"q' + E + '[38;5mAB' + E + '[H' + E + '[?K', 7, 3), (E + '[1"q' + E + '[48;2;1;0;0;0mAB' + E + '[H' + E + '[?K', 7, 3),
    (E + '[1"q' + E + '[38;5;1;0mAB' + E + '[H' + E + '[?K', 7, 3), (E + '[1"q' + E + '[58;2;0;0;0;0mAB' + E + '[H' + E + '[?K', 7, 3),
    (E + '[1"q' + E + '7' + E + '[0"q' + E + '8AB' + E + '[H' + E + '[?K', 7, 3), (E + '[1"q' + E + '[!pAB' + E + '[H' + E + '[?K', 7, 3),
    (E + '[1"qAB' + E + '[H' + E + '[X', 7, 3), (E + '[1"q日' + E + '[0"q本' + E + '[1;2H' + E + '[?K', 7, 3),
    (E + '[1"qa日' + E + '[0"q' + E + '[1;3H' + E + '[?1K', 7, 3), ('a' + E + '[1"q日' + E + '[0"q' + E + '[1;3H' + E + '[?1K', 7, 3),
    (E + '[1"q1234567x' + E + '[0"q' + E + '[H' + E + '[?J', 7, 3), (E + '[1"q' + E + '#8' + E + '[0"q' + E + '[?2J', 7, 3),
    # DECALN, DECSTR, RIS.
    (E + '#8', 7, 3), (E + '[2;3r' + E + '[?6h' + E + '#8', 7, 4), (E + '[?1049h' + E + '[2;3r' + E + '[?6h' + E + '#8', 7, 4),
    ('abc' + E + '#8x', 7, 3), (E + '[4h' + E + '[?6h' + E + '[2;3r' + E + '[!pXY', 7, 4), (E + '[?7l' + E + '[!p1234567x', 7, 3),
    ('ab' + E + '7' + E + '[!p' + E + '8x', 7, 3), (E + '[5G' + E + 'H' + E + '[!p\r\tx', 20, 3), (E + '[2;3r' + E + 'c\n\n\n\nX', 7, 4),
    # SL, SR, DECIC and DECDC move the columns of the scroll region.
    ('abcdef\r\n123456' + E + '[1;3H' + E + '[2 @', 7, 3), ('abcdef\r\n123456' + E + '[1;3H' + E + '[2 A', 7, 3),
    ('abcdef\r\n123456' + E + "[1;3H" + E + "[2'}", 7, 3), ('abcdef\r\n123456' + E + "[1;3H" + E + "[2'~", 7, 3),
    ('abcdef\r\n123456\r\nxyz' + E + '[1;2r' + E + '[3;3H' + E + '[2 @', 7, 3), ('abcdef\r\n123456' + E + '[2;3r' + E + '[2;3H' + E + '[2 @', 7, 3),
    ('abc日def' + E + '[1;4H' + E + "[1'~", 10, 3), ('abc' + E + '[1;3H' + E + '[9 A', 7, 3),
    # The saved cursor moves up with the lines that scroll off the normal buffer.
    ('1\r\n2\r\n3' + E + '7\r\n4\r\n5' + E + '8X', 7, 3), ('1\r\n2\r\n3' + E + '[s\r\n4\r\n5' + E + '[uX', 7, 3),
    (E + '[?1049h1\r\n2\r\n3' + E + '7\r\n4\r\n5' + E + '8X', 7, 3), ('1\r\n2\r\n3' + E + '7' + E + '[3J\r\n4' + E + '8X', 7, 3),
    ('1\r\n2\r\n3' + E + '7' + E + '[2;3r\r\n4\r\n5' + E + '8X', 7, 3), ('ab' + E + '[1;2sxy' + E + '[u!', 7, 3),
    # Combining marks join the character before them; zero-width characters at the first column stand alone.
    ('a\u0301b', 7, 3), ('\u0301x', 7, 3), ('\u0301\u0301x', 7, 3), (E + '[5G\u0301', 7, 3), ('ab' + E + '[1;2H' + E + '[2X\u0301', 7, 3),
    ('a\u200db', 7, 3), ('x\ufe0f', 7, 3), ('a\u0301\u0302\u0303', 7, 3), (E + '[4h' + 'ab' + E + '[1;1H\u0301', 7, 3),
    ('a\u0301' + E + '[1;1H' + E + '[@', 7, 3), ('a\u0301b' + E + '[1;1H' + E + '[P', 7, 3), ('\u0301' + E + '[1;1H' + E + '[P', 7, 3),
    ('a' + '\u0301' * 100, 7, 3),
    # A mark that became a character of its own repeats as one; a right half left alone takes a column.
    (E + '[5G\u0301' + E + '[2b', 10, 2), ('a日b' + E + '[1;2H' + E + '[P' + E + '[1;3H\u0301', 7, 3),
    ('日' + E + '[1;1HX' + E + '[1;3H\u0301Y', 7, 3),
    # The wrap flags reverse wraparound reads: set by the windowsMode heuristic at a line feed and at
    # CUP (on the row the cursor leaves), cleared by ED 1 at the last column. HVP (f) moves without
    # the heuristic.
    (E + '[?45h1234567' + E + '[2;1H' + E + '[2;3H' + E + '[2;1H\bZ', 7, 3), (E + '[?45h123456 \r\n\bZ', 7, 3),
    (E + '[?45h1234567x' + E + '[1;7f' + E + '[1J' + E + '[2;1f\bZ', 7, 3),
    (E + '[?45h1\r\n2\r\n3\r\n' + E + '[1;1fabcdefgh' + E + '[1;7f' + E + '[1J' + E + '[2;1f\bZ', 7, 3),
    # Lines that scroll in a region below the top do not go to the scrollback.
    (E + '[2;4r' + E + '[3;1f' + E + '7' + E + '[4;1f\n\n' + E + '8X', 7, 4),
]

# Every charset, designated into each slot and shifted to: every printable ASCII character.
SHIFT_TO = {'(': '', ')': '\x0e', '*': E + 'n', '+': E + 'o', '-': '\x0e', '.': E + 'n', '/': ''}
for final in CHARSET_FINALS:
    for inter, shift in SHIFT_TO.items():
        TARGETED.append((E + inter + final + shift + PRINTABLE, 100, 2))
TARGETED += [
    (E + '(0' + E + '7' + E + '(Bq' + E + '8q\x0fq', 7, 3), (E + ')0\x0eq\x0fq\x0eq', 7, 3), (E + '*0' + E + 'nq' + E + '}q', 7, 3),
    (E + '+0' + E + 'oq' + E + '|q' + E + '~q', 7, 3), (E + '(0q' + E + '%Gq', 7, 3), (E + ')0\x0eq' + E + '%@q', 7, 3),
    (E + '(0q' + E + '[!pq', 7, 3), (E + '(0' + E + ')0\x0eq' + E + '[?2hq\x0fq', 7, 3), (E + '(0' + E + '8q', 7, 3),
    (E + '(0' + E + '[?1049hq' + E + '[?1049lq', 7, 3), (E + '(0' + E + 'cq', 7, 3), (E + '/Aq#', 7, 3), (E + '(Xq', 7, 3),
    (E + '[?1049h' + E + '(0' + E + '7' + E + '(B' + E + '[?1049l' + E + '[?1049h' + E + '8q', 7, 3),
]

# Every zero-width range after a narrow character, and the edges of every wide range, in xterm.js's
# widths.
for lo, hi in ranges('zeroWidth'):
    TARGETED.append(('a' + chr(lo) + 'b' + chr(hi) + '|' + chr(lo) + E + '[1;9H' + chr(hi), 20, 2))
for lo, hi in ranges('wide'):
    TARGETED.append(('a' + chr(lo) + 'b' + chr(hi) + 'c', 20, 2))

streams = [{'cols': c, 'rows': r, 'input': text} for text, c, r in TARGETED]

# Output that is not valid UTF-8, as bytes.
BYTES = [
    b'a\xffb', b'\xc0\x80x', b'\xc1\xbfx', b'\xe2\x94x', b'\xe2x', b'\xed\xa0\x80x', b'\xef\xbb\xbfx', b'\xf4\x90\x80\x80x',
    b'\xf0\x9f\x98x', b'\xf0\x9fx', b'\xf0x', b'\x80\x80x', b'\xf8\x88\x80\x80\x80x', b'\xfex', b'\xc2\x9b2Cx', b'\x9b2Cx',
    b'\x1b[2\xffCx', b'\x1b]0;t\xff\x07x', b'\xe0\x80\x80x', b'\xe0\xa0\x80x', b'\xf0\x80\x80\x80x', b'\xc2\xa0x', b'\xe2\x80\x8bx',
    b'ab\xe2\x94\x80\xe2\x94', b'\xc1\x81x', b'\xe6\x97\xa5\xe6\x9c', b'\xc2', b'\xc3\xa9\xc3',
]
streams += [{'cols': 7, 'rows': 3, 'b64': base64.b64encode(b).decode()} for b in BYTES]

for i in range(500):
    cols, rows = random.choice([(7, 3), (20, 6), (40, 10), (80, 24)])
    text = ''.join(piece(cols, rows, NARROW + WIDE) for _ in range(random.randint(5, 120)))
    if i % 10 == 0:
        # Invalid bytes scattered through the output.
        raw = bytearray(text.encode('utf-8'))
        for _ in range(random.randint(1, 4)):
            raw.insert(random.randint(0, len(raw)), random.choice([0x80, 0xbf, 0xc3, 0xe2, 0xf0, 0xff]))
        streams.append({'cols': cols, 'rows': rows, 'b64': base64.b64encode(bytes(raw)).decode()})
    else:
        streams.append({'cols': cols, 'rows': rows, 'input': text})

# The size each capture was recorded at.
CAPTURES = [('agy-permission.bin', 120, 32), ('claude-prompts.bin', 120, 34)]
fixtures = []
for name, cols, rows in CAPTURES:
    with open(os.path.join(here, '..', name), 'rb') as f:
        data = f.read()
    cuts = list(range(250, len(data), 250)) + [len(data)]
    fixtures.append({'name': name, 'cols': cols, 'rows': rows, 'b64': base64.b64encode(data).decode(), 'cuts': cuts})

with open(sys.argv[1], 'w', encoding='utf-8') as f:
    json.dump({'streams': streams, 'fixtures': fixtures}, f, ensure_ascii=False)
