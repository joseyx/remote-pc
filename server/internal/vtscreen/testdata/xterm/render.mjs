// Renders cases.json (from gen.py) with the Cockpit's own xterm.js and writes golden.json: for each
// case, every row's text, the cursor and the buffer in use, which is what TestMatchesXtermJS
// compares. It also writes xterm.js's parser table and the width it gives every code point.
//
// Usage: node render.mjs cases.json golden.json
//
// xterm.js runs headless here: parsing needs no page. It takes Node for a browser when `navigator`
// is defined, as it is since Node 21, so that is hidden first.
import { readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

Object.defineProperty(globalThis, 'navigator', { value: undefined, configurable: true });
globalThis.self = globalThis;
const require = createRequire(import.meta.url);
const { Terminal } = require(fileURLToPath(new URL('../../../web/static/xterm.js', import.meta.url)));

// As web/static/js/terminal.js creates the Cockpit's terminals, with the default scrollback.
const terminal = (cols, rows) => new Terminal({ cols, rows, windowsMode: true, logLevel: 'off' });

// A handler that throws ends the write without its callback: the error rejects instead.
let fail = null;
process.on('uncaughtException', (e) => fail?.(e));
const write = (t, data) => new Promise((resolve, reject) => {
  fail = reject;
  t.write(data, resolve);
});

function snapshot(t, rows) {
  const buf = t.buffer.active;
  const lines = [];
  for (let y = 0; y < rows; y++) lines.push(buf.getLine(buf.baseY + y).translateToString(true));
  return { lines, x: buf.cursorX, y: buf.cursorY, alt: buf.type === 'alternate' };
}
const bytes = (b64) => new Uint8Array(Buffer.from(b64, 'base64'));

// A stream is text, or raw bytes in b64 for output that is not valid UTF-8.
async function renderStream(c) {
  const t = terminal(c.cols, c.rows);
  try {
    await write(t, c.b64 !== undefined ? bytes(c.b64) : c.input);
    return { ...c, ...snapshot(t, c.rows) };
  } catch (e) {
    // xterm.js threw and dropped the rest of the write; the screen goes on instead.
    console.error(`skipped (xterm.js: ${e.message}): ${JSON.stringify(c.input ?? c.b64)}`);
    return null;
  } finally {
    t.dispose();
  }
}

// A capture is written up to each cut in turn, and snapshotted at each.
async function renderFixture(f) {
  const data = bytes(f.b64);
  const t = terminal(f.cols, f.rows);
  const cuts = [];
  let from = 0;
  for (const upto of f.cuts) {
    await write(t, data.slice(from, upto));
    from = upto;
    cuts.push({ upto, ...snapshot(t, f.rows) });
  }
  t.dispose();
  return { name: f.name, cols: f.cols, rows: f.rows, cuts };
}

// The width xterm.js gives every code point, as runs of equal width: [first, last, width].
function widths() {
  const t = terminal(10, 1);
  const u = t._core.unicodeService;
  const runs = [];
  for (let cp = 0; cp <= 0x10ffff; cp++) {
    const w = u.wcwidth(cp);
    const last = runs[runs.length - 1];
    if (last && last[2] === w) last[1] = cp;
    else runs.push([cp, cp, w]);
  }
  t.dispose();
  return runs;
}

function transitions() {
  const t = terminal(10, 1);
  const table = Buffer.from(t._core._inputHandler._parser._transitions.table).toString('base64');
  t.dispose();
  return table;
}

const cases = JSON.parse(readFileSync(process.argv[2], 'utf8'));
const streams = [];
for (const c of cases.streams) {
  const r = await renderStream(c);
  if (r) streams.push(r);
}
const fixtures = [];
for (const f of cases.fixtures) fixtures.push(await renderFixture(f));
writeFileSync(process.argv[3], JSON.stringify({ streams, fixtures, widths: widths(), transitions: transitions() }));
console.error(`${streams.length} of ${cases.streams.length} streams, ${fixtures.length} captures`);
