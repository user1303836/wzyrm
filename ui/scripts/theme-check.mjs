#!/usr/bin/env node
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { CONTRACT_JSON_PATH, ROW_TINT_HUES, loadPostcss } from './theme-contract.mjs';

const NAMED_COLORS = {
  transparent: [0, 0, 0, 0],
  black: [0, 0, 0, 1],
  white: [255, 255, 255, 1],
  red: [255, 0, 0, 1],
  green: [0, 128, 0, 1],
  blue: [0, 0, 255, 1],
  yellow: [255, 255, 0, 1],
  cyan: [0, 255, 255, 1],
  magenta: [255, 0, 255, 1],
  gray: [128, 128, 128, 1],
  grey: [128, 128, 128, 1],
  silver: [192, 192, 192, 1],
  maroon: [128, 0, 0, 1],
  olive: [128, 128, 0, 1],
  lime: [0, 255, 0, 1],
  aqua: [0, 255, 255, 1],
  teal: [0, 128, 128, 1],
  navy: [0, 0, 128, 1],
  fuchsia: [255, 0, 255, 1],
  purple: [128, 0, 128, 1],
  orange: [255, 165, 0, 1],
  ivory: [255, 255, 240, 1],
  beige: [245, 245, 220, 1],
  linen: [250, 240, 230, 1],
  cornsilk: [255, 248, 220, 1],
  whitesmoke: [245, 245, 245, 1],
  gainsboro: [220, 220, 220, 1],
  lightgray: [211, 211, 211, 1],
  darkgray: [169, 169, 169, 1],
  dimgray: [105, 105, 105, 1],
  slategray: [112, 128, 144, 1],
  darkslategray: [47, 79, 79, 1],
  rebeccapurple: [102, 51, 153, 1],
  gold: [255, 215, 0, 1],
  coral: [255, 127, 80, 1],
  crimson: [220, 20, 60, 1],
  indigo: [75, 0, 130, 1],
  amber: [255, 191, 0, 1]
};

const WZYRM_TOKEN_PREFIXES = [
  '--bg-', '--ink-', '--border-', '--accent', '--action-', '--status-', '--syntax-',
  '--media-', '--wave-', '--sample-', '--shadow-', '--scrollbar-', '--tint-', '--sg-',
  '--qr-', '--font-', '--radius-', '--rule-', '--control-', '--focus-', '--titlebar-',
  '--utility-', '--brand-', '--popover-', '--selection-', '--marquee-', '--thumbnail-',
  '--favicon-', '--figure-', '--crop-', '--wzyrm-'
];

const CRITICAL_PART_NAMES = new Set([
  'modal', 'rail', 'header', 'composer', 'quick-find', 'status-strip'
]);

const CRITICAL_TAG_TARGETS = new Set(['html', 'body', '#app', 'main', 'dialog', '*']);

const HIGH_CARDINALITY_PARTS = new Set([
  'card', 'feed', 'contact-sheet', 'media-tile', 'semantic-grid', 'semantic-cell',
  'files-list', 'audio-browser', 'search-result', 'channel-row', 'thread-row'
]);

export function loadContract(contractPath = CONTRACT_JSON_PATH) {
  return JSON.parse(fs.readFileSync(contractPath, 'utf8'));
}

export function decodeCssEscapes(input) {
  return input.replace(/\\([0-9a-fA-F]{1,6})[ \t\r\n\f]?|\\([^\r\n\f0-9a-fA-F])/g, (_, hex, ch) => {
    if (ch !== undefined) return ch;
    const cp = parseInt(hex, 16);
    if (!Number.isFinite(cp) || cp === 0 || cp > 0x10ffff || (cp >= 0xd800 && cp <= 0xdfff)) {
      return '\uFFFD';
    }
    return String.fromCodePoint(cp);
  });
}

function stripCssComments(input) {
  return input.replace(/\/\*[\s\S]*?\*\//g, '');
}

export function levenshtein(a, b) {
  if (a === b) return 0;
  if (a.length === 0) return b.length;
  if (b.length === 0) return a.length;
  const prev = new Array(b.length + 1);
  const curr = new Array(b.length + 1);
  for (let j = 0; j <= b.length; j++) prev[j] = j;
  for (let i = 1; i <= a.length; i++) {
    curr[0] = i;
    for (let j = 1; j <= b.length; j++) {
      const cost = a[i - 1] === b[j - 1] ? 0 : 1;
      curr[j] = Math.min(prev[j] + 1, curr[j - 1] + 1, prev[j - 1] + cost);
    }
    for (let j = 0; j <= b.length; j++) prev[j] = curr[j];
  }
  return prev[b.length];
}

function closestMatch(target, candidates, maxDist = 3) {
  let best = null;
  let bestDist = Infinity;
  for (const cand of candidates) {
    const d = levenshtein(target, cand);
    if (d < bestDist) {
      bestDist = d;
      best = cand;
    }
  }
  return bestDist <= maxDist ? { name: best, distance: bestDist } : null;
}

export function parseHeader(cssText, headerBytes = 4096) {
  const buf = Buffer.from(cssText, 'utf8');
  const head = buf.subarray(0, headerBytes).toString('utf8');
  const diagnostics = [];
  const meta = { found: false, appearance: 'light', swatches: [] };

  let idx = 0;
  while (idx < head.length) {
    const start = head.indexOf('/*', idx);
    if (start === -1) break;
    const end = head.indexOf('*/', start + 2);
    if (end === -1) {
      const slice = head.slice(start);
      if (slice.includes('@wzyrm-theme')) {
        diagnostics.push({
          severity: 'error',
          code: 'header.unclosed',
          line: head.slice(0, start).split('\n').length,
          message: 'Unclosed /* @wzyrm-theme ... */ header comment.'
        });
      }
      break;
    }
    const comment = head.slice(start + 2, end);
    if (comment.includes('@wzyrm-theme')) {
      meta.found = true;
      const baseLine = head.slice(0, start).split('\n').length;
      const seenKeys = new Set();
      const lines = comment.split(/\r?\n/);
      for (let i = 0; i < lines.length; i++) {
        const cleaned = lines[i].replace(/^\s*\*?\s*/, '').trim();
        if (!cleaned || cleaned.startsWith('@wzyrm-theme')) continue;
        const colon = cleaned.indexOf(':');
        if (colon === -1) continue;
        const key = cleaned.slice(0, colon).trim().toLowerCase();
        const val = cleaned.slice(colon + 1).trim();
        const lineNum = baseLine + i;

        if (seenKeys.has(key)) {
          diagnostics.push({
            severity: 'warning',
            code: 'header.duplicate_key',
            line: lineNum,
            message: `Duplicate @wzyrm-theme header key "${key}".`
          });
        }
        seenKeys.add(key);

        if (key === 'name') {
          meta.name = val;
          if ([...val].length > 80) {
            diagnostics.push({ severity: 'warning', code: 'header.field_length', line: lineNum, message: 'Header "name" exceeds 80 characters and will be truncated.' });
          }
        } else if (key === 'author') {
          meta.author = val;
          if ([...val].length > 80) {
            diagnostics.push({ severity: 'warning', code: 'header.field_length', line: lineNum, message: 'Header "author" exceeds 80 characters and will be truncated.' });
          }
        } else if (key === 'description') {
          meta.description = val;
          if ([...val].length > 200) {
            diagnostics.push({ severity: 'warning', code: 'header.field_length', line: lineNum, message: 'Header "description" exceeds 200 characters and will be truncated.' });
          }
        } else if (key === 'appearance') {
          const norm = val.toLowerCase();
          if (norm !== 'light' && norm !== 'dark') {
            diagnostics.push({
              severity: 'error',
              code: 'header.invalid_appearance',
              line: lineNum,
              message: `Header "appearance" must be "light" or "dark", got "${val}".`
            });
          } else {
            meta.appearance = norm;
          }
        } else if (key === 'swatches') {
          const items = val.split(',').map((s) => s.trim()).filter(Boolean);
          if (items.length > 4) {
            diagnostics.push({
              severity: 'warning',
              code: 'header.too_many_swatches',
              line: lineNum,
              message: `Header "swatches" lists ${items.length} colors; at most 4 are displayed.`
            });
          }
          for (const sw of items) {
            if (!/^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.test(sw)) {
              diagnostics.push({
                severity: 'error',
                code: 'header.invalid_swatch',
                line: lineNum,
                message: `Invalid header swatch "${sw}". Use #RGB or #RRGGBB hex.`
              });
            } else if (meta.swatches.length < 4) {
              meta.swatches.push(sw);
            }
          }
        } else {
          diagnostics.push({
            severity: 'warning',
            code: 'header.unknown_key',
            line: lineNum,
            message: `Unknown @wzyrm-theme header key "${key}".`
          });
        }
      }

      if (!meta.name) {
        diagnostics.push({
          severity: 'warning',
          code: 'header.missing_name',
          line: baseLine,
          message: '@wzyrm-theme header is missing a "name:" field.'
        });
      }
      break;
    }
    idx = end + 2;
  }

  if (!meta.found && !diagnostics.some((d) => d.code === 'header.unclosed')) {
    diagnostics.push({
      severity: 'error',
      code: 'header.missing',
      line: 1,
      message: `Missing /* @wzyrm-theme ... */ metadata header within the first ${headerBytes} bytes.`
    });
  }

  return { meta, diagnostics };
}

// --- Color Parsing, Mixing, Compositing, and WCAG Contrast ---

function clamp01(v) {
  return v < 0 ? 0 : v > 1 ? 1 : v;
}

function clamp255(v) {
  return v < 0 ? 0 : v > 255 ? 255 : v;
}

function parseAlpha(raw) {
  if (raw === undefined || raw === null || raw === '') return 1;
  const s = raw.trim();
  if (s.endsWith('%')) return clamp01(parseFloat(s) / 100);
  const n = parseFloat(s);
  return Number.isFinite(n) ? clamp01(n) : NaN;
}

function parseRgbChannel(raw) {
  const s = raw.trim();
  if (s.endsWith('%')) return clamp255((parseFloat(s) / 100) * 255);
  const n = parseFloat(s);
  return Number.isFinite(n) ? clamp255(n) : NaN;
}

function parseAngleDeg(raw) {
  const s = raw.trim().toLowerCase();
  if (s.endsWith('deg')) return parseFloat(s);
  if (s.endsWith('turn')) return parseFloat(s) * 360;
  if (s.endsWith('rad')) return (parseFloat(s) * 180) / Math.PI;
  if (s.endsWith('grad')) return parseFloat(s) * 0.9;
  return parseFloat(s);
}

function hslToRgb(h, s, l) {
  h = ((h % 360) + 360) % 360;
  const c = (1 - Math.abs(2 * l - 1)) * s;
  const x = c * (1 - Math.abs(((h / 60) % 2) - 1));
  const m = l - c / 2;
  let r1 = 0, g1 = 0, b1 = 0;
  if (h < 60) [r1, g1, b1] = [c, x, 0];
  else if (h < 120) [r1, g1, b1] = [x, c, 0];
  else if (h < 180) [r1, g1, b1] = [0, c, x];
  else if (h < 240) [r1, g1, b1] = [0, x, c];
  else if (h < 300) [r1, g1, b1] = [x, 0, c];
  else [r1, g1, b1] = [c, 0, x];
  return [clamp255((r1 + m) * 255), clamp255((g1 + m) * 255), clamp255((b1 + m) * 255)];
}

function linearToSrgbByte(c) {
  const v = clamp01(c);
  const s = v <= 0.0031308 ? 12.92 * v : 1.055 * (v ** (1 / 2.4)) - 0.055;
  return clamp255(s * 255);
}

function oklabToRgb(L, a, b) {
  const l_ = L + 0.3963377774 * a + 0.2158037573 * b;
  const m_ = L - 0.1055613458 * a - 0.0638541728 * b;
  const s_ = L - 0.0894841775 * a - 1.2914855480 * b;
  const l = l_ * l_ * l_;
  const m = m_ * m_ * m_;
  const s = s_ * s_ * s_;
  const r = +4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s;
  const g = -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s;
  const bl = -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s;
  return [linearToSrgbByte(r), linearToSrgbByte(g), linearToSrgbByte(bl)];
}

function splitTopLevelCommas(str) {
  const parts = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i < str.length; i++) {
    const ch = str[i];
    if (ch === '(') depth++;
    else if (ch === ')') depth = Math.max(0, depth - 1);
    else if (ch === ',' && depth === 0) {
      parts.push(str.slice(start, i).trim());
      start = i + 1;
    }
  }
  parts.push(str.slice(start).trim());
  return parts;
}

