"""Writes cases.json for TestMatchesXtermJS: random terminal output built from every sequence the
screen supports, and the ConPTY captures in testdata cut every 250 bytes. render.html renders them
with Orbit's xterm.js into golden.json.

Usage: python gen.py cases.json
"""
import base64
import json
import os
import random
import sys

random.seed(20261231)
ESC = '\x1b'
NARROW = ['hola', 'orbit', 'x', 'agente', 'ŷ', 'añadir', '─────', 'Tea or coffee?', '1. Yes', '> 2. No', '⏺ ✻ ⎿']
WIDE = ['漢字', '日本語テキスト']


def num():
    return str(random.choice([0, 1, 1, 2, 3, 5, 8, 13, 40, 200]))


def piece(cols, rows, words, nowrap):
    r = random.random()
    if r < 0.30:
        return random.choice(words) + random.choice(['', ' ', '  '])
    if r < 0.40:
        return random.choice(['\r\n', '\n', '\r', '\t', '\b', '\x07'])
    seqs = [
        lambda: f'{ESC}[{random.randint(1, rows + 2)};{random.randint(1, cols + 5)}H', lambda: f'{ESC}[H',
        lambda: f'{ESC}[{num()}A', lambda: f'{ESC}[{num()}B', lambda: f'{ESC}[{num()}C', lambda: f'{ESC}[{num()}D',
        lambda: f'{ESC}[{num()}E', lambda: f'{ESC}[{num()}F', lambda: f'{ESC}[{num()}G', lambda: f'{ESC}[{num()}d',
        lambda: f'{ESC}[{random.choice(["", "0", "1", "2"])}K', lambda: f'{ESC}[{random.choice(["", "0", "1", "2"])}J',
        lambda: f'{ESC}[{num()}X', lambda: f'{ESC}[{num()}@', lambda: f'{ESC}[{num()}P',
        lambda: f'{ESC}[{num()}L', lambda: f'{ESC}[{num()}M', lambda: f'{ESC}[{num()}S', lambda: f'{ESC}[{num()}T',
        lambda: f'{ESC}[{random.randint(1, rows)};{random.randint(1, rows)}r', lambda: f'{ESC}[r',
        lambda: f'{ESC}M', lambda: f'{ESC}D', lambda: f'{ESC}E', lambda: f'{ESC}7', lambda: f'{ESC}8',
        lambda: f'{ESC}[s', lambda: f'{ESC}[u', lambda: f'{ESC}[{num()}b', lambda: f'{ESC}[{num()}I', lambda: f'{ESC}[{num()}Z',
        lambda: f'{ESC}[?1049h', lambda: f'{ESC}[?1049l', lambda: f'{ESC}[?47h', lambda: f'{ESC}[?47l',
        lambda: f'{ESC}[?25l', lambda: f'{ESC}[1;31m', lambda: f'{ESC}[38;5;208m', lambda: f'{ESC}[38:2::1:2:3m', lambda: f'{ESC}[0m',
        lambda: f'{ESC}]0;title{chr(7)}', lambda: f'{ESC}]8;;http://x{ESC}\\', lambda: f'{ESC}[2 q',
        lambda: f'{ESC}(0lqqk{ESC}(B', lambda: f'{ESC}[>0q', lambda: f'{ESC}[?u', lambda: f'{ESC}[?2004h', lambda: f'{ESC}[?9001h',
    ]
    if nowrap:
        seqs += [lambda: f'{ESC}[?7l', lambda: f'{ESC}[?7h']
    return random.choice(seqs)()


