import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  buildContract,
  checkContract,
  generateStarters,
  REPO_ROOT
} from '../scripts/theme-contract.mjs';
import {
  decodeCssEscapes,
  parseCssColor,
  validateThemeCss
} from '../scripts/theme-check.mjs';
import {
  generateSyntheticPng,
  generateSyntheticWav,
  generateWaveformPeaks
} from './browser/themeFixture.mjs';
import {
  ESSENTIAL_THEME_STARTER,
  FULL_THEME_STARTER,
  THEME_CONTRACT_VERSION
} from '../src/lib/themeStarters.ts';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const CONTRACT_SCRIPT = path.resolve(__dirname, '../scripts/theme-contract.mjs');
const CHECK_SCRIPT = path.resolve(__dirname, '../scripts/theme-check.mjs');

test('theme-contract.mjs extracts tokens, overrides, and Svelte parts dynamically and --check passes', () => {
  const contract = buildContract();
  assert.equal(contract.contractVersion, THEME_CONTRACT_VERSION);
  assert.ok(contract.tokens.length >= 111, `expected >= 111 public tokens, got ${contract.tokens.length}`);
  assert.ok(contract.optionalOverrides.length >= 5, 'expected >= 5 optional --wzyrm-* overrides');
  assert.ok(contract.parts.length >= 51, `expected >= 51 data-wzyrm-part hooks, got ${contract.parts.length}`);

  // Every token must carry defaults for all 5 built-in themes
  for (const tok of contract.tokens) {
    for (const theme of ['light', 'paper', 'mono', 'dark', 'charcoal']) {
      assert.ok(typeof tok.defaults[theme] === 'string' && tok.defaults[theme].length > 0, `${tok.name}.${theme}`);
    }
  }

  // Verify shared dark-family overrides (--tint-amber-ink) actually resolve dark values, not light
  const amberInk = contract.tokens.find((t) => t.name === '--tint-amber-ink');
  assert.ok(amberInk, '--tint-amber-ink present');
  assert.notEqual(amberInk.defaults.light, amberInk.defaults.dark, 'dark tint ink should differ from light');

  // Verify checkContract matches generated files on disk
  const status = checkContract();
  assert.equal(status.ok, true, `Contract drift detected:\n${status.diffs.join('\n')}`);

  // CLI --check mode exits 0
  const stdout = execFileSync(process.execPath, [CONTRACT_SCRIPT, '--check'], {
    cwd: REPO_ROOT,
    encoding: 'utf8'
  });
  assert.match(stdout, /Theme contract up to date/);
});

test('generated ESSENTIAL_THEME_STARTER and FULL_THEME_STARTER pass strict validation with 0 errors and 0 warnings', () => {
  const contract = buildContract();
  const generated = generateStarters(contract);
  assert.equal(ESSENTIAL_THEME_STARTER, generated.essentialCss);
  assert.equal(FULL_THEME_STARTER, generated.fullCss);

  for (const [name, css] of [
    ['essential-starter.css', ESSENTIAL_THEME_STARTER],
    ['full-starter.css', FULL_THEME_STARTER]
  ]) {
    const res = validateThemeCss(css, { file: name, strict: true, contract });
    assert.equal(res.ok, true, `${name} failed strict check: ${JSON.stringify(res.errors, null, 2)}`);
    assert.equal(res.warnings.length, 0, `${name} emitted warnings: ${JSON.stringify(res.warnings, null, 2)}`);
    assert.equal(res.summary.contrastFailed, 0, `${name} had contrast failures`);
    assert.ok(res.summary.contrastTotal >= 100, `expected >= 100 contrast checks, got ${res.summary.contrastTotal}`);
  }
});