function extractBalancedArgs(str, openIdx) {
  let depth = 0;
  for (let i = openIdx; i < str.length; i++) {
    if (str[i] === '(') depth++;
    else if (str[i] === ')') {
      depth--;
      if (depth === 0) return { inner: str.slice(openIdx + 1, i), endIdx: i };
    }
  }
  return null;
}

export function parseCssColor(raw, resolveVar, depth = 0) {
  if (!raw || depth > 16) return null;
  const s = raw.trim();
  if (!s) return null;
  const lower = s.toLowerCase();

  if (NAMED_COLORS[lower]) {
    const [r, g, b, a] = NAMED_COLORS[lower];
    return { r, g, b, a };
  }

  // var(--name[, fallback])
  if (lower.startsWith('var(') && s.endsWith(')')) {
    const inner = s.slice(4, -1).trim();
    const parts = splitTopLevelCommas(inner);
    const varName = parts[0];
    const resolved = resolveVar?.(varName);
    if (resolved) {
      const c = parseCssColor(resolved, resolveVar, depth + 1);
      if (c) return c;
    }
    if (parts.length > 1) {
      return parseCssColor(parts.slice(1).join(','), resolveVar, depth + 1);
    }
    return null;
  }

  // Hex colors
  if (s.startsWith('#')) {
    const hex = s.slice(1);
    if (/^[0-9a-fA-F]{3}$/.test(hex)) {
      return {
        r: parseInt(hex[0] + hex[0], 16),
        g: parseInt(hex[1] + hex[1], 16),
        b: parseInt(hex[2] + hex[2], 16),
        a: 1
      };
    }
    if (/^[0-9a-fA-F]{4}$/.test(hex)) {
      return {
        r: parseInt(hex[0] + hex[0], 16),
        g: parseInt(hex[1] + hex[1], 16),
        b: parseInt(hex[2] + hex[2], 16),
        a: parseInt(hex[3] + hex[3], 16) / 255
      };
    }
    if (/^[0-9a-fA-F]{6}$/.test(hex)) {
      return {
        r: parseInt(hex.slice(0, 2), 16),
        g: parseInt(hex.slice(2, 4), 16),
        b: parseInt(hex.slice(4, 6), 16),
        a: 1
      };
    }
    if (/^[0-9a-fA-F]{8}$/.test(hex)) {
      return {
        r: parseInt(hex.slice(0, 2), 16),
        g: parseInt(hex.slice(2, 4), 16),
        b: parseInt(hex.slice(4, 6), 16),
        a: parseInt(hex.slice(6, 8), 16) / 255
      };
    }
    return null;
  }

  // rgb() / rgba()
  const rgbMatch = lower.match(/^rgba?\((.+)\)$/);
  if (rgbMatch) {
    const body = rgbMatch[1].trim();
    let channels, alphaStr;
    if (body.includes(',')) {
      const parts = body.split(',').map((p) => p.trim());
      if (parts.length < 3 || parts.length > 4) return null;
      channels = parts.slice(0, 3);
      alphaStr = parts[3];
    } else {
      const [cPart, aPart] = body.split('/').map((p) => p.trim());
      channels = cPart.split(/\s+/);
      if (channels.length !== 3) return null;
      alphaStr = aPart;
    }
    const r = parseRgbChannel(channels[0]);
    const g = parseRgbChannel(channels[1]);
    const b = parseRgbChannel(channels[2]);
    const a = parseAlpha(alphaStr);
    if ([r, g, b, a].some(Number.isNaN)) return null;
    return { r, g, b, a };
  }

  // hsl() / hsla()
  const hslMatch = lower.match(/^hsla?\((.+)\)$/);
  if (hslMatch) {
    const body = hslMatch[1].trim();
    let channels, alphaStr;
    if (body.includes(',')) {
      const parts = body.split(',').map((p) => p.trim());
      if (parts.length < 3 || parts.length > 4) return null;
      channels = parts.slice(0, 3);
      alphaStr = parts[3];
    } else {
      const [cPart, aPart] = body.split('/').map((p) => p.trim());
      channels = cPart.split(/\s+/);
      if (channels.length !== 3) return null;
      alphaStr = aPart;
    }
    const h = parseAngleDeg(channels[0]);
    const sat = clamp01(parseFloat(channels[1]) / 100);
    const lit = clamp01(parseFloat(channels[2]) / 100);
    const a = parseAlpha(alphaStr);
    if ([h, sat, lit, a].some(Number.isNaN)) return null;
    const [r, g, b] = hslToRgb(h, sat, lit);
    return { r, g, b, a };
  }

  // oklch(L C H [/ A])
  const oklchMatch = lower.match(/^oklch\((.+)\)$/);
  if (oklchMatch) {
    const [cPart, aPart] = oklchMatch[1].split('/').map((p) => p.trim());
    const parts = cPart.split(/\s+/);
    if (parts.length !== 3) return null;
    const L = parts[0].endsWith('%') ? parseFloat(parts[0]) / 100 : parseFloat(parts[0]);
    const C = parseFloat(parts[1]);
    const H = parseAngleDeg(parts[2]);
    const a = parseAlpha(aPart);
    if ([L, C, H, a].some(Number.isNaN)) return null;
    const rad = (H * Math.PI) / 180;
    const [r, g, b] = oklabToRgb(L, C * Math.cos(rad), C * Math.sin(rad));
    return { r, g, b, a };
  }

  // oklab(L a b [/ A])
  const oklabMatch = lower.match(/^oklab\((.+)\)$/);
  if (oklabMatch) {
    const [cPart, aPart] = oklabMatch[1].split('/').map((p) => p.trim());
    const parts = cPart.split(/\s+/);
    if (parts.length !== 3) return null;
    const L = parts[0].endsWith('%') ? parseFloat(parts[0]) / 100 : parseFloat(parts[0]);
    const oa = parseFloat(parts[1]);
    const ob = parseFloat(parts[2]);
    const a = parseAlpha(aPart);
    if ([L, oa, ob, a].some(Number.isNaN)) return null;
    const [r, g, b] = oklabToRgb(L, oa, ob);
    return { r, g, b, a };
  }

  // color-mix(in srgb, c1 [p1%], c2 [p2%])
  if (lower.startsWith('color-mix(') && s.endsWith(')')) {
    const inner = s.slice(10, -1).trim();
    const args = splitTopLevelCommas(inner);
    if (args.length !== 3) return null;
    const parseMixItem = (item) => {
      // Percentage can be leading or trailing outside parentheses
      const trailPct = item.match(/^(.*)\s+([0-9.]+)%$/);
      if (trailPct) return { colorExpr: trailPct[1].trim(), pct: parseFloat(trailPct[2]) };
      const leadPct = item.match(/^([0-9.]+)%\s+(.*)$/);
      if (leadPct) return { colorExpr: leadPct[2].trim(), pct: parseFloat(leadPct[1]) };
      return { colorExpr: item.trim(), pct: null };
    };
    const m1 = parseMixItem(args[1]);
    const m2 = parseMixItem(args[2]);
    const c1 = parseCssColor(m1.colorExpr, resolveVar, depth + 1);
    const c2 = parseCssColor(m2.colorExpr, resolveVar, depth + 1);
    if (!c1 || !c2) return null;

    let p1 = m1.pct;
    let p2 = m2.pct;
    if (p1 === null && p2 === null) {
      p1 = 50;
      p2 = 50;
    } else if (p1 === null) {
      p1 = 100 - p2;
    } else if (p2 === null) {
      p2 = 100 - p1;
    }
    const sum = p1 + p2;
    if (sum <= 0) return null;
    const alphaMultiplier = sum < 100 ? sum / 100 : 1;
    const w1 = p1 / sum;
    const w2 = p2 / sum;
    // CSS Color 5 premultiplied sRGB interpolation
    const outA = (c1.a * w1 + c2.a * w2) * alphaMultiplier;
    if (outA <= 0) return { r: 0, g: 0, b: 0, a: 0 };
    const premulA = c1.a * w1 + c2.a * w2;
    const r = (c1.r * c1.a * w1 + c2.r * c2.a * w2) / premulA;
    const g = (c1.g * c1.a * w1 + c2.g * c2.a * w2) / premulA;
    const b = (c1.b * c1.a * w1 + c2.b * c2.a * w2) / premulA;
    return { r: clamp255(r), g: clamp255(g), b: clamp255(b), a: clamp01(outA) };
  }

  return null;
}