# Cases that pin one rule each, where xterm.js differs from a naive reading of the VT docs.
E = ESC
ROWS4 = '1\r\n2\r\n3\r\n4'
TARGETED = [
    # REP repeats only the narrow character printed right before it.
    ('a' + E + '[2b', 7, 3), ('a' + E + '[1m' + E + '[2b', 7, 3), ('a' + E + '[2b' + E + '[2b', 7, 3),
    ('ab\r' + E + '[3b', 7, 3), ('a\n' + E + '[2b', 7, 3), ('日本' + E + '[3b', 20, 3),
    # Tabs.
    (E + '[1Ix', 20, 3), ('abc' + E + '[2Ix', 20, 3), ('1234567\tx', 7, 3), ('abcdefghij' + E + '[1Zx', 20, 3),
    ('ab' + E + '[3Zx', 20, 3), ('\t\t\t\tx', 20, 3), ('abcdefghij' + E + '[0Zx', 20, 3), ('1234567' + E + '[2Zx', 7, 3),
    # A pending wrap (a character written to the last column) against each operation.
    ('1234567\bx', 7, 3), ('1234567\rx', 7, 3), ('1234567\nx', 7, 3), ('1234567' + E + '[Cx', 7, 3),
    ('1234567' + E + '[Dx', 7, 3), ('1234567' + E + 'Ex', 7, 3), ('1234567' + E + '[Kx', 7, 3), ('1234567' + E + '[1Kx', 7, 3),
    ('1234567' + E + '[Jx', 7, 3), ('1234567' + E + '[@x', 7, 3), ('1234567' + E + '[Px', 7, 3), ('1234567' + E + '[Xx', 7, 3),
    ('1234567' + E + '7' + E + '8x', 7, 3), ('1234567' + E + '[s' + E + '[ux', 7, 3), ('1234567' + E + '[1Ex', 7, 3),
    ('\n1234567' + E + '[Ax', 7, 3), ('1234567\t', 7, 3), ('1234567' + E + '[7Gx', 7, 3), ('1234567' + E + '[1mx', 7, 3),
    ('1234567', 7, 3), ('123456日', 7, 3), ('12345日', 7, 3), ('12345日x', 7, 3), ('1234567' + E + '[?7lx', 7, 3),
    # Scroll regions.
    (ROWS4 + E + '[2;3rX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[3;1H\nX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[4;1H\nX', 7, 4),
    (ROWS4 + E + '[2;3r' + E + '[2S', 7, 4), (ROWS4 + E + '[2;3r' + E + '[1;1H' + E + '[L', 7, 4), (ROWS4 + E + '[3;2rX', 7, 4),
    (ROWS4 + E + '[2;2rX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[2;1H' + E + 'MX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[1;1H' + E + 'MX', 7, 4),
    (ROWS4 + E + '[2;3r' + E + '[4;1H' + E + '[3AX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[1;1H' + E + '[9BX', 7, 4),
    (ROWS4 + E + '[2;3r' + E + '[3;1H' + E + '[2T', 7, 4), (ROWS4 + E + '[2;9rX', 7, 4), (ROWS4 + E + '[0;0rX', 7, 4),
    (ROWS4 + E + '[2;3r' + E + '[3;1H' + E + 'DX', 7, 4), (ROWS4 + E + '[2;3r' + E + '[2;1H' + E + '[5M', 7, 4),
    (ROWS4 + E + '[2;3r' + E + '[?1049hX' + E + '[4;1H\nY' + E + '[?1049l' + E + '[3;1H\nZ', 7, 4),
    # Wide characters cut by an overwrite, an insert, a delete or an erase.
    ('日本' + E + '[1;2HX', 7, 3), ('日本' + E + '[1;3HX', 7, 3), ('a日本' + E + '[1;1H' + E + '[@', 7, 3), ('a日本' + E + '[1;2H' + E + '[P', 7, 3),
    ('日本' + E + '[1;2H' + E + '[X', 7, 3), ('日本x' + E + '[1;2H' + E + '[K', 7, 3), ('12345日' + E + '[1;1H' + E + '[@', 7, 3), ('ab日' + E + '[1;3H' + E + '[2P', 7, 3),
    # Cursor moves and erases at the edges.
    ('abc' + E + '[200Dx', 7, 3), ('abc' + E + '[0Gx', 7, 3), (E + '[0dx', 7, 3), ('abcdef' + E + '[1;3H' + E + '[1J', 7, 3),
    ('abcdef' + E + '[1;3H' + E + '[1K', 7, 3), ('abc' + E + 'cx', 7, 3), ('123' + E + '[1;1H' + E + '[2 qx', 7, 3),
    # The alternate buffer: each starts blank and keeps its own saved cursor.
    ('abc' + E + '[?1049hx' + E + '[?1049ly', 7, 3), ('abc' + E + '[?47hx' + E + '[?47ly', 7, 3), ('abc' + E + '[?1047hx' + E + '[?1047ly', 7, 3),
    (E + '[?1049hx' + E + '[?1049hy', 7, 3), ('ab' + E + '[?1049l' + 'x', 7, 3), ('a\nb' + E + '7' + E + '[?47h' + E + '[1;5H' + E + '8x', 7, 3),
    ('a' + E + '[?47hb' + E + '[?47hc' + E + '[?47l' + E + '[?47hd', 7, 3),
    # Autowrap off.
    (E + '[?7l123456789', 7, 3), (E + '[?7l123456日', 7, 3),
]

streams = [{'cols': c, 'rows': r, 'input': text} for text, c, r in TARGETED]
for i in range(400):
    cols, rows = random.choice([(7, 3), (20, 6), (40, 10), (80, 24)])
    # With autowrap off, xterm.js lets a wide character that does not fit leave half of another
    # behind; the screen does not copy that, so those cases keep to narrow text.
    nowrap = i % 4 == 0
    words = NARROW if nowrap else NARROW + WIDE
    text = ''.join(piece(cols, rows, words, nowrap) for _ in range(random.randint(5, 100)))
    streams.append({'cols': cols, 'rows': rows, 'input': text})

# The size each capture was recorded at.
CAPTURES = [('agy-permission.bin', 120, 32), ('claude-prompts.bin', 120, 34)]
fixtures = []
here = os.path.dirname(os.path.abspath(__file__))
for name, cols, rows in CAPTURES:
    with open(os.path.join(here, '..', name), 'rb') as f:
        data = f.read()
    cuts = list(range(250, len(data), 250)) + [len(data)]
    fixtures.append({'name': name, 'cols': cols, 'rows': rows, 'b64': base64.b64encode(data).decode(), 'cuts': cuts})

with open(sys.argv[1], 'w', encoding='utf-8') as f:
    json.dump({'streams': streams, 'fixtures': fixtures}, f, ensure_ascii=False)