test('all five built-in palettes pass the composited WCAG AA contrast matrix', () => {
  const contract = buildContract();
  for (const builtin of contract.builtins) {
    const appearance = builtin === 'dark' || builtin === 'charcoal' ? 'dark' : 'light';
    const decls = contract.tokens
      .filter((t) => !t.protected)
      .map((t) => `  ${t.name}: ${t.defaults[builtin]};`)
      .join('\n');
    const css = `/* @wzyrm-theme\n * name: Builtin ${builtin}\n * appearance: ${appearance}\n */\n:root {\n${decls}\n}\n`;
    const res = validateThemeCss(css, { file: `${builtin}.css`, strict: true, contract });
    assert.equal(res.ok, true, `builtin ${builtin} failed: ${JSON.stringify(res.errors, null, 2)}`);
  }
});

test('theme-check allows author-private variables (--my-*) and safe static inline data URLs', () => {
  const css = `/* @wzyrm-theme
 * name: Paper Custom
 * author: @tester
 * appearance: light
 * description: Uses author-private variables and static SVG grain
 * swatches: #f6f4ee, #ffffff, #1d4ed8, #1c1917
 */
:root {
  --my-paper-tint: #f6f4ee;
  --theme-accent-base: #1d4ed8;
  --bg-frame: var(--my-paper-tint);
  --bg-sidebar: #f2efe7;
  --accent: var(--theme-accent-base);
}
[data-wzyrm-part="rail"] {
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='4' height='4'%3E%3Crect width='1' height='1' fill='%23000' fill-opacity='0.03'/%3E%3C/svg%3E");
}
`;
  const res = validateThemeCss(css, { file: 'author-private.css', strict: true });
  assert.equal(res.ok, true, `Unexpected errors: ${JSON.stringify(res.errors, null, 2)}`);
});

test('theme-check catches contrast regressions (including v0.4.22 starter --bg-selected failure and QR inversion)', () => {
  const badSelected = `/* @wzyrm-theme
 * name: Low Contrast Selected
 * appearance: light
 */
:root {
  --bg-selected: #dde5ef;
}
`;
  const r1 = validateThemeCss(badSelected, { file: 'bad-selected.css' });
  assert.equal(r1.ok, false);
  assert.ok(
    r1.errors.some((e) => e.code === 'contrast.text' && e.foreground === '--ink-muted' && e.background === '--bg-selected' && e.actual < 4.5),
    `Expected --ink-muted on --bg-selected failure, got: ${JSON.stringify(r1.errors)}`
  );

  const contract = buildContract();
  if (contract.tokens.some((t) => t.name === '--qr-ground')) {
    const badQr = `/* @wzyrm-theme
 * name: Inverted QR
 * appearance: dark
 */
:root {
  --qr-ground: #18181b;
  --qr-ink: #ffffff;
}
`;
    const r2 = validateThemeCss(badQr, { file: 'bad-qr.css', contract });
    assert.equal(r2.ok, false);
    assert.ok(r2.errors.some((e) => e.code === 'contrast.qr_inverted'));
  }

  // Compound :root and html qualifiers must not bypass contrast checks
  for (const sel of [
    ':root[data-theme="dark"][data-custom-theme="compound"]',
    'html.dark[data-custom-theme="compound"]'
  ]) {
    const compoundBad = `/* @wzyrm-theme
 * name: Compound Selector Bad Contrast
 * appearance: dark
 */
${sel} {
  --bg-canvas: #ffffff;
  --ink-primary: #eeeeee;
}
`;
    const rComp = validateThemeCss(compoundBad, { file: 'compound.css', contract });
    assert.equal(rComp.ok, false, `${sel} must fail contrast check`);
    assert.ok(
      rComp.errors.some((e) => e.code === 'contrast.text' && e.foreground === '--ink-primary' && e.background === '--bg-canvas'),
      `expected --ink-primary on --bg-canvas contrast failure for ${sel}`
    );
  }
});