export function compositeOver(fg, bg) {
  const outA = fg.a + bg.a * (1 - fg.a);
  if (outA <= 0) return { r: 0, g: 0, b: 0, a: 0 };
  return {
    r: (fg.r * fg.a + bg.r * bg.a * (1 - fg.a)) / outA,
    g: (fg.g * fg.a + bg.g * bg.a * (1 - fg.a)) / outA,
    b: (fg.b * fg.a + bg.b * bg.a * (1 - fg.a)) / outA,
    a: outA
  };
}

function srgbToLinear(c) {
  const v = clamp01(c / 255);
  return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
}

export function relativeLuminance({ r, g, b }) {
  return 0.2126 * srgbToLinear(r) + 0.7152 * srgbToLinear(g) + 0.0722 * srgbToLinear(b);
}

export function contrastRatio(c1, c2) {
  const l1 = relativeLuminance(c1);
  const l2 = relativeLuminance(c2);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

function formatRgba(c) {
  const r = Math.round(c.r);
  const g = Math.round(c.g);
  const b = Math.round(c.b);
  if (c.a >= 0.999) {
    return '#' + [r, g, b].map((v) => v.toString(16).padStart(2, '0')).join('');
  }
  return `rgba(${r}, ${g}, ${b}, ${Number(c.a.toFixed(3))})`;
}

// --- Policy, Selector, Safety, and Contrast Validators ---

const MAX_DATA_URI_BYTES = 128 * 1024;
const MAX_DATA_URI_ENCODED_BYTES = 256 * 1024;

const ALLOWED_DATA_IMAGE_MIMES = new Set([
  'image/png',
  'image/jpeg',
  'image/jpg',
  'image/webp',
  'image/gif',
  'image/avif',
  'image/x-icon',
  'image/vnd.microsoft.icon',
  'image/svg+xml'
]);

function validateSvgPayload(payload, line, diagnostics) {
  // Reject disallowed elements, XML directives, event handlers, SMIL targets, external refs, and unsafe nested CSS
  if (/<(?:script|foreignobject|iframe|object|embed|applet|link|meta|base|handler|listener)\b/i.test(payload)) {
    diagnostics.push({
      severity: 'error',
      code: 'policy.unsafe_svg',
      line,
      message: 'Inline SVG data URL contains a disallowed active or external element.'
    });
    return;
  }
  if (/<\?xml-stylesheet\b|<!(?:DOCTYPE|ENTITY)\b/i.test(payload)) {
    diagnostics.push({
      severity: 'error',
      code: 'policy.unsafe_svg',
      line,
      message: 'Inline SVG data URL disallows DOCTYPE, ENTITY, and xml-stylesheet declarations.'
    });
    return;
  }
  if (/\bon[a-z]+\s*=/i.test(payload)) {
    diagnostics.push({
      severity: 'error',
      code: 'policy.unsafe_svg',
      line,
      message: 'Inline SVG data URL contains a disallowed event handler attribute.'
    });
    return;
  }
  if (/\battributeName\s*=\s*["']?\s*(?:on[a-z]+|(?:xlink:)?href)\b/i.test(payload)) {
    diagnostics.push({
      severity: 'error',
      code: 'policy.unsafe_svg',
      line,
      message: 'Inline SVG data URL contains a disallowed SMIL animation target.'
    });
    return;
  }
  // Any non-fragment href/xlink:href/src/action/formaction is disallowed
  for (const m of payload.matchAll(/\b(?:(?:xlink:)?href|src|action|formaction)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/gi)) {
    const ref = (m[1] ?? m[2] ?? m[3] ?? '').trim();
    if (ref && !ref.startsWith('#')) {
      diagnostics.push({
        severity: 'error',
        code: 'policy.unsafe_svg',
        line,
        message: 'Inline SVG data URL contains a disallowed external or script reference attribute.'
      });
      return;
    }
  }
  // Check <style> blocks and inline style="..." attributes inside SVG for @import or non-fragment url()/src()/image-set()
  const cssSnippets = [];
  for (const m of payload.matchAll(/<style\b[^>]*>([\s\S]*?)<\/style>/gi)) {
    cssSnippets.push(m[1]);
  }
  for (const m of payload.matchAll(/\bstyle\s*=\s*(?:"([^"]*)"|'([^']*)')/gi)) {
    cssSnippets.push(m[1] ?? m[2] ?? '');
  }
  for (const snippet of cssSnippets) {
    const decoded = stripCssComments(decodeCssEscapes(snippet));
    if (/@import\b/i.test(decoded)) {
      diagnostics.push({
        severity: 'error',
        code: 'policy.unsafe_svg',
        line,
        message: 'Inline SVG <style> disallows @import rules.'
      });
      return;
    }
    for (const um of decoded.matchAll(/(?:url|src|image-set)\s*\(([^)]*)\)/gi)) {
      const inner = um[1].trim().replace(/^["']|["']$/g, '').trim();
      if (inner && !inner.startsWith('#')) {
        diagnostics.push({
          severity: 'error',
          code: 'policy.unsafe_svg',
          line,
          message: 'Inline SVG CSS disallows external, relative, or nested data: url() references.'
        });
        return;
      }
    }
  }
}

function checkResourcePolicy(rawText, decodedText, line, diagnostics) {
  const cleaned = stripCssComments(decodedText);

  // Extract url(...), src(...), image-set(...)
  const fnRe = /(url|src|image-set)\s*\(/gi;
  for (const m of cleaned.matchAll(fnRe)) {
    const fnName = m[1].toLowerCase();
    const openIdx = m.index + m[0].length - 1;
    const args = extractBalancedArgs(cleaned, openIdx);
    if (!args) continue;
    const inner = args.inner.trim();

    // Collect URL candidates (single arg for url/src, quoted strings or url() inside image-set)
    const candidates = [];
    if (fnName === 'image-set') {
      for (const sm of inner.matchAll(/["']([^"']+)["']/g)) {
        candidates.push(sm[1].trim());
      }
    } else {
      const unquoted = inner.replace(/^["']|["']$/g, '').trim();
      if (unquoted) candidates.push(unquoted);
    }

    for (const rawUrl of candidates) {
      const target = decodeCssEscapes(rawUrl).replace(/[\x00-\x1f\x7f]/g, '').trim();
      const lower = target.toLowerCase();

      if (!target || lower.startsWith('#')) continue;

      if (/^(https?:|ftp:|ws:|wss:|\/\/)/i.test(lower)) {
        diagnostics.push({
          severity: 'error',
          code: 'policy.external_url',
          line,
          message: `External network URL is disallowed in offline-safe themes: ${target.slice(0, 80)}`
        });
      } else if (/^(javascript:|vbscript:|file:|blob:)/i.test(lower)) {
        diagnostics.push({
          severity: 'error',
          code: 'policy.unsafe_scheme',
          line,
          message: `Unsafe URL scheme is disallowed: ${target.slice(0, 80)}`
        });
      } else if (lower.startsWith('data:')) {
        if (Buffer.byteLength(target, 'utf8') > MAX_DATA_URI_ENCODED_BYTES) {
          diagnostics.push({
            severity: 'error',
            code: 'policy.data_uri_too_large',
            line,
            message: `Embedded data: URI exceeds ${MAX_DATA_URI_ENCODED_BYTES}-byte encoded limit.`
          });
          continue;
        }
        const commaIdx = target.indexOf(',');
        if (commaIdx === -1) {
          diagnostics.push({
            severity: 'error',
            code: 'policy.invalid_data_uri',
            line,
            message: 'Malformed data: URI (missing comma separator).'
          });
          continue;
        }
        const metaPart = target.slice(5, commaIdx);
        const payloadRaw = target.slice(commaIdx + 1);
        const metaPieces = metaPart.split(';').map((p) => p.trim().toLowerCase());
        const mime = metaPieces[0] || '';
        const isBase64 = metaPieces.slice(1).includes('base64');

        if (!ALLOWED_DATA_IMAGE_MIMES.has(mime)) {
          diagnostics.push({
            severity: 'error',
            code: 'policy.unsafe_data_url',
            line,
            message: `Disallowed data: MIME type "${mime || 'unknown'}". Only safe data:image/ types are allowed in portable themes.`
          });
          continue;
        }

        let decodedBuf;
        if (isBase64) {
          const compact = payloadRaw.replace(/\s+/g, '');
          if (!/^[A-Za-z0-9+/]*={0,2}$/.test(compact)) {
            diagnostics.push({
              severity: 'error',
              code: 'policy.invalid_data_uri',
              line,
              message: 'Invalid base64 payload in data: URI.'
            });
            continue;
          }
          decodedBuf = Buffer.from(compact, 'base64');
        } else {
          try {
            decodedBuf = Buffer.from(decodeURIComponent(payloadRaw), 'utf8');
          } catch {
            diagnostics.push({
              severity: 'error',
              code: 'policy.invalid_data_uri',
              line,
              message: 'Invalid percent-encoding in data: URI.'
            });
            continue;
          }
        }

        if (decodedBuf.length > MAX_DATA_URI_BYTES) {
          diagnostics.push({
            severity: 'error',
            code: 'policy.data_uri_too_large',
            line,
            message: `Decoded data:image/ payload is ${decodedBuf.length} bytes, exceeding ${MAX_DATA_URI_BYTES}-byte limit.`
          });
          continue;
        }

        if (mime === 'image/svg+xml') {
          validateSvgPayload(decodedBuf.toString('utf8'), line, diagnostics);
        }
      } else {
        diagnostics.push({
          severity: 'error',
          code: 'policy.external_url',
          line,
          message: `Relative or local resource URL "${target.slice(0, 60)}" is disallowed in portable offline-safe themes; use CSS gradients or a bounded safe data:image/ URI.`
        });
      }
    }
  }

  if (/\bexpression\s*\(/i.test(cleaned)) {
    diagnostics.push({
      severity: 'error',
      code: 'policy.unsafe_css',
      line,
      message: 'Legacy CSS expression() is disallowed.'
    });
  }
}

function getSelectorSubjects(selectorStr) {
  return splitTopLevelCommas(selectorStr).map((part) => {
    const trimmed = part.trim();
    // Split on top-level combinators (whitespace, >, +, ~) outside [] and ()
    let depthBracket = 0;
    let depthParen = 0;
    let lastCut = 0;
    for (let i = 0; i < trimmed.length; i++) {
      const ch = trimmed[i];
      if (ch === '[') depthBracket++;
      else if (ch === ']') depthBracket = Math.max(0, depthBracket - 1);
      else if (ch === '(') depthParen++;
      else if (ch === ')') depthParen = Math.max(0, depthParen - 1);
      else if (depthBracket === 0 && depthParen === 0 && /[\s>+~]/.test(ch)) {
        lastCut = i + 1;
      }
    }
    return trimmed.slice(lastCut).trim();
  }).filter(Boolean);
}

function findCriticalTarget(selectorStr) {
  const subjects = getSelectorSubjects(selectorStr);
  for (const subj of subjects) {
    // Ignore decorative pseudo-elements at the end of the subject (e.g. ::before, :after, :is(...)::before)
    if (/::?(?:before|after|backdrop|placeholder|selection|scrollbar|marker)\s*$/i.test(subj)) continue;
    // Ignore selectors explicitly guarded by [hidden] or [inert]
    if (/\[(?:hidden|inert)\b/i.test(subj)) continue;

    // Direct tag / universal / #app targets (strip simple pseudo-classes like :not(...) only carefully)
    const bare = subj.replace(/:[a-z-]+(?:\([^)]*\))?/gi, '').trim().toLowerCase();
    if (CRITICAL_TAG_TARGETS.has(bare)) return bare;

    // Check data-wzyrm-part="..." in subject (including inside :is(...) / :where(...))
    for (const m of subj.matchAll(/\[data-wzyrm-part\s*=\s*["']?([a-z0-9-]+)["']?\]/gi)) {
      if (CRITICAL_PART_NAMES.has(m[1].toLowerCase())) {
        return `[data-wzyrm-part="${m[1].toLowerCase()}"]`;
      }
    }
    if (/\[data-wzyrm-kind\s*=\s*["']?settings["']?\]/i.test(subj)) {
      return '[data-wzyrm-kind="settings"]';
    }
  }
  return null;
}

function findHighCardinalityTarget(selectorStr) {
  const subjects = getSelectorSubjects(selectorStr);
  for (const subj of subjects) {
    if (/::(?:before|after)/i.test(subj)) continue;
    const bare = subj.replace(/:[a-z-]+(?:\([^)]*\))?/gi, '').trim().toLowerCase();
    if (bare === '*' || bare === 'article' || bare === 'li' || bare === 'tr') return bare;
    for (const m of subj.matchAll(/\[data-wzyrm-part\s*=\s*["']?([a-z0-9-]+)["']?\]/gi)) {
      if (HIGH_CARDINALITY_PARTS.has(m[1].toLowerCase())) {
        return `[data-wzyrm-part="${m[1].toLowerCase()}"]`;
      }
    }
  }
  return null;
}

function isRootThemeDeclarationSelector(selectorStr) {
  const parts = splitTopLevelCommas(selectorStr);
  const rootRe = /^(?::root|html)(?:\[data-custom-theme(?:=[^\]]+)?\]|\[data-theme(?:=[^\]]+)?\]|\.dark)*$/i;
  for (const p of parts) {
    const unwrapped = p.replace(/^:(?:where|is)\(([\s\S]*)\)$/, '$1').trim();
    for (const sub of splitTopLevelCommas(unwrapped)) {
      if (rootRe.test(sub)) return true;
    }
  }
  return false;
}

function isPrintMedia(rule) {
  let p = rule.parent;
  while (p) {
    if (p.type === 'atrule' && p.name.toLowerCase() === 'media' && /\bprint\b/i.test(p.params)) {
      return true;
    }
    p = p.parent;
  }
  return false;
}

function detectVarCycles(varMap, diagnostics) {
  const state = new Map(); // 0=unvisited, 1=visiting, 2=done
  const reported = new Set();

  function dfs(name, stack) {
    state.set(name, 1);
    const val = varMap.get(name);
    if (val) {
      for (const m of val.matchAll(/var\(\s*(--[a-zA-Z0-9_-]+)/g)) {
        const dep = m[1];
        if (!varMap.has(dep)) continue;
        const st = state.get(dep) ?? 0;
        if (st === 1) {
          const cycle = [...stack.slice(stack.indexOf(dep)), dep].join(' -> ');
          if (!reported.has(cycle)) {
            reported.add(cycle);
            diagnostics.push({
              severity: 'error',
              code: 'token.cycle',
              message: `Circular custom property reference detected: ${cycle}`
            });
          }
        } else if (st === 0) {
          dfs(dep, [...stack, dep]);
        }
      }
    }
    state.set(name, 2);
  }

  for (const name of varMap.keys()) {
    if ((state.get(name) ?? 0) === 0) dfs(name, [name]);
  }
}

function evaluateContrastMatrix(resolvedVars, contract) {
  const resolveVar = (name) => resolvedVars.get(name);
  const colorOf = (token) => parseCssColor(resolvedVars.get(token), resolveVar);
  const tokenExists = (name) => resolvedVars.has(name);

  const checks = [];
  const diagnostics = [];

  const canvas = colorOf('--bg-canvas');
  const sidebar = colorOf('--bg-sidebar');
  const frame = colorOf('--bg-frame');
  const elevated = colorOf('--bg-elevated');

  function runPair({ group, state, fgToken, bgTokens, fgColor, bgColor, required, severity = 'error', suggestion }) {
    if (!fgColor || !bgColor) return;
    const compBg = bgColor.a < 0.999 && canvas ? compositeOver(bgColor, canvas) : bgColor;
    const compFg = fgColor.a < 0.999 ? compositeOver(fgColor, compBg) : fgColor;
    const ratio = Number(contrastRatio(compFg, compBg).toFixed(3));
    const pass = ratio >= required;
    const entry = {
      group,
      state,
      foreground: fgToken,
      background: Array.isArray(bgTokens) ? bgTokens.join(' over ') : bgTokens,
      foregroundHex: formatRgba(compFg),
      backgroundHex: formatRgba(compBg),
      actual: ratio,
      required,
      pass
    };
    checks.push(entry);
    if (!pass) {
      diagnostics.push({
        severity,
        code: `contrast.${group}`,
        state,
        foreground: fgToken,
        background: entry.background,
        actual: ratio,
        required,
        message: `${fgToken} (${entry.foregroundHex}) on ${entry.background} (${entry.backgroundHex}) has contrast ${ratio}:1 (requires >= ${required}:1).`,
        suggestion: suggestion || `Increase contrast between ${fgToken} and ${entry.background}.`
      });
    }
  }

  if (!canvas || !sidebar || !frame || !elevated) {
    return { checks, diagnostics };
  }

  const subtle = colorOf('--bg-subtle') ? compositeOver(colorOf('--bg-subtle'), canvas) : null;
  const hover = colorOf('--bg-hover') ? compositeOver(colorOf('--bg-hover'), canvas) : null;
  const selected = colorOf('--bg-selected') ? compositeOver(colorOf('--bg-selected'), canvas) : null;

  const sevenGrounds = [
    ['--bg-frame', frame],
    ['--bg-sidebar', sidebar],
    ['--bg-canvas', canvas],
    ['--bg-subtle', subtle],
    ['--bg-hover', hover],
    ['--bg-selected', selected],
    ['--bg-elevated', elevated]
  ].filter(([, c]) => Boolean(c));

  // 1. Surfaces × Inks (4.5:1 AA normal text)
  for (const inkToken of ['--ink-primary', '--ink-secondary', '--ink-muted']) {
    const fg = colorOf(inkToken);
    if (!fg) continue;
    for (const [bgName, bgCol] of sevenGrounds) {
      runPair({
        group: 'text',
        state: `${inkToken} on ${bgName}`,
        fgToken: inkToken,
        bgTokens: bgName,
        fgColor: fg,
        bgColor: bgCol,
        required: 4.5,
        suggestion: `Adjust ${inkToken} or ${bgName} so normal text reaches at least 4.5:1.`
      });
    }
  }

  // 2. Primary Action Button & Selection Pill (4.5:1)
  const actInk = colorOf('--action-primary-ink');
  const actBg = colorOf('--action-primary-bg');
  const actHover = colorOf('--action-primary-hover');
  if (actInk && actBg) {
    runPair({ group: 'action', state: 'primary-button.rest', fgToken: '--action-primary-ink', bgTokens: '--action-primary-bg', fgColor: actInk, bgColor: compositeOver(actBg, canvas), required: 4.5 });
  }
  if (actInk && actHover) {
    runPair({ group: 'action', state: 'primary-button.hover', fgToken: '--action-primary-ink', bgTokens: '--action-primary-hover', fgColor: actInk, bgColor: compositeOver(actHover, canvas), required: 4.5 });
  }

  // 3. Accent, Selection & Hover Guard
  const accent = colorOf('--accent');
  const accentHover = colorOf('--accent-hover');
  const accentFg = colorOf('--accent-fg');
  const accentSoft = colorOf('--accent-soft');
  const accentSoftHover = colorOf('--accent-soft-hover');
  const accentHoverInk = colorOf('--accent-hover-ink');
  const selBg = colorOf('--selection-bg');
  const selInk = colorOf('--selection-ink');

  if (accent && accentFg) {
    runPair({ group: 'accent', state: 'accent-solid', fgToken: '--accent-fg', bgTokens: '--accent', fgColor: accentFg, bgColor: compositeOver(accent, canvas), required: 4.5 });
  }
  if (selBg && selInk) {
    runPair({ group: 'accent', state: 'text-selection', fgToken: '--selection-ink', bgTokens: '--selection-bg', fgColor: selInk, bgColor: compositeOver(selBg, canvas), required: 4.5 });
  }
  if (accent) {
    runPair({ group: 'accent', state: 'accent-ui.canvas', fgToken: '--accent', bgTokens: '--bg-canvas', fgColor: accent, bgColor: canvas, required: 3.0 });
    runPair({ group: 'accent', state: 'accent-ui.sidebar', fgToken: '--accent', bgTokens: '--bg-sidebar', fgColor: accent, bgColor: sidebar, required: 3.0 });
  }
  if (accent && accentSoft) {
    runPair({
      group: 'accent',
      state: 'accent-soft.canvas',
      fgToken: '--accent',
      bgTokens: ['--accent-soft', '--bg-canvas'],
      fgColor: accent,
      bgColor: compositeOver(accentSoft, canvas),
      required: 4.5
    });
  }
  if (accentHoverInk && accentSoftHover) {
    runPair({
      group: 'accent',
      state: 'accent-soft-hover.canvas',
      fgToken: '--accent-hover-ink',
      bgTokens: ['--accent-soft-hover', '--bg-canvas'],
      fgColor: accentHoverInk,
      bgColor: compositeOver(accentSoftHover, canvas),
      required: 4.5
    });
    runPair({
      group: 'accent',
      state: 'accent-soft-hover.frame',
      fgToken: '--accent-hover-ink',
      bgTokens: ['--accent-soft-hover', '--bg-frame'],
      fgColor: accentHoverInk,
      bgColor: compositeOver(accentSoftHover, frame),
      required: 4.5
    });
  } else if (accentHover && accentSoftHover) {
    runPair({
      group: 'accent',
      state: 'accent-soft-hover.canvas',
      fgToken: '--accent-hover',
      bgTokens: ['--accent-soft-hover', '--bg-canvas'],
      fgColor: accentHover,
      bgColor: compositeOver(accentSoftHover, canvas),
      required: 4.5
    });
  }
  if (accentHoverInk && accentSoft && selected) {
    runPair({
      group: 'accent',
      state: 'accent-soft.selected',
      fgToken: '--accent-hover-ink',
      bgTokens: ['--accent-soft', '--bg-selected'],
      fgColor: accentHoverInk,
      bgColor: compositeOver(accentSoft, selected),
      required: 4.5
    });
  }

  // 4. Status Pills (3 statuses × 7 grounds) + Solid Danger Button
  for (const kind of ['ok', 'warn', 'danger']) {
    const ink = colorOf(`--status-${kind}-ink`);
    const soft = colorOf(`--status-${kind}-soft`);
    if (ink && soft) {
      for (const [bgName, bgCol] of sevenGrounds) {
        runPair({
          group: 'status',
          state: `status-${kind}.on.${bgName}`,
          fgToken: `--status-${kind}-ink`,
          bgTokens: [`--status-${kind}-soft`, bgName],
          fgColor: ink,
          bgColor: compositeOver(soft, bgCol),
          required: 4.5
        });
      }
    }
  }
  const dangerBg = colorOf('--status-danger');
  const dangerFg = colorOf('--status-danger-fg');
  if (dangerBg && dangerFg) {
    runPair({
      group: 'status',
      state: 'danger-button',
      fgToken: '--status-danger-fg',
      bgTokens: '--status-danger',
      fgColor: dangerFg,
      bgColor: compositeOver(dangerBg, canvas),
      required: 4.5
    });
  }

  // 5. Syntax Highlighting on --bg-subtle (5 tokens)
  if (subtle) {
    for (const syn of ['--syntax-keyword', '--syntax-name', '--syntax-string', '--syntax-number', '--syntax-comment']) {
      const fg = colorOf(syn);
      if (!fg) continue;
      runPair({
        group: 'syntax',
        state: `code.${syn}`,
        fgToken: syn,
        bgTokens: '--bg-subtle',
        fgColor: fg,
        bgColor: subtle,
        required: 4.5
      });
    }
  }

  // 6. Media Overlay Badges & Controls (tested over both black & white worst-case image backdrops)
  const black = { r: 0, g: 0, b: 0, a: 1 };
  const white = { r: 255, g: 255, b: 255, a: 1 };
  if (tokenExists('--media-badge-bg') && tokenExists('--media-badge-ink')) {
    const bg = colorOf('--media-badge-bg');
    const ink = colorOf('--media-badge-ink');
    if (bg && ink) {
      for (const [label, backdrop] of [['white-photo', white], ['black-photo', black]]) {
        runPair({
          group: 'media',
          state: `media-badge.over.${label}`,
          fgToken: '--media-badge-ink',
          bgTokens: ['--media-badge-bg', label],
          fgColor: ink,
          bgColor: compositeOver(bg, backdrop),
          required: 4.5
        });
      }
    }
  }
  if (tokenExists('--media-control-bg') && tokenExists('--media-control-ink')) {
    const bg = colorOf('--media-control-bg');
    const ink = colorOf('--media-control-ink');
    if (bg && ink) {
      for (const [label, backdrop] of [['white-photo', white], ['black-photo', black]]) {
        runPair({
          group: 'media',
          state: `media-control.over.${label}`,
          fgToken: '--media-control-ink',
          bgTokens: ['--media-control-bg', label],
          fgColor: ink,
          bgColor: compositeOver(bg, backdrop),
          required: 4.5
        });
      }
    }
  }

  // 7. Protected Pairing QR Code (>= 7:1 dark-on-light)
  if (tokenExists('--qr-ground') && tokenExists('--qr-ink')) {
    const qrGround = colorOf('--qr-ground');
    const qrInk = colorOf('--qr-ink');
    if (qrGround && qrInk) {
      runPair({
        group: 'qr',
        state: 'pairing-qr',
        fgToken: '--qr-ink',
        bgTokens: '--qr-ground',
        fgColor: qrInk,
        bgColor: qrGround,
        required: 7.0,
        suggestion: 'Keep --qr-ink dark and --qr-ground light (>= 7:1) so phone cameras can scan pairing QR codes.'
      });
      if (relativeLuminance(qrGround) <= relativeLuminance(qrInk)) {
        diagnostics.push({
          severity: 'error',
          code: 'contrast.qr_inverted',
          state: 'pairing-qr',
          foreground: '--qr-ink',
          background: '--qr-ground',
          message: 'Pairing QR colors are inverted (--qr-ground must be lighter than --qr-ink for reliable camera scanning).'
        });
      }
    }
  }

  // 8. Seven Sidebar Row-Wash Tints (7 hues × 3 states × primary/secondary/icon)
  const inkPrimary = colorOf('--ink-primary');
  const inkSecondary = colorOf('--ink-secondary');
  for (const hue of ROW_TINT_HUES) {
    const tintInk = colorOf(`--tint-${hue}-ink`);
    for (const st of ['bg', 'bg-hover', 'bg-active']) {
      const wash = colorOf(`--tint-${hue}-${st}`);
      if (!wash) continue;
      const surface = compositeOver(wash, sidebar);
      if (inkPrimary) {
        runPair({
          group: 'tint',
          state: `row-tint.${hue}.${st}.label`,
          fgToken: '--ink-primary',
          bgTokens: [`--tint-${hue}-${st}`, '--bg-sidebar'],
          fgColor: inkPrimary,
          bgColor: surface,
          required: 4.5
        });
      }
      if (inkSecondary) {
        runPair({
          group: 'tint',
          state: `row-tint.${hue}.${st}.count`,
          fgToken: '--ink-secondary',
          bgTokens: [`--tint-${hue}-${st}`, '--bg-sidebar'],
          fgColor: inkSecondary,
          bgColor: surface,
          required: 4.5
        });
      }
      if (tintInk) {
        runPair({
          group: 'tint',
          state: `row-tint.${hue}.${st}.symbol`,
          fgToken: `--tint-${hue}-ink`,
          bgTokens: [`--tint-${hue}-${st}`, '--bg-sidebar'],
          fgColor: tintInk,
          bgColor: surface,
          required: 3.0
        });
      }
    }
  }

  // 9. Semantic Grid Core Surfaces (when present in contract)
  if (tokenExists('--sg-canvas') && tokenExists('--sg-ink')) {
    const sgCanvas = colorOf('--sg-canvas');
    const sgInk = colorOf('--sg-ink');
    const sgMuted = colorOf('--sg-muted');
    const sgSelBg = colorOf('--sg-selected-bg');
    const sgSelInk = colorOf('--sg-selected-ink');
    const sgSelMuted = colorOf('--sg-selected-muted');
    if (sgCanvas && sgInk) {
      runPair({ group: 'semantic-grid', state: 'sg.cell.ink', fgToken: '--sg-ink', bgTokens: '--sg-canvas', fgColor: sgInk, bgColor: sgCanvas, required: 4.5 });
    }
    if (sgCanvas && sgMuted) {
      runPair({ group: 'semantic-grid', state: 'sg.cell.muted', fgToken: '--sg-muted', bgTokens: '--sg-canvas', fgColor: sgMuted, bgColor: sgCanvas, required: 4.5 });
    }
    if (sgCanvas && sgSelBg && sgSelInk) {
      runPair({ group: 'semantic-grid', state: 'sg.selected.ink', fgToken: '--sg-selected-ink', bgTokens: '--sg-selected-bg', fgColor: sgSelInk, bgColor: compositeOver(sgSelBg, sgCanvas), required: 4.5 });
    }
    if (sgCanvas && sgSelBg && sgSelMuted) {
      runPair({ group: 'semantic-grid', state: 'sg.selected.muted', fgToken: '--sg-selected-muted', bgTokens: '--sg-selected-bg', fgColor: sgSelMuted, bgColor: compositeOver(sgSelBg, sgCanvas), required: 4.5 });
    }
  }

  return { checks, diagnostics };
}

export function validateThemeCss(input, opts = {}) {
  const contract = opts.contract || loadContract();
  const strict = Boolean(opts.strict);
  const file = opts.file || '<memory>';

  const diagnostics = [];
  let buf;
  let cssText;

  if (Buffer.isBuffer(input)) {
    buf = input;
    try {
      cssText = new TextDecoder('utf-8', { fatal: true }).decode(buf);
    } catch {
      diagnostics.push({
        severity: 'error',
        code: 'format.utf8',
        file,
        message: 'Theme file is not valid UTF-8.'
      });
      return finalizeReport({ file, byteLength: buf.length, meta: { found: false, appearance: 'light', swatches: [] }, diagnostics, contrastChecks: [], strict });
    }
  } else {
    cssText = String(input ?? '');
    buf = Buffer.from(cssText, 'utf8');
  }

  if (buf.length === 0 || cssText.trim().length === 0) {
    diagnostics.push({
      severity: 'error',
      code: 'format.empty',
      file,
      message: 'Theme CSS file is empty.'
    });
    return finalizeReport({ file, byteLength: buf.length, meta: { found: false, appearance: 'light', swatches: [] }, diagnostics, contrastChecks: [], strict });
  }

  if (buf.length > contract.format.maxBytes) {
    diagnostics.push({
      severity: 'error',
      code: 'format.size',
      file,
      actual: buf.length,
      limit: contract.format.maxBytes,
      message: `Theme CSS size (${buf.length} bytes) exceeds maximum limit of ${contract.format.maxBytes} bytes.`
    });
  }

  // 1. Header check
  const { meta, diagnostics: headerDiags } = parseHeader(cssText, contract.format.headerBytes);
  for (const d of headerDiags) diagnostics.push({ ...d, file });

  // 2. PostCSS syntax parse
  const postcss = loadPostcss();
  let ast = null;
  try {
    ast = postcss.parse(cssText, { from: file });
  } catch (err) {
    diagnostics.push({
      severity: 'error',
      code: 'syntax.parse',
      file,
      line: err.line ?? 1,
      column: err.column ?? 1,
      message: err.reason || err.message || 'CSS syntax error.'
    });
    // Still check raw text for policy violations even if syntax failed
    const decodedWhole = decodeCssEscapes(cssText);
    if (/@import\b/i.test(stripCssComments(decodedWhole))) {
      diagnostics.push({
        severity: 'error',
        code: 'policy.import',
        file,
        line: 1,
        message: 'External @import rules are disallowed in offline-safe themes.'
      });
    }
    checkResourcePolicy(cssText, decodedWhole, 1, diagnostics);
    return finalizeReport({ file, byteLength: buf.length, meta, diagnostics, contrastChecks: [], strict });
  }

  // Build contract lookup sets
  const publicTokenMap = new Map(contract.tokens.map((t) => [t.name, t]));
  const optionalOverrideMap = new Map(contract.optionalOverrides.map((t) => [t.name, t]));
  const internalTokenMap = new Map(contract.internalTokens.map((t) => [t.name, t]));
  const knownParts = new Set(contract.parts.map((p) => p.name));
  const allPublicAndOptionalNames = [...publicTokenMap.keys(), ...optionalOverrideMap.keys()];

  // Track declared author variables and referenced var(--...) names
  const declaredVars = new Map(); // name -> { value, line, isRoot }
  const rootOverrides = new Map(); // name -> value
  const referencedVars = new Set();

  ast.walkAtRules((atRule) => {
    const line = atRule.source?.start?.line ?? 1;
    const decodedName = decodeCssEscapes(atRule.name).toLowerCase();
    const decodedParams = decodeCssEscapes(atRule.params || '');

    if (decodedName === 'import') {
      diagnostics.push({
        severity: 'error',
        code: 'policy.import',
        file,
        line,
        message: `@import "${atRule.params.slice(0, 60)}" is disallowed in offline-safe themes.`
      });
    }
    checkResourcePolicy(atRule.params || '', decodedParams, line, diagnostics);

    // Check declarations directly inside at-rules such as @font-face, @page, @property
    if (atRule.nodes) {
      for (const child of atRule.nodes) {
        if (child.type !== 'decl') continue;
        const dLine = child.source?.start?.line ?? line;
        const decodedProp = decodeCssEscapes(child.prop).trim().toLowerCase();
        const rawVal = child.value.trim();
        checkResourcePolicy(rawVal, decodeCssEscapes(rawVal), dLine, diagnostics);
        if (decodedProp === 'behavior' || decodedProp === '-moz-binding') {
          diagnostics.push({
            severity: 'error',
            code: 'policy.unsafe_css',
            file,
            line: dLine,
            message: `Property "${decodedProp}" is disallowed.`
          });
        }
      }
    }
  });

  ast.walkRules((rule) => {
    const line = rule.source?.start?.line ?? 1;
    const sel = rule.selector || '';
    const inPrint = isPrintMedia(rule);
    const isRootRule = isRootThemeDeclarationSelector(sel);

    // Selector hygiene: Svelte hash selectors
    if (/\.svelte-[a-z0-9]{5,}\b|\bs-[A-Za-z0-9_-]{8,}\b/.test(sel)) {
      diagnostics.push({
        severity: 'warning',
        code: 'selector.svelte_hash',
        file,
        line,
        message: `Selector "${sel.slice(0, 80)}" relies on a generated Svelte compiler hash; use [data-wzyrm-part="..."] instead.`
      });
    }

    // Selector hygiene: unknown data-wzyrm-part values
    for (const m of sel.matchAll(/\[data-wzyrm-part\s*=\s*["']?([a-z0-9-]+)["']?\]/gi)) {
      const partName = m[1].toLowerCase();
      if (!knownParts.has(partName)) {
        const match = closestMatch(partName, knownParts, 3);
        diagnostics.push({
          severity: 'warning',
          code: 'selector.unknown_part',
          file,
          line,
          message: `Unknown data-wzyrm-part="${partName}".${match ? ` Did you mean "${match.name}"?` : ''}`
        });
      }
    }

    const criticalTarget = !inPrint ? findCriticalTarget(sel) : null;
    const highCardTarget = findHighCardinalityTarget(sel);
    const isFocusVisible = /:focus-visible\b/i.test(sel) && !/\[tabindex="-1"\]/.test(sel) && !/\bdialog\b/i.test(sel);

    rule.walkDecls((decl) => {
      const dLine = decl.source?.start?.line ?? line;
      const decodedProp = decodeCssEscapes(decl.prop).trim();
      const lowerProp = decodedProp.toLowerCase();
      const rawVal = decl.value.trim();
      const decodedVal = decodeCssEscapes(rawVal);
      const lowerVal = decodedVal.toLowerCase();

      // Resource policy on every declaration value
      checkResourcePolicy(rawVal, decodedVal, dLine, diagnostics);
      if (lowerProp === 'behavior' || lowerProp === '-moz-binding') {
        diagnostics.push({
          severity: 'error',
          code: 'policy.unsafe_css',
          file,
          line: dLine,
          message: `Property "${decodedProp}" is disallowed.`
        });
      }

      // Track var(--...) references
      for (const vm of rawVal.matchAll(/var\(\s*(--[a-zA-Z0-9_-]+)/g)) {
        referencedVars.add(vm[1]);
      }

      // Custom property declarations
      if (decl.prop.startsWith('--')) {
        declaredVars.set(decl.prop, { value: rawVal, line: dLine, isRoot: isRootRule });
        if (isRootRule) {
          rootOverrides.set(decl.prop, rawVal);
        }
        return;
      }

      // Critical control hiding / disabling safety
      if (criticalTarget) {
        if (lowerProp === 'display' && lowerVal === 'none') {
          diagnostics.push({
            severity: 'error',
            code: 'safety.hidden_control',
            file,
            line: dLine,
            message: `Rule targeting critical surface "${criticalTarget}" sets "display: none", making core controls unreachable.`
          });
        } else if (lowerProp === 'visibility' && (lowerVal === 'hidden' || lowerVal === 'collapse')) {
          diagnostics.push({
            severity: 'error',
            code: 'safety.hidden_control',
            file,
            line: dLine,
            message: `Rule targeting critical surface "${criticalTarget}" sets "visibility: ${lowerVal}".`
          });
        } else if (lowerProp === 'opacity') {
          const op = lowerVal.endsWith('%') ? parseFloat(lowerVal) / 100 : parseFloat(lowerVal);
          if (Number.isFinite(op) && op < 0.05) {
            diagnostics.push({
              severity: 'error',
              code: 'safety.hidden_control',
              file,
              line: dLine,
              message: `Rule targeting critical surface "${criticalTarget}" sets near-zero opacity (${rawVal}).`
            });
          }
        } else if (lowerProp === 'pointer-events' && lowerVal === 'none') {
          diagnostics.push({
            severity: 'error',
            code: 'safety.unclickable_control',
            file,
            line: dLine,
            message: `Rule targeting critical surface "${criticalTarget}" sets "pointer-events: none", disabling interaction.`
          });
        } else if ((lowerProp === 'width' || lowerProp === 'height' || lowerProp === 'max-width' || lowerProp === 'max-height') && /^0(?:[a-z%]+)?$/.test(lowerVal)) {
          diagnostics.push({
            severity: 'error',
            code: 'safety.collapsed_control',
            file,
            line: dLine,
            message: `Rule targeting critical surface "${criticalTarget}" collapses geometry with "${lowerProp}: ${rawVal}".`
          });
        } else if (lowerProp === 'transform' && /\bscale(?:3d|x|y)?\(\s*0(?:\.0+)?\s*(?:,|\))/i.test(lowerVal)) {
          diagnostics.push({
            severity: 'error',
            code: 'safety.collapsed_control',
            file,
            line: dLine,
            message: `Rule targeting critical surface "${criticalTarget}" hides content with "${lowerProp}: ${rawVal}".`
          });
        }
      }

      // Accessibility: do not strip keyboard focus ring
      if (isFocusVisible && (lowerProp === 'outline' || lowerProp === 'outline-style') && /^(none|0(?:px)?)$/.test(lowerVal) && decl.important) {
        diagnostics.push({
          severity: 'error',
          code: 'a11y.focus_removed',
          file,
          line: dLine,
          message: 'Removing :focus-visible outlines with !important breaks keyboard accessibility.'
        });
      }

      // Performance anti-patterns
      if ((lowerProp === 'transition' || lowerProp === 'transition-property') && /(^|[,\s])all($|[,\s])/i.test(lowerVal)) {
        diagnostics.push({
          severity: 'warning',
          code: 'perf.transition_all',
          file,
          line: dLine,
          message: `Avoid "${lowerProp}: ${rawVal}"; transition specific properties (opacity, transform, background-color, border-color) in <= 150ms.`
        });
      }
      if ((lowerProp === 'animation' || lowerProp === 'animation-iteration-count') && /\binfinite\b/i.test(lowerVal)) {
        diagnostics.push({
          severity: 'warning',
          code: 'perf.infinite_animation',
          file,
          line: dLine,
          message: `Infinite animation "${lowerProp}: ${rawVal}" violates wzyrm's functional motion budget.`
        });
      }
      if ((lowerProp === 'backdrop-filter' || lowerProp === '-webkit-backdrop-filter') && lowerVal !== 'none' && highCardTarget) {
        diagnostics.push({
          severity: 'warning',
          code: 'perf.backdrop_filter_list',
          file,
          line: dLine,
          message: `Applying backdrop-filter to high-cardinality scrolling surface "${highCardTarget}" degrades scroll frame pacing.`
        });
      }
    });
  });

  // Validate declared custom property names and types
  for (const [name, info] of declaredVars.entries()) {
    const pub = publicTokenMap.get(name);
    const opt = optionalOverrideMap.get(name);
    const intl = internalTokenMap.get(name);

    if (pub || opt) {
      const spec = pub || opt;
      const val = info.value;

      // Type checks
      if (spec.type === 'color-opaque') {
        if (/\b(?:linear|radial|conic)-gradient\s*\(/i.test(val)) {
          diagnostics.push({
            severity: 'error',
            code: 'token.invalid_type',
            file,
            line: info.line,
            message: `${name} expects an opaque CSS color, not a gradient (apply gradients via background-image on a surface hook instead).`
          });
        }
      } else if (spec.type === 'length') {
        if (val === '0') {
          diagnostics.push({
            severity: 'warning',
            code: 'token.dimensionless_zero',
            file,
            line: info.line,
            message: `Use dimensioned "0px" instead of bare "0" for ${name} so CSS calc() expressions stay valid.`
          });
        }
      } else if (spec.type === 'shadow' && val.toLowerCase() === 'none' && (name === '--shadow-toolbar' || name === '--shadow-popover')) {
        diagnostics.push({
          severity: 'warning',
          code: 'token.shadow_none',
          file,
          line: info.line,
          message: `Setting ${name}: none can invalidate combined shadow lists; prefer "0 0 0 transparent" for flat elevation.`
        });
      }

      if (spec.protected && (name === '--titlebar-height' || name === '--utility-width')) {
        diagnostics.push({
          severity: 'warning',
          code: 'token.protected_geometry',
          file,
          line: info.line,
          message: `Overriding protected geometry token ${name} can misalign macOS Tauri window controls and drag regions.`
        });
      }
      continue;
    }

    if (intl) {
      if (intl.classification !== 'tailwind-bridge') {
        diagnostics.push({
          severity: 'warning',
          code: 'token.internal',
          file,
          line: info.line,
          message: `${name} is an internal/runtime variable (${intl.classification}); prefer documented public tokens.`
        });
      }
      continue;
    }

    // Unknown custom property: distinguish typos of wzyrm tokens from intentional author-private vars (--my-*, etc.)
    const hasWzyrmPrefix = WZYRM_TOKEN_PREFIXES.some((p) => name.startsWith(p));
    const maxDist = name.length >= 12 ? 3 : 2;
    const match = closestMatch(name, allPublicAndOptionalNames, maxDist);
    const isAuthorPrivate = /^--(my|theme|custom|local|user|palette|skin)-/i.test(name);

    if (hasWzyrmPrefix || (!isAuthorPrivate && match && !referencedVars.has(name))) {
      diagnostics.push({
        severity: 'error',
        code: 'token.unknown',
        file,
        line: info.line,
        token: name,
        ...(match ? { suggestion: `Did you mean ${match.name}?` } : {}),
        message: `Unknown wzyrm token "${name}".${match ? ` Did you mean "${match.name}"?` : ' Prefix author-private variables with --my-*.'}`
      });
    } else if (!isAuthorPrivate && !referencedVars.has(name)) {
      diagnostics.push({
        severity: 'warning',
        code: 'token.unused_custom',
        file,
        line: info.line,
        token: name,
        message: `Custom property "${name}" is neither a documented wzyrm token nor referenced via var(${name}).`
      });
    }
  }

  // Check unresolved var(--...) references
  for (const ref of referencedVars) {
    if (publicTokenMap.has(ref) || optionalOverrideMap.has(ref) || internalTokenMap.has(ref) || declaredVars.has(ref)) {
      continue;
    }
    const match = closestMatch(ref, [...allPublicAndOptionalNames, ...declaredVars.keys()], 3);
    diagnostics.push({
      severity: 'error',
      code: 'token.unresolved_var',
      file,
      token: ref,
      ...(match ? { suggestion: `Did you mean ${match.name}?` } : {}),
      message: `Unresolved custom property reference "var(${ref})".${match ? ` Did you mean "${match.name}"?` : ''}`
    });
  }

  // Merge base built-in defaults (light or dark from header appearance) + candidate :root overrides
  const baseAppearance = meta.appearance === 'dark' ? 'dark' : 'light';
  const mergedVars = new Map();
  for (const tok of contract.tokens) {
    mergedVars.set(tok.name, tok.defaults[baseAppearance] ?? tok.defaults.light);
  }
  for (const [k, v] of rootOverrides.entries()) {
    mergedVars.set(k, v);
  }

  detectVarCycles(mergedVars, diagnostics);

  // Check opaque requirement on resolved color-opaque tokens that the author overrode
  for (const [name, info] of declaredVars.entries()) {
    const pub = publicTokenMap.get(name);
    if (pub?.type === 'color-opaque' && info.isRoot) {
      const parsed = parseCssColor(mergedVars.get(name), (k) => mergedVars.get(k));
      if (parsed && parsed.a < 0.999) {
        diagnostics.push({
          severity: 'warning',
          code: 'token.translucent_ground',
          file,
          line: info.line,
          message: `${name} is translucent (alpha ${Number(parsed.a.toFixed(2))}); primary canvas/frame grounds should stay opaque.`
        });
      }
    }
  }

  // Static composited WCAG AA contrast matrix
  const { checks: contrastChecks, diagnostics: contrastDiags } = evaluateContrastMatrix(mergedVars, contract);
  for (const d of contrastDiags) diagnostics.push({ ...d, file });

  return finalizeReport({ file, byteLength: buf.length, meta, diagnostics, contrastChecks, strict });
}

function finalizeReport({ file, byteLength, meta, diagnostics, contrastChecks, strict }) {
  const errors = [];
  const warnings = [];
  for (const d of diagnostics) {
    if (d.severity === 'error' || (strict && d.severity === 'warning')) {
      errors.push(strict && d.severity === 'warning' ? { ...d, severity: 'error', promotedByStrict: true } : d);
    } else {
      warnings.push(d);
    }
  }
  const contrastFailures = contrastChecks.filter((c) => !c.pass).length;
  return {
    ok: errors.length === 0,
    file,
    byteLength,
    meta,
    summary: {
      errors: errors.length,
      warnings: warnings.length,
      contrastTotal: contrastChecks.length,
      contrastPassed: contrastChecks.length - contrastFailures,
      contrastFailed: contrastFailures
    },
    errors,
    warnings,
    contrast: contrastChecks
  };
}

function printHumanReport(report) {
  const status = report.ok ? 'PASS' : 'FAIL';
  console.log(
    `[${status}] ${report.file} (${report.byteLength} bytes, appearance: ${report.meta.appearance}, ` +
      `errors: ${report.summary.errors}, warnings: ${report.summary.warnings}, ` +
      `contrast: ${report.summary.contrastPassed}/${report.summary.contrastTotal})`
  );
  for (const e of report.errors) {
    const loc = e.line ? `:${e.line}${e.column ? ':' + e.column : ''}` : '';
    console.error(`  ERROR [${e.code}]${loc} ${e.message}${e.suggestion ? ` (${e.suggestion})` : ''}`);
  }
  for (const w of report.warnings) {
    const loc = w.line ? `:${w.line}${w.column ? ':' + w.column : ''}` : '';
    console.warn(`  WARN  [${w.code}]${loc} ${w.message}${w.suggestion ? ` (${w.suggestion})` : ''}`);
  }
}

function main() {
  const args = process.argv.slice(2);
  const asJson = args.includes('--json');
  const strict = args.includes('--strict');
  const fileArgs = args.filter((a) => !a.startsWith('--'));

  if (fileArgs.length === 0) {
    console.error('Usage: node ui/scripts/theme-check.mjs <candidate.css> [--json] [--strict]');
    process.exit(2);
  }

  const targetPath = path.resolve(fileArgs[0]);
  if (!fs.existsSync(targetPath)) {
    console.error(`File not found: ${targetPath}`);
    process.exit(2);
  }

  const rawBuf = fs.readFileSync(targetPath);
  const report = validateThemeCss(rawBuf, { file: path.basename(targetPath), strict });

  if (asJson) {
    console.log(JSON.stringify(report, null, 2));
  } else {
    printHumanReport(report);
  }
  process.exit(report.ok ? 0 : 1);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main();
}