test('theme-check detects typo tokens with Levenshtein suggestions, unresolved vars, and cycles', () => {
  const broken = `/* @wzyrm-theme
 * name: Typo Theme
 * appearance: light
 */
:root {
  --bg-canavs: #ffffff;
  --ink-primry: #111111;
  --accent: var(--acccent-missing);
  --my-a: var(--my-b);
  --my-b: var(--my-a);
}
`;
  const res = validateThemeCss(broken, { file: 'typos.css' });
  assert.equal(res.ok, false);

  const canvasErr = res.errors.find((e) => e.code === 'token.unknown' && e.token === '--bg-canavs');
  assert.ok(canvasErr, 'expected unknown token error for --bg-canavs');
  assert.match(canvasErr.suggestion || canvasErr.message, /--bg-canvas/);

  const inkErr = res.errors.find((e) => e.code === 'token.unknown' && e.token === '--ink-primry');
  assert.ok(inkErr, 'expected unknown token error for --ink-primry');
  assert.match(inkErr.suggestion || inkErr.message, /--ink-primary/);

  assert.ok(res.errors.some((e) => e.code === 'token.unresolved_var' && e.token === '--acccent-missing'));
  assert.ok(res.errors.some((e) => e.code === 'token.cycle'));
});

test('theme-check enforces offline resource policy including CSS backslash escapes and unsafe SVG', () => {
  assert.equal(decodeCssEscapes('u\\72l(https://evil.test)'), 'url(https://evil.test)');

  const svgWithImportB64 = Buffer.from(
    '<svg xmlns="http://www.w3.org/2000/svg"><style>@import url(https://evil.test/a.css);</style></svg>',
    'utf8'
  ).toString('base64');

  const css = String.raw`/* @wzyrm-theme
 * name: Network Exfil
 * appearance: light
 */
@IMPORT "https://evil.example/font.css";
:root {
  --my-bg: u\72l(https://evil.example/pixel.png);
  --my-set: image-set("https://evil.example/hero.webp" 1x);
  --my-js: url(javascript:alert(1));
  --my-svg: url("data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>");
  --my-html: url("data:text/html,<h1>x</h1>");
}
`;
  const res = validateThemeCss(css, { file: 'policy.css' });
  assert.equal(res.ok, false);
  const codes = new Set(res.errors.map((e) => e.code));
  assert.ok(codes.has('policy.import'), 'must reject @IMPORT');
  assert.ok(codes.has('policy.external_url'), 'must reject escaped external url() and image-set()');
  assert.ok(codes.has('policy.unsafe_scheme'), 'must reject javascript:');
  assert.ok(codes.has('policy.unsafe_svg'), 'must reject inline SVG <script>');
  assert.ok(codes.has('policy.unsafe_data_url'), 'must reject data:text/html');

  // Parity with wzyrmd portable profile: base64 SVG @import, data:font/woff2, and relative URLs must all error
  const svgImportRes = validateThemeCss(
    `/* @wzyrm-theme\n * name: SvgImport\n * appearance: light\n */\n[data-wzyrm-part="rail"] { background-image: url("data:image/svg+xml;base64,${svgWithImportB64}"); }\n`,
    { file: 'svg-import.css' }
  );
  assert.equal(svgImportRes.ok, false);
  assert.ok(svgImportRes.errors.some((e) => e.code === 'policy.unsafe_svg'));

  const fontDataRes = validateThemeCss(
    `/* @wzyrm-theme\n * name: FontData\n * appearance: light\n */\n@font-face { font-family: X; src: url("data:font/woff2;base64,AAAA"); }\n`,
    { file: 'font-data.css' }
  );
  assert.equal(fontDataRes.ok, false);
  assert.ok(fontDataRes.errors.some((e) => e.code === 'policy.unsafe_data_url'));

  const relUrlRes = validateThemeCss(
    `/* @wzyrm-theme\n * name: RelUrl\n * appearance: light\n */\n[data-wzyrm-part="rail"] { background-image: url(/foo.png); }\n`,
    { file: 'rel-url.css' }
  );
  assert.equal(relUrlRes.ok, false);
  assert.ok(relUrlRes.errors.some((e) => e.code === 'policy.external_url'));
});

test('theme-check blocks hidden or unclickable critical surfaces and focus removal', () => {
  const hostile = `/* @wzyrm-theme
 * name: Hostile Hide
 * appearance: light
 */
[data-wzyrm-part="modal"] { display: none; }
[data-wzyrm-part="rail"] { pointer-events: none; }
[data-wzyrm-part="composer"] { visibility: hidden; }
[data-wzyrm-part="quick-find"] { opacity: 0; }
body { height: 0; }
:focus-visible { outline: none !important; }
`;
  const res = validateThemeCss(hostile, { file: 'hostile.css' });
  assert.equal(res.ok, false);
  const codes = new Set(res.errors.map((e) => e.code));
  assert.ok(codes.has('safety.hidden_control'));
  assert.ok(codes.has('safety.unclickable_control'));
  assert.ok(codes.has('safety.collapsed_control'));
  assert.ok(codes.has('a11y.focus_removed'));
});

test('theme-check reports syntax errors, invalid UTF-8, size overflow, and perf/selector warnings', () => {
  // Invalid UTF-8
  const badUtf8 = validateThemeCss(Buffer.from([0xff, 0xfe, 0x20]), { file: 'bad.css' });
  assert.equal(badUtf8.ok, false);
  assert.ok(badUtf8.errors.some((e) => e.code === 'format.utf8'));

  // Oversized (> 524,288 bytes)
  const huge = '/* @wzyrm-theme\n * name: Huge\n * appearance: light\n */\n' + '/* ' + 'a'.repeat(530000) + ' */\n';
  const hugeRes = validateThemeCss(huge, { file: 'huge.css' });
  assert.equal(hugeRes.ok, false);
  assert.ok(hugeRes.errors.some((e) => e.code === 'format.size'));

  // Broken CSS syntax with line/col
  const brokenCss = '/* @wzyrm-theme\n * name: Broken\n * appearance: light\n */\n:root {\n  --bg-canvas: #ffffff;\n';
  const synRes = validateThemeCss(brokenCss, { file: 'broken.css' });
  assert.equal(synRes.ok, false);
  const synErr = synRes.errors.find((e) => e.code === 'syntax.parse');
  assert.ok(synErr && synErr.line >= 1, 'syntax error should report line');

  // Perf anti-patterns & Svelte hash warnings
  const sloppy = `/* @wzyrm-theme
 * name: Sloppy
 * appearance: light
 */
.svelte-a1b2c3 [data-wzyrm-part="card"] {
  transition: all 200ms ease;
  animation: pulse 1s infinite;
  backdrop-filter: blur(12px);
}
[data-wzyrm-part="modalx"] { border-radius: 8px; }
`;
  const sloppyRes = validateThemeCss(sloppy, { file: 'sloppy.css' });
  const warnCodes = new Set(sloppyRes.warnings.map((w) => w.code));
  assert.ok(warnCodes.has('perf.transition_all'));
  assert.ok(warnCodes.has('perf.infinite_animation'));
  assert.ok(warnCodes.has('perf.backdrop_filter_list'));
  assert.ok(warnCodes.has('selector.svelte_hash'));
  assert.ok(warnCodes.has('selector.unknown_part'));

  // Strict promotes warnings to errors
  const strictSloppy = validateThemeCss(sloppy, { file: 'sloppy.css', strict: true });
  assert.equal(strictSloppy.ok, false);
  assert.ok(strictSloppy.errors.length >= 5);
});

test('theme-check CLI supports --json and exits non-zero on invalid files', () => {
  const dir = mkdtempSync(path.join(tmpdir(), 'wzyrm-theme-check-'));
  try {
    const goodPath = path.join(dir, 'good.css');
    const badPath = path.join(dir, 'bad.css');
    writeFileSync(goodPath, ESSENTIAL_THEME_STARTER, 'utf8');
    writeFileSync(badPath, ':root { --bg-canavs: #fff; }\n', 'utf8');

    const goodOut = execFileSync(process.execPath, [CHECK_SCRIPT, goodPath, '--json', '--strict'], {
      cwd: REPO_ROOT,
      encoding: 'utf8'
    });
    const parsedGood = JSON.parse(goodOut);
    assert.equal(parsedGood.ok, true);
    assert.equal(parsedGood.summary.errors, 0);

    let failedStatus = 0;
    let badOut = '';
    try {
      execFileSync(process.execPath, [CHECK_SCRIPT, badPath, '--json'], {
        cwd: REPO_ROOT,
        encoding: 'utf8'
      });
    } catch (err) {
      failedStatus = err.status;
      badOut = err.stdout;
    }
    assert.equal(failedStatus, 1);
    const parsedBad = JSON.parse(badOut);
    assert.equal(parsedBad.ok, false);
    assert.ok(parsedBad.errors.some((e) => e.code === 'header.missing'));
    assert.ok(parsedBad.errors.some((e) => e.code === 'token.unknown'));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('parseCssColor handles hex, rgb, hsl, oklch, oklab, and color-mix accurately', () => {
  const hex = parseCssColor('#2b4bf2');
  assert.deepEqual(hex, { r: 43, g: 75, b: 242, a: 1 });

  const modernRgb = parseCssColor('rgb(0 0 0 / 24%)');
  assert.ok(modernRgb && modernRgb.r === 0 && Math.abs(modernRgb.a - 0.24) < 0.001);

  const hsl = parseCssColor('hsl(120 100% 25%)');
  assert.ok(hsl && hsl.r === 0 && Math.round(hsl.g) === 128 && hsl.b === 0);

  const oklch = parseCssColor('oklch(0.98 0 0)');
  assert.ok(oklch && oklch.r > 240 && oklch.g > 240 && oklch.b > 240);

  const mix = parseCssColor('color-mix(in srgb, #ffffff 50%, #000000)');
  assert.ok(mix && Math.abs(mix.r - 127.5) < 1 && Math.abs(mix.g - 127.5) < 1);
});

test('themeFixture synthetic PNG, WAV, and waveform generators produce valid deterministic buffers', () => {
  const png = generateSyntheticPng(16, 12, () => [120, 80, 200]);
  assert.deepEqual([...png.subarray(0, 8)], [137, 80, 78, 71, 13, 10, 26, 10]);
  assert.equal(png.readUInt32BE(16), 16);
  assert.equal(png.readUInt32BE(20), 12);

  const wav = generateSyntheticWav(0.5, 440, 24000);
  assert.equal(wav.subarray(0, 4).toString('ascii'), 'RIFF');
  assert.equal(wav.subarray(8, 12).toString('ascii'), 'WAVE');
  assert.equal(wav.length, 44 + 0.5 * 24000 * 2);

  const peaks = generateWaveformPeaks(2, 64);
  assert.equal(peaks.length, 64);
  assert.ok(peaks.every((p) => p >= 0.08 && p <= 0.98));
});

test('theme-check permits pointer-events: none on decorative pseudo-elements but blocks it on real surfaces', () => {
  const decorative = `/* @wzyrm-theme
 * name: Decorative Header
 * appearance: light
 * swatches: #f4f4f6, #ffffff, #2b4bf2
 */
:is([data-wzyrm-part="header"], [data-wzyrm-part="rail"])::before,
[data-wzyrm-part="header"]:after {
  content: '';
  pointer-events: none;
}
`;
  const okRes = validateThemeCss(decorative, { file: 'decorative.css', strict: true });
  assert.equal(okRes.ok, true, `unexpected errors: ${JSON.stringify(okRes.errors)}`);

  const hostile = `/* @wzyrm-theme
 * name: Hostile Header
 * appearance: light
 * swatches: #f4f4f6, #ffffff, #2b4bf2
 */
:is([data-wzyrm-part="header"]::before, [data-wzyrm-part="header"]) {
  pointer-events: none;
}
`;
  const badRes = validateThemeCss(hostile, { file: 'hostile.css' });
  assert.equal(badRes.ok, false);
  assert.ok(badRes.errors.some((e) => e.code === 'safety.unclickable_control'));
});
