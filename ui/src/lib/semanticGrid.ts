import type { BuiltinThemeId } from './theme';
import type {
  Item,
  SemanticCellKind,
  SemanticGridBounds,
  SemanticGridCell,
  SemanticGridCoord,
  SemanticGridTopic,
  SemanticRelatedItem
} from './types';

export { isEditableTarget } from './hotkeys.ts';

export type LodTier = 1 | 2 | 3;
export type ArrowDirection = 'up' | 'down' | 'left' | 'right';

export interface TopicColorToken {
  slot: number;
  swatch: string;
  surface: string;
  surfaceHover: string;
  border: string;
  contour: string;
  contourActive: string;
  territoryFill: string;
  ink: string;
  inkMuted: string;
  skeleton: string;
  skeletonAccent: string;
  selectedBg: string;
  selectedInk: string;
  selectedMuted: string;
  selectedSkeleton: string;
  selectedBorder: string;
  affinityStroke: string;
}

export interface GridMetrics {
  cols: number;
  rows: number;
  cellWidth: number;
  cellHeight: number;
  gap: number;
  padX: number;
  padY: number;
  stepX: number;
  stepY: number;
  worldWidth: number;
  worldHeight: number;
}

export interface ViewportSize {
  width: number;
  height: number;
}

export interface CameraState {
  tx: number;
  ty: number;
  scale: number;
}

export interface CellBox {
  x: number;
  y: number;
  width: number;
  height: number;
  cx: number;
  cy: number;
}

export interface TerritorySegment {
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  topicA: string;
  topicB: string;
}

export interface TerritoryContour {
  topicId: string;
  paths: string[];
  fillPaths: string[];
}

export interface IslandLabelLayout {
  topicId: string;
  label: string;
  count: number;
  x: number;
  y: number;
  maxWidth: number;
  colorSlot: number;
  dominantColor?: string;
}

export interface AffinityArc {
  sourceId: string;
  targetId: string;
  topicId: string;
  targetTopicId: string;
  score: number;
  crossCluster: boolean;
  outsideFilter: boolean;
  path: string;
  x1: number;
  y1: number;
  x2: number;
  y2: number;
}

export interface SemanticFilterResult {
  matchingIds: Set<string>;
  topicMatchCounts: Map<string, number>;
  matchCount: number;
  hasFilter: boolean;
}

export interface ClassifiedRelated extends SemanticRelatedItem {
  outsideFilter: boolean;
  crossCluster: boolean;
  targetCell?: SemanticGridCell;
  topic?: SemanticGridTopic;
}

export interface SkeletonLine {
  width: number;
  indent: number;
  accent: boolean;
}

export type MultiItemIcon = 'image' | 'video' | 'waveform' | 'file' | 'link' | 'layers';

export interface PostItemSummary {
  isMulti: boolean;
  count: number;
  attachmentCount: number;
  linkCount: number;
  icon: MultiItemIcon;
  label: string;
  detailLabel: string;
}

export interface TileCopy {
  title: string;
  excerpt: string;
  domain: string;
  showMediaCaption: boolean;
  genericMedia: boolean;
}

// 10 harmonious architectural hues (restrained mineral tones, zero neon slop).
// Used to derive theme-aware low-chroma archival tints + crisp swatch/contour accents.
const ARCHIVAL_HUES_LIGHT: readonly string[] = [
  '#c85a3a', // terracotta
  '#b57c1e', // ochre
  '#3f874f', // moss
  '#23857d', // verdigris
  '#3168b5', // cobalt
  '#6a54b8', // slate-violet
  '#b14a79', // rosewood
  '#367a99', // cerulean
  '#7e7c2d', // olive
  '#8c5a3c'  // umber
];

const ARCHIVAL_HUES_DARK: readonly string[] = [
  '#e07a5a', // warm terracotta
  '#dca042', // warm ochre
  '#67b678', // sage moss
  '#4eb6ad', // sea verdigris
  '#6c9ce0', // mineral blue
  '#9c88e0', // dusty iris
  '#d97ba4', // muted rose
  '#62adc9', // fjord
  '#b0ae56', // lichen
  '#be8866'  // sienna
];

// Achromatic studio steps for Mono theme — pure grayscale differentiation without color.
const MONO_SWATCHES: readonly string[] = [
  '#1f1f1f',
  '#454545',
  '#686868',
  '#2d2d2d',
  '#565656',
  '#777777',
  '#383838',
  '#606060',
  '#252525',
  '#4f4f4f'
];

const MONO_SURFACES: readonly string[] = [
  '#f8f8f8',
  '#f1f1f1',
  '#f5f5f5',
  '#ededed',
  '#fafafa',
  '#f2f2f2',
  '#f6f6f6',
  '#efefef',
  '#f9f9f9',
  '#f3f3f3'
];

interface ThemeBase {
  dark: boolean;
  mono: boolean;
  canvas: string;
  ink: string;
  inkMuted: string;
  selectedBg: string;
  selectedInk: string;
  selectedMuted: string;
  selectedSkeleton: string;
  washAmount: number;
  hoverAmount: number;
  borderAmount: number;
  contourAmount: number;
  territoryFillAmount: number;
}

const THEME_BASES: Record<BuiltinThemeId, ThemeBase> = {
  light: {
    dark: false,
    mono: false,
    canvas: '#ffffff',
    ink: '#18181b',
    inkMuted: '#52525b',
    selectedBg: '#eef0f6',
    selectedInk: '#18181b',
    selectedMuted: '#474752',
    selectedSkeleton: '#b7bac6',
    washAmount: 0.065,
    hoverAmount: 0.11,
    borderAmount: 0.18,
    contourAmount: 0.42,
    territoryFillAmount: 0.035
  },
  paper: {
    dark: false,
    mono: false,
    canvas: '#fffcf0',
    ink: '#100f0f',
    inkMuted: '#4e4d49',
    selectedBg: '#ebe6d8',
    selectedInk: '#100f0f',
    selectedMuted: '#45433e',
    selectedSkeleton: '#b8b2a2',
    washAmount: 0.075,
    hoverAmount: 0.125,
    borderAmount: 0.2,
    contourAmount: 0.44,
    territoryFillAmount: 0.04
  },
  mono: {
    dark: false,
    mono: true,
    canvas: '#ffffff',
    ink: '#111111',
    inkMuted: '#4a4a4a',
    selectedBg: '#eaeaea',
    selectedInk: '#111111',
    selectedMuted: '#454545',
    selectedSkeleton: '#b2b2b2',
    washAmount: 0.05,
    hoverAmount: 0.1,
    borderAmount: 0.18,
    contourAmount: 0.5,
    territoryFillAmount: 0.03
  },
  dark: {
    dark: true,
    mono: false,
    canvas: '#16181d',
    ink: '#eceef2',
    inkMuted: '#a5abb9',
    selectedBg: '#252935',
    selectedInk: '#f4f6fa',
    selectedMuted: '#bac0ce',
    selectedSkeleton: '#616878',
    washAmount: 0.12,
    hoverAmount: 0.18,
    borderAmount: 0.24,
    contourAmount: 0.52,
    territoryFillAmount: 0.06
  },
  charcoal: {
    dark: true,
    mono: false,
    canvas: '#191816',
    ink: '#eceae2',
    inkMuted: '#b4b1a7',
    selectedBg: '#292723',
    selectedInk: '#f5f3ec',
    selectedMuted: '#c2bfb5',
    selectedSkeleton: '#6c6960',
    washAmount: 0.125,
    hoverAmount: 0.185,
    borderAmount: 0.25,
    contourAmount: 0.54,
    territoryFillAmount: 0.065
  }
};

export interface ResolvedSemanticGridPalette {
  themeKey: BuiltinThemeId;
  dark: boolean;
  mono: boolean;
  canvas: string;
  ink: string;
  inkMuted: string;
  selectedBg: string;
  selectedInk: string;
  selectedMuted: string;
  selectedSkeleton: string;
  hues: readonly string[];
  washAmount: number;
  hoverAmount: number;
  borderAmount: number;
  contourAmount: number;
  territoryFillAmount: number;
  affinity: string | null;
}

export interface CssStyleLookup {
  getPropertyValue(property: string): string;
}

export function parseHexColor(hex?: string | null): [number, number, number] | null {
  if (!hex || typeof hex !== 'string') return null;
  const cleaned = hex.trim().replace(/^#/, '');
  if (/^[0-9a-fA-F]{6}$/.test(cleaned)) {
    return [
      parseInt(cleaned.slice(0, 2), 16),
      parseInt(cleaned.slice(2, 4), 16),
      parseInt(cleaned.slice(4, 6), 16)
    ];
  }
  if (/^[0-9a-fA-F]{3}$/.test(cleaned)) {
    return [
      parseInt(cleaned[0] + cleaned[0], 16),
      parseInt(cleaned[1] + cleaned[1], 16),
      parseInt(cleaned[2] + cleaned[2], 16)
    ];
  }
  return null;
}

function compositeOver(fg: [number, number, number], alpha: number, backdropHex?: string): string {
  const a = Math.max(0, Math.min(1, alpha));
  if (a >= 0.999) return rgbToHex(fg[0], fg[1], fg[2]);
  const bg = parseHexColor(backdropHex) ?? [255, 255, 255];
  return rgbToHex(
    fg[0] * a + bg[0] * (1 - a),
    fg[1] * a + bg[1] * (1 - a),
    fg[2] * a + bg[2] * (1 - a)
  );
}

let probeCtx: CanvasRenderingContext2D | null | undefined;

function getColorProbeContext(): CanvasRenderingContext2D | null {
  if (probeCtx !== undefined) return probeCtx;
  if (typeof document === 'undefined') {
    probeCtx = null;
    return null;
  }
  try {
    const canvas = document.createElement('canvas');
    canvas.width = 1;
    canvas.height = 1;
    probeCtx = canvas.getContext('2d', { willReadFrequently: true });
  } catch {
    probeCtx = null;
  }
  return probeCtx;
}

export function parseCssColor(raw?: string | null, backdropHex?: string): string | null {
  if (!raw || typeof raw !== 'string') return null;
  const trimmed = raw.trim();
  if (!trimmed) return null;
  const lower = trimmed.toLowerCase();
  if (
    lower === 'transparent' ||
    lower === 'currentcolor' ||
    lower === 'inherit' ||
    lower === 'initial' ||
    lower === 'unset' ||
    lower === 'auto' ||
    lower === 'none'
  ) {
    return null;
  }

  const hexRgb = parseHexColor(trimmed);
  if (hexRgb) return rgbToHex(hexRgb[0], hexRgb[1], hexRgb[2]);

  const cleanedHex = trimmed.replace(/^#/, '');
  if (/^[0-9a-fA-F]{8}$/.test(cleanedHex)) {
    const r = parseInt(cleanedHex.slice(0, 2), 16);
    const g = parseInt(cleanedHex.slice(2, 4), 16);
    const b = parseInt(cleanedHex.slice(4, 6), 16);
    const a = parseInt(cleanedHex.slice(6, 8), 16) / 255;
    return compositeOver([r, g, b], a, backdropHex);
  }
  if (/^[0-9a-fA-F]{4}$/.test(cleanedHex)) {
    const r = parseInt(cleanedHex[0] + cleanedHex[0], 16);
    const g = parseInt(cleanedHex[1] + cleanedHex[1], 16);
    const b = parseInt(cleanedHex[2] + cleanedHex[2], 16);
    const a = parseInt(cleanedHex[3] + cleanedHex[3], 16) / 255;
    return compositeOver([r, g, b], a, backdropHex);
  }

  // Parse rgb()/rgba() in both legacy comma and CSS Color 4 space/slash syntaxes.
  const rgbMatch = /^rgba?\(\s*([^)]+)\s*\)$/i.exec(trimmed);
  if (rgbMatch) {
    const parts = rgbMatch[1].replace(/\s*\/\s*/, ' ').split(/[\s,]+/).filter(Boolean);
    if (parts.length === 3 || parts.length === 4) {
      const parseChannel = (tok: string): number => {
        if (tok.endsWith('%')) {
          const n = parseFloat(tok.slice(0, -1));
          return Number.isFinite(n) ? (n / 100) * 255 : NaN;
        }
        return parseFloat(tok);
      };
      const r = parseChannel(parts[0]);
      const g = parseChannel(parts[1]);
      const b = parseChannel(parts[2]);
      const a = parts.length === 4
        ? (parts[3].endsWith('%') ? parseFloat(parts[3].slice(0, -1)) / 100 : parseFloat(parts[3]))
        : 1;
      if (Number.isFinite(r) && Number.isFinite(g) && Number.isFinite(b) && Number.isFinite(a)) {
        return compositeOver([r, g, b], a, backdropHex);
      }
    }
  }

  // Browser fallback for color-mix(), oklch(), hsl(), named colors, etc.
  const ctx = getColorProbeContext();
  if (!ctx) return null;
  if (typeof CSS !== 'undefined' && typeof CSS.supports === 'function' && !CSS.supports('color', trimmed)) {
    return null;
  }
  try {
    ctx.fillStyle = '#010203';
    ctx.fillStyle = trimmed;
    const probeA = ctx.fillStyle;
    ctx.fillStyle = '#fefdfc';
    ctx.fillStyle = trimmed;
    if (probeA !== ctx.fillStyle) return null;
    ctx.clearRect(0, 0, 1, 1);
    if (backdropHex) {
      ctx.fillStyle = backdropHex;
      ctx.fillRect(0, 0, 1, 1);
    }
    ctx.fillStyle = trimmed;
    ctx.fillRect(0, 0, 1, 1);
    const data = ctx.getImageData(0, 0, 1, 1).data;
    if (data[3] === 0) return null;
    return compositeOver([data[0], data[1], data[2]], data[3] / 255, backdropHex);
  } catch {
    return null;
  }
}

function parseStrength(raw?: string | null, fallback = 0): number {
  if (!raw || typeof raw !== 'string') return fallback;
  const trimmed = raw.trim();
  if (!trimmed) return fallback;
  const pct = trimmed.endsWith('%');
  const num = parseFloat(pct ? trimmed.slice(0, -1) : trimmed);
  if (!Number.isFinite(num)) return fallback;
  const scaled = pct ? num / 100 : num;
  return Math.max(0, Math.min(1, scaled));
}

export function resolveSemanticGridPalette(
  themeKey: BuiltinThemeId,
  style?: CssStyleLookup | null,
  options?: { isCustomTheme?: boolean }
): ResolvedSemanticGridPalette {
  const base = THEME_BASES[themeKey] ?? THEME_BASES.light;
  const defaultHues = base.mono ? MONO_SWATCHES : (base.dark ? ARCHIVAL_HUES_DARK : ARCHIVAL_HUES_LIGHT);

  if (!style) {
    return {
      themeKey,
      dark: base.dark,
      mono: base.mono,
      canvas: base.canvas,
      ink: base.ink,
      inkMuted: base.inkMuted,
      selectedBg: base.selectedBg,
      selectedInk: base.selectedInk,
      selectedMuted: base.selectedMuted,
      selectedSkeleton: base.selectedSkeleton,
      hues: defaultHues,
      washAmount: base.washAmount,
      hoverAmount: base.hoverAmount,
      borderAmount: base.borderAmount,
      contourAmount: base.contourAmount,
      territoryFillAmount: base.territoryFillAmount,
      affinity: base.mono ? '#2b2b2b' : null
    };
  }

  const readProp = (name: string) => style.getPropertyValue(name).trim();
  const readColor = (name: string, backdrop?: string) => parseCssColor(readProp(name), backdrop);

  const canvas = readColor('--sg-canvas') ?? readColor('--bg-canvas') ?? base.canvas;
  const dark = relativeLuminance(canvas) < 0.25;
  const fallbackHues = base.mono && !options?.isCustomTheme
    ? MONO_SWATCHES
    : (dark ? ARCHIVAL_HUES_DARK : ARCHIVAL_HUES_LIGHT);

  const ink = readColor('--sg-ink', canvas) ?? readColor('--ink-primary', canvas) ?? base.ink;
  const inkMuted = readColor('--sg-muted', canvas) ?? readColor('--ink-secondary', canvas) ?? base.inkMuted;
  const selectedBg = readColor('--sg-selected-bg', canvas) ?? base.selectedBg;
  const selectedInk = readColor('--sg-selected-ink', selectedBg) ?? base.selectedInk;
  const selectedMuted = readColor('--sg-selected-muted', selectedBg) ?? base.selectedMuted;
  const selectedSkeleton =
    selectedBg === base.selectedBg && selectedInk === base.selectedInk
      ? base.selectedSkeleton
      : mixHex(selectedBg, selectedInk, dark ? 0.26 : 0.22);

  const hues: string[] = [];
  for (let i = 0; i < 10; i++) {
    hues.push(readColor(`--sg-hue-${i}`, canvas) ?? fallbackHues[i]);
  }

  const washAmount = parseStrength(readProp('--sg-wash-strength'), base.washAmount);
  const hoverAmount = parseStrength(readProp('--sg-hover-strength'), base.hoverAmount);
  const territoryFillAmount = parseStrength(readProp('--sg-territory-strength'), base.territoryFillAmount);
  const contourAmount = parseStrength(readProp('--sg-contour-strength'), base.contourAmount);
  const borderAmount = Math.abs(washAmount - base.washAmount) < 1e-6
    ? base.borderAmount
    : Math.min(0.45, Math.max(0.14, washAmount * 2.2));

  const rawAffinity = readProp('--sg-affinity');
  const affinity = rawAffinity ? parseCssColor(rawAffinity, canvas) : (base.mono ? '#2b2b2b' : null);

  const mono =
    base.mono &&
    !options?.isCustomTheme &&
    canvas === base.canvas &&
    Math.abs(washAmount - base.washAmount) < 1e-6 &&
    Math.abs(hoverAmount - base.hoverAmount) < 1e-6 &&
    hues.every((h, idx) => h === MONO_SWATCHES[idx]);

  return {
    themeKey,
    dark,
    mono,
    canvas,
    ink,
    inkMuted,
    selectedBg,
    selectedInk,
    selectedMuted,
    selectedSkeleton,
    hues,
    washAmount,
    hoverAmount,
    borderAmount,
    contourAmount,
    territoryFillAmount,
    affinity
  };
}

export function rgbToHex(r: number, g: number, b: number): string {
  const clampByte = (v: number) => Math.max(0, Math.min(255, Math.round(v)));
  return '#' + [r, g, b].map((v) => clampByte(v).toString(16).padStart(2, '0')).join('');
}

export function mixHex(baseHex: string, tintHex: string, ratio: number): string {
  const a = parseHexColor(baseHex);
  const b = parseHexColor(tintHex);
  if (!a || !b) return baseHex;
  const t = Math.max(0, Math.min(1, ratio));
  return rgbToHex(
    a[0] + (b[0] - a[0]) * t,
    a[1] + (b[1] - a[1]) * t,
    a[2] + (b[2] - a[2]) * t
  );
}

export function relativeLuminance(hex: string): number {
  const rgb = parseHexColor(hex);
  if (!rgb) return 0;
  const [r, g, b] = rgb.map((v) => {
    const c = v / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

export function contrastRatio(hexA: string, hexB: string): number {
  const l1 = relativeLuminance(hexA);
  const l2 = relativeLuminance(hexB);
  const lighter = Math.max(l1, l2);
  const darker = Math.min(l1, l2);
  return (lighter + 0.05) / (darker + 0.05);
}

export function normalizeSlot(slot: number): number {
  if (!Number.isFinite(slot)) return 0;
  const m = Math.trunc(slot) % 10;
  return m < 0 ? m + 10 : m;
}

const paletteTokenCache = new WeakMap<ResolvedSemanticGridPalette, Map<string, TopicColorToken>>();
const builtinPalettes = new Map<BuiltinThemeId, ResolvedSemanticGridPalette>();

function getBuiltinPalette(themeKey: BuiltinThemeId): ResolvedSemanticGridPalette {
  const existing = builtinPalettes.get(themeKey);
  if (existing) return existing;
  const created = resolveSemanticGridPalette(themeKey);
  builtinPalettes.set(themeKey, created);
  return created;
}

function minContrast(surfaces: readonly string[], fg: string): number {
  let worst = Infinity;
  for (const bg of surfaces) {
    const ratio = contrastRatio(bg, fg);
    if (ratio < worst) worst = ratio;
  }
  return worst;
}

function clampMixForContrast(
  baseHex: string,
  tintHex: string,
  desiredRatio: number,
  targetInk: string,
  minRatio: number
): string {
  const direct = mixHex(baseHex, tintHex, desiredRatio);
  if (contrastRatio(direct, targetInk) >= minRatio) return direct;
  if (contrastRatio(baseHex, targetInk) < minRatio) return direct;
  let lo = 0;
  let hi = Math.max(0, Math.min(1, desiredRatio));
  for (let i = 0; i < 14; i++) {
    const mid = (lo + hi) / 2;
    if (contrastRatio(mixHex(baseHex, tintHex, mid), targetInk) >= minRatio) {
      lo = mid;
    } else {
      hi = mid;
    }
  }
  return mixHex(baseHex, tintHex, lo);
}

function ensurePrimaryInk(surfaces: readonly string[], preferred: string, minRatio = 7): string {
  if (minContrast(surfaces, preferred) >= minRatio) return preferred;
  const softDark = '#111111';
  const softLight = '#f5f5f7';
  const darkSoftRatio = minContrast(surfaces, softDark);
  const lightSoftRatio = minContrast(surfaces, softLight);
  if (Math.max(darkSoftRatio, lightSoftRatio) >= minRatio) {
    return darkSoftRatio >= lightSoftRatio ? softDark : softLight;
  }
  const candidates = [preferred, softDark, softLight, '#000000', '#ffffff'];
  let best = preferred;
  let bestRatio = minContrast(surfaces, preferred);
  for (const c of candidates) {
    const r = minContrast(surfaces, c);
    if (r > bestRatio) {
      best = c;
      bestRatio = r;
    }
  }
  return best;
}

function ensureMutedInk(
  surfaces: readonly string[],
  preferred: string,
  primaryInk: string,
  minRatio = 4.5
): string {
  if (minContrast(surfaces, preferred) >= minRatio) return preferred;
  if (minContrast(surfaces, primaryInk) >= minRatio) {
    let lo = 0;
    let hi = 1;
    for (let i = 0; i < 14; i++) {
      const mid = (lo + hi) / 2;
      if (minContrast(surfaces, mixHex(preferred, primaryInk, mid)) >= minRatio) {
        hi = mid;
      } else {
        lo = mid;
      }
    }
    const blended = mixHex(preferred, primaryInk, hi);
    if (minContrast(surfaces, blended) >= minRatio) return blended;
    return primaryInk;
  }
  return primaryInk;
}

export function getTopicColorToken(
  slot: number,
  themeOrPalette: BuiltinThemeId | ResolvedSemanticGridPalette,
  dominantColor?: string,
  preferDominant = false
): TopicColorToken {
  const safeSlot = normalizeSlot(slot);
  const palette = typeof themeOrPalette === 'string'
    ? getBuiltinPalette(themeOrPalette)
    : themeOrPalette;
  const parsedDom = preferDominant ? parseHexColor(dominantColor) : null;
  const domKey = parsedDom ? rgbToHex(parsedDom[0], parsedDom[1], parsedDom[2]) : '';
  const cacheKey = `${safeSlot}:${domKey}`;

  let cache = paletteTokenCache.get(palette);
  if (!cache) {
    cache = new Map();
    paletteTokenCache.set(palette, cache);
  }
  const cached = cache.get(cacheKey);
  if (cached) return cached;

  let result: TopicColorToken;
  if (palette.mono && !parsedDom) {
    const swatch = MONO_SWATCHES[safeSlot];
    const surface = MONO_SURFACES[safeSlot];
    const surfaceHover = mixHex(surface, '#111111', 0.05);
    const border = '#dcdcdc';
    const contour = mixHex('#ffffff', swatch, 0.56);
    const contourActive = '#111111';
    const territoryFill = mixHex('#ffffff', '#111111', 0.025 + (safeSlot % 3) * 0.012);
    const ink = ensurePrimaryInk([surface, surfaceHover], palette.ink, 7);
    const inkMuted = ensureMutedInk([surface, surfaceHover], palette.inkMuted, ink, 4.5);
    const selectedInk = ensurePrimaryInk([palette.selectedBg], palette.selectedInk, 7);
    const selectedMuted = ensureMutedInk([palette.selectedBg], palette.selectedMuted, selectedInk, 4.5);
    result = {
      slot: safeSlot,
      swatch,
      surface,
      surfaceHover,
      border,
      contour,
      contourActive,
      territoryFill,
      ink,
      inkMuted,
      skeleton: '#cccccc',
      skeletonAccent: '#8a8a8a',
      selectedBg: palette.selectedBg,
      selectedInk,
      selectedMuted,
      selectedSkeleton: palette.selectedSkeleton,
      selectedBorder: '#111111',
      affinityStroke: palette.affinity ?? '#2b2b2b'
    };
  } else {
    const hue = domKey || (palette.hues[safeSlot] ?? ARCHIVAL_HUES_LIGHT[safeSlot]);
    const guardInk = palette.dark ? '#f5f5f7' : '#111111';

    // In color perspective mode, slightly enrich surface tint while preserving WCAG AA/AAA ink headroom on both rest and hover.
    const washAmt = parsedDom ? (palette.dark ? 0.22 : 0.14) : palette.washAmount;
    const hoverAmt = parsedDom ? (palette.dark ? 0.3 : 0.2) : palette.hoverAmount;
    const surface = parsedDom
      ? clampMixForContrast(palette.canvas, hue, washAmt, guardInk, 7.8)
      : clampMixForContrast(palette.canvas, hue, washAmt, guardInk, 7.2);
    const surfaceHover = clampMixForContrast(palette.canvas, hue, hoverAmt, guardInk, 7.1);
    const border = mixHex(palette.canvas, hue, palette.borderAmount);
    const contour = mixHex(palette.canvas, hue, palette.contourAmount);
    const contourActive = hue;
    const territoryFill = mixHex(palette.canvas, hue, palette.territoryFillAmount);

    // Guarantee primary (>=7:1) & muted (>=4.5:1) inks hold against BOTH resting and hovered surfaces.
    const ink = ensurePrimaryInk([surface, surfaceHover], palette.ink, 7);
    const inkMuted = ensureMutedInk([surface, surfaceHover], palette.inkMuted, ink, 4.5);

    const skeleton = mixHex(surface, ink, palette.dark ? 0.2 : 0.16);
    const skeletonAccent = mixHex(surface, hue, palette.dark ? 0.55 : 0.45);

    // Calm elevated selection surface anchored to theme tokens (never blinding inverted white/black).
    const selTintAmt = palette.dark ? 0.14 : 0.11;
    const selGuardInk = relativeLuminance(palette.selectedBg) < 0.25 ? '#f5f5f7' : '#111111';
    const selectedBg = clampMixForContrast(palette.selectedBg, hue, selTintAmt, selGuardInk, 7.1);
    const selectedInk = ensurePrimaryInk([selectedBg], palette.selectedInk, 7);
    const selectedMuted = ensureMutedInk([selectedBg], palette.selectedMuted, selectedInk, 4.5);
    const selectedSkeleton = mixHex(selectedBg, selectedInk, palette.dark ? 0.26 : 0.22);
    const selectedBorder = hue;
    const affinityBase = palette.affinity ?? hue;
    const affinityStroke = contrastRatio(palette.canvas, affinityBase) >= 2.6
      ? affinityBase
      : mixHex(affinityBase, palette.ink, 0.35);

    result = {
      slot: safeSlot,
      swatch: hue,
      surface,
      surfaceHover,
      border,
      contour,
      contourActive,
      territoryFill,
      ink,
      inkMuted,
      skeleton,
      skeletonAccent,
      selectedBg,
      selectedInk,
      selectedMuted,
      selectedSkeleton,
      selectedBorder,
      affinityStroke
    };
  }

  cache.set(cacheKey, result);
  return result;
}

export function computeGridMetrics(cols: number, rows: number, cellCount?: number): GridMetrics {
  const safeCols = Number.isFinite(cols) && cols > 0 ? Math.floor(cols) : 0;
  const safeRows = Number.isFinite(rows) && rows > 0 ? Math.floor(rows) : 0;
  const tiny = (cellCount ?? safeCols * safeRows) <= 4;
  const cellWidth = tiny ? 196 : 168;
  const cellHeight = tiny ? 148 : 124;
  const gap = tiny ? 12 : 10;
  const padX = 32;
  const padY = 32;
  const stepX = cellWidth + gap;
  const stepY = cellHeight + gap;

  if (safeCols === 0 || safeRows === 0) {
    return {
      cols: 0,
      rows: 0,
      cellWidth,
      cellHeight,
      gap,
      padX,
      padY,
      stepX,
      stepY,
      worldWidth: 0,
      worldHeight: 0
    };
  }

  const worldWidth = padX * 2 + safeCols * cellWidth + (safeCols - 1) * gap;
  const worldHeight = padY * 2 + safeRows * cellHeight + (safeRows - 1) * gap;
  return {
    cols: safeCols,
    rows: safeRows,
    cellWidth,
    cellHeight,
    gap,
    padX,
    padY,
    stepX,
    stepY,
    worldWidth,
    worldHeight
  };
}

export function cellRect(col: number, row: number, metrics: GridMetrics): CellBox {
  const x = metrics.padX + col * metrics.stepX;
  const y = metrics.padY + row * metrics.stepY;
  return {
    x,
    y,
    width: metrics.cellWidth,
    height: metrics.cellHeight,
    cx: x + metrics.cellWidth / 2,
    cy: y + metrics.cellHeight / 2
  };
}

export function scaleMetrics(metrics: GridMetrics, scale: number): GridMetrics {
  const s = Number.isFinite(scale) && scale > 0 ? scale : 1;
  const cellWidth = metrics.cellWidth * s;
  const cellHeight = metrics.cellHeight * s;
  const gap = metrics.gap * s;
  const padX = metrics.padX * s;
  const padY = metrics.padY * s;
  return {
    cols: metrics.cols,
    rows: metrics.rows,
    cellWidth,
    cellHeight,
    gap,
    padX,
    padY,
    stepX: cellWidth + gap,
    stepY: cellHeight + gap,
    worldWidth: metrics.worldWidth * s,
    worldHeight: metrics.worldHeight * s
  };
}

export function scaledCellRect(col: number, row: number, metrics: GridMetrics, scale: number): CellBox {
  const s = Number.isFinite(scale) && scale > 0 ? scale : 1;
  const raw = cellRect(col, row, metrics);
  const x = Math.round(raw.x * s);
  const y = Math.round(raw.y * s);
  const x2 = Math.round((raw.x + raw.width) * s);
  const y2 = Math.round((raw.y + raw.height) * s);
  const width = Math.max(1, x2 - x);
  const height = Math.max(1, y2 - y);
  return {
    x,
    y,
    width,
    height,
    cx: x + width / 2,
    cy: y + height / 2
  };
}

export function visibleCellsForViewport<T extends SemanticGridCoord & { item_id: string }>(
  cells: readonly T[],
  metrics: GridMetrics,
  camera: CameraState,
  viewport: ViewportSize,
  opts?: { overscanPx?: number; pinnedIds?: ReadonlySet<string> }
): T[] {
  if (cells.length === 0 || viewport.width <= 0 || viewport.height <= 0 || metrics.worldWidth <= 0) {
    return [...cells];
  }
  const s = Number.isFinite(camera.scale) && camera.scale > 0 ? camera.scale : 1;
  const pad = opts?.overscanPx ?? 240;
  const minX = -pad;
  const minY = -pad;
  const maxX = viewport.width + pad;
  const maxY = viewport.height + pad;
  const pinned = opts?.pinnedIds;

  const out: T[] = [];
  for (const cell of cells) {
    if (pinned?.has(cell.item_id)) {
      out.push(cell);
      continue;
    }
    const raw = cellRect(cell.col, cell.row, metrics);
    const sx = raw.x * s + camera.tx;
    const sy = raw.y * s + camera.ty;
    const sw = raw.width * s;
    const sh = raw.height * s;
    if (sx + sw >= minX && sx <= maxX && sy + sh >= minY && sy <= maxY) {
      out.push(cell);
    }
  }
  return out;
}

function finiteOr(v: number, fallback: number): number {
  return Number.isFinite(v) ? v : fallback;
}

export function zoomBounds(baseScale: number): { minScale: number; maxScale: number } {
  const safeBase = Number.isFinite(baseScale) && baseScale > 0 ? baseScale : 1;
  return {
    minScale: Math.max(0.18, safeBase * 0.72),
    maxScale: Math.max(safeBase * 4.0, 2.6)
  };
}

export function fitCamera(
  metrics: GridMetrics,
  viewport: ViewportSize,
  padding = 20
): { camera: CameraState; baseScale: number } {
  const vw = Number.isFinite(viewport.width) && viewport.width > 0 ? viewport.width : 0;
  const vh = Number.isFinite(viewport.height) && viewport.height > 0 ? viewport.height : 0;
  if (vw === 0 || vh === 0 || metrics.worldWidth <= 0 || metrics.worldHeight <= 0) {
    return { camera: { tx: 0, ty: 0, scale: 1 }, baseScale: 1 };
  }

  const availW = Math.max(40, vw - padding * 2);
  const availH = Math.max(40, vh - padding * 2);
  const rawScale = Math.min(availW / metrics.worldWidth, availH / metrics.worldHeight);
  // Cap fit scale on tiny 1-3 item grids so cards remain calm & proportional instead of giant billboards.
  const baseScale = Math.max(0.22, Math.min(1.45, finiteOr(rawScale, 1)));
  const tx = (vw - metrics.worldWidth * baseScale) / 2;
  const ty = (vh - metrics.worldHeight * baseScale) / 2;
  return {
    camera: {
      tx: finiteOr(tx, 0),
      ty: finiteOr(ty, 0),
      scale: baseScale
    },
    baseScale
  };
}

export function zoomMultiplier(scale: number, baseScale: number): number {
  if (!Number.isFinite(scale) || !Number.isFinite(baseScale) || baseScale <= 0) return 1;
  return Math.max(0.5, scale / baseScale);
}

export function formatZoomMultiplier(multiplier: number): string {
  const safe = Number.isFinite(multiplier) && multiplier > 0 ? multiplier : 1;
  const nearest = Math.round(safe);
  if (Math.abs(safe - nearest) < 0.08 && nearest >= 1) {
    return `${nearest}×`;
  }
  return `${safe.toFixed(1)}×`;
}

export function lodTierForZoom(
  multiplier: number,
  renderedCellWidth?: number,
  cellCount?: number
): LodTier {
  const safe = Number.isFinite(multiplier) ? multiplier : 1;
  let tier: LodTier = safe >= 2.45 ? 3 : safe >= 1.45 ? 2 : 1;
  // On very small grids (1-4 items), 1x fit already renders large spacious cards: promote detail naturally.
  if (cellCount !== undefined && cellCount > 0 && cellCount <= 4 && renderedCellWidth !== undefined && Number.isFinite(renderedCellWidth)) {
    if (renderedCellWidth >= 270) tier = 3;
    else if (renderedCellWidth >= 195 && tier < 2) tier = 2;
  }
  return tier;
}

export function stepZoomMultiplier(currentMultiplier: number, direction: 1 | -1): number {
  const safe = Number.isFinite(currentMultiplier) && currentMultiplier > 0 ? currentMultiplier : 1;
  const stops = [1, 2, 3];
  if (direction > 0) {
    for (const s of stops) {
      if (s > safe + 0.12) return s;
    }
    return stops[stops.length - 1];
  }
  for (let i = stops.length - 1; i >= 0; i--) {
    if (stops[i] < safe - 0.12) return stops[i];
  }
  return stops[0];
}

export function clampCamera(
  camera: CameraState,
  metrics: GridMetrics,
  viewport: ViewportSize
): CameraState {
  const vw = Number.isFinite(viewport.width) && viewport.width > 0 ? viewport.width : 0;
  const vh = Number.isFinite(viewport.height) && viewport.height > 0 ? viewport.height : 0;
  const scale = Number.isFinite(camera.scale) && camera.scale > 0 ? camera.scale : 1;
  if (vw === 0 || vh === 0 || metrics.worldWidth <= 0 || metrics.worldHeight <= 0) {
    return { tx: 0, ty: 0, scale };
  }

  const scaledW = metrics.worldWidth * scale;
  const scaledH = metrics.worldHeight * scale;
  const marginX = Math.min(vw * 0.24, 120);
  const marginY = Math.min(vh * 0.24, 100);

  let tx: number;
  if (scaledW <= vw) {
    tx = (vw - scaledW) / 2;
  } else {
    const minTx = vw - scaledW - marginX;
    const maxTx = marginX;
    tx = Math.max(minTx, Math.min(maxTx, finiteOr(camera.tx, 0)));
  }

  let ty: number;
  if (scaledH <= vh) {
    ty = (vh - scaledH) / 2;
  } else {
    const minTy = vh - scaledH - marginY;
    const maxTy = marginY;
    ty = Math.max(minTy, Math.min(maxTy, finiteOr(camera.ty, 0)));
  }

  return { tx, ty, scale };
}

export function panCamera(
  camera: CameraState,
  dx: number,
  dy: number,
  metrics: GridMetrics,
  viewport: ViewportSize
): CameraState {
  return clampCamera(
    {
      tx: finiteOr(camera.tx, 0) + finiteOr(dx, 0),
      ty: finiteOr(camera.ty, 0) + finiteOr(dy, 0),
      scale: camera.scale
    },
    metrics,
    viewport
  );
}

export function zoomAroundPoint(
  camera: CameraState,
  targetScale: number,
  anchorX: number,
  anchorY: number,
  metrics: GridMetrics,
  viewport: ViewportSize,
  baseScale: number
): CameraState {
  const { minScale, maxScale } = zoomBounds(baseScale);
  const oldScale = Number.isFinite(camera.scale) && camera.scale > 0 ? camera.scale : baseScale || 1;
  const nextScale = Math.max(minScale, Math.min(maxScale, finiteOr(targetScale, oldScale)));
  const ax = finiteOr(anchorX, viewport.width / 2);
  const ay = finiteOr(anchorY, viewport.height / 2);
  const worldX = (ax - finiteOr(camera.tx, 0)) / oldScale;
  const worldY = (ay - finiteOr(camera.ty, 0)) / oldScale;
  const tx = ax - worldX * nextScale;
  const ty = ay - worldY * nextScale;
  return clampCamera({ tx, ty, scale: nextScale }, metrics, viewport);
}

export function fitTopicCamera(
  bounds: SemanticGridBounds,
  metrics: GridMetrics,
  viewport: ViewportSize,
  baseScale: number,
  padding = 44
): CameraState {
  const vw = Number.isFinite(viewport.width) && viewport.width > 0 ? viewport.width : 0;
  const vh = Number.isFinite(viewport.height) && viewport.height > 0 ? viewport.height : 0;
  if (vw === 0 || vh === 0 || metrics.worldWidth <= 0 || metrics.worldHeight <= 0) {
    return { tx: 0, ty: 0, scale: baseScale || 1 };
  }

  const topLeft = cellRect(bounds.min_col, bounds.min_row, metrics);
  const bottomRight = cellRect(bounds.max_col, bounds.max_row, metrics);
  const boxX = topLeft.x;
  const boxY = topLeft.y;
  const boxW = Math.max(metrics.cellWidth, bottomRight.x + bottomRight.width - boxX);
  const boxH = Math.max(metrics.cellHeight, bottomRight.y + bottomRight.height - boxY);

  const availW = Math.max(80, vw - padding * 2);
  const availH = Math.max(80, vh - padding * 2);
  const { minScale, maxScale } = zoomBounds(baseScale);
  // Keep framed topic crisp without over-zooming single-cell topics past ~2.4x.
  const desired = Math.min(availW / boxW, availH / boxH);
  const maxTopicScale = Math.min(maxScale, Math.max(baseScale * 2.5, 1.85));
  const scale = Math.max(Math.max(minScale, baseScale), Math.min(maxTopicScale, finiteOr(desired, baseScale)));

  const boxCx = boxX + boxW / 2;
  const boxCy = boxY + boxH / 2;
  const tx = vw / 2 - boxCx * scale;
  const ty = vh / 2 - boxCy * scale;
  return clampCamera({ tx, ty, scale }, metrics, viewport);
}

export function focusCellCamera(
  coord: SemanticGridCoord,
  camera: CameraState,
  metrics: GridMetrics,
  viewport: ViewportSize,
  centerAlways = false
): CameraState {
  const vw = Number.isFinite(viewport.width) && viewport.width > 0 ? viewport.width : 0;
  const vh = Number.isFinite(viewport.height) && viewport.height > 0 ? viewport.height : 0;
  if (vw === 0 || vh === 0 || metrics.worldWidth <= 0 || metrics.worldHeight <= 0) {
    return camera;
  }

  const box = cellRect(coord.col, coord.row, metrics);
  const scale = Number.isFinite(camera.scale) && camera.scale > 0 ? camera.scale : 1;
  const screenLeft = box.x * scale + camera.tx;
  const screenTop = box.y * scale + camera.ty;
  const screenRight = (box.x + box.width) * scale + camera.tx;
  const screenBottom = (box.y + box.height) * scale + camera.ty;

  if (centerAlways) {
    return clampCamera(
      {
        tx: vw / 2 - box.cx * scale,
        ty: vh / 2 - box.cy * scale,
        scale
      },
      metrics,
      viewport
    );
  }

  const marginX = Math.min(56, vw * 0.14);
  const marginY = Math.min(56, vh * 0.14);
  let dx = 0;
  let dy = 0;
  if (screenRight - screenLeft > vw - marginX * 2) {
    dx = vw / 2 - (screenLeft + screenRight) / 2;
  } else if (screenLeft < marginX) {
    dx = marginX - screenLeft;
  } else if (screenRight > vw - marginX) {
    dx = (vw - marginX) - screenRight;
  }

  if (screenBottom - screenTop > vh - marginY * 2) {
    dy = vh / 2 - (screenTop + screenBottom) / 2;
  } else if (screenTop < marginY) {
    dy = marginY - screenTop;
  } else if (screenBottom > vh - marginY) {
    dy = (vh - marginY) - screenBottom;
  }

  if (dx === 0 && dy === 0) return camera;
  return panCamera(camera, dx, dy, metrics, viewport);
}

export function reframeCameraOnResize(
  camera: CameraState,
  prevViewport: ViewportSize,
  nextViewport: ViewportSize,
  metrics: GridMetrics,
  prevBaseScale: number,
  opts: {
    userMovedCamera: boolean;
    selectedCell?: SemanticGridCoord | null;
    activeTopicBounds?: SemanticGridBounds | null;
  }
): { camera: CameraState; baseScale: number; shouldAnimate: boolean } {
  const fitted = fitCamera(metrics, nextViewport, 22);
  const hadSize = prevViewport.width > 0 && prevViewport.height > 0;
  if (!hadSize || metrics.worldWidth <= 0) {
    return { camera: fitted.camera, baseScale: fitted.baseScale, shouldAnimate: false };
  }

  const prevMult = zoomMultiplier(camera.scale, prevBaseScale);
  const nearFit = Math.abs(prevMult - 1) < 0.08;

  if ((!opts.userMovedCamera || nearFit) && !opts.activeTopicBounds) {
    const fit = opts.selectedCell ? focusCellCamera(opts.selectedCell, fitted.camera, metrics, nextViewport) : fitted.camera;
    return { camera: fit, baseScale: fitted.baseScale, shouldAnimate: true };
  }

  if (opts.activeTopicBounds && !opts.selectedCell) {
    const topicCam = fitTopicCamera(opts.activeTopicBounds, metrics, nextViewport, fitted.baseScale, 42);
    return { camera: topicCam, baseScale: fitted.baseScale, shouldAnimate: true };
  }

  // Keep world scale steady (clamped to new bounds) and anchor the visual center so opening/closing
  // the detail inspector shifts the canvas cleanly without unexpected zoom jumps or right-edge clipping.
  const nextBounds = zoomBounds(fitted.baseScale);
  const oldScale = Number.isFinite(camera.scale) && camera.scale > 0 ? camera.scale : fitted.baseScale;
  const nextScale = Math.max(nextBounds.minScale, Math.min(nextBounds.maxScale, oldScale));
  const worldCenterX = (prevViewport.width / 2 - finiteOr(camera.tx, 0)) / oldScale;
  const worldCenterY = (prevViewport.height / 2 - finiteOr(camera.ty, 0)) / oldScale;
  let nextCam = clampCamera(
    {
      tx: nextViewport.width / 2 - worldCenterX * nextScale,
      ty: nextViewport.height / 2 - worldCenterY * nextScale,
      scale: nextScale
    },
    metrics,
    nextViewport
  );

  if (opts.selectedCell) {
    nextCam = focusCellCamera(opts.selectedCell, nextCam, metrics, nextViewport, false);
  }

  return { camera: nextCam, baseScale: fitted.baseScale, shouldAnimate: true };
}

// ---------- Territory Contours & Inter-Cluster Boundaries ----------

interface DirectedEdge {
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  used: boolean;
}

function pointKey(x: number, y: number): string {
  return `${x},${y}`;
}

function roundedPolygonPath(points: [number, number][], radius: number): string {
  const n = points.length;
  if (n < 3) return '';
  const parts: string[] = [];
  for (let i = 0; i < n; i++) {
    const prev = points[(i - 1 + n) % n];
    const curr = points[i];
    const next = points[(i + 1) % n];
    const dx1 = curr[0] - prev[0];
    const dy1 = curr[1] - prev[1];
    const len1 = Math.hypot(dx1, dy1);
    const dx2 = next[0] - curr[0];
    const dy2 = next[1] - curr[1];
    const len2 = Math.hypot(dx2, dy2);
    const r = Math.min(radius, len1 * 0.4, len2 * 0.4);
    const p1x = curr[0] - (dx1 / (len1 || 1)) * r;
    const p1y = curr[1] - (dy1 / (len1 || 1)) * r;
    const p2x = curr[0] + (dx2 / (len2 || 1)) * r;
    const p2y = curr[1] + (dy2 / (len2 || 1)) * r;
    if (i === 0) {
      parts.push(`M ${p1x.toFixed(2)} ${p1y.toFixed(2)}`);
    } else {
      parts.push(`L ${p1x.toFixed(2)} ${p1y.toFixed(2)}`);
    }
    parts.push(`Q ${curr[0].toFixed(2)} ${curr[1].toFixed(2)} ${p2x.toFixed(2)} ${p2y.toFixed(2)}`);
  }
  parts.push('Z');
  return parts.join(' ');
}

function traceLoops(edges: DirectedEdge[]): [number, number][][] {
  const byStart = new Map<string, DirectedEdge[]>();
  for (const edge of edges) {
    const k = pointKey(edge.x1, edge.y1);
    const list = byStart.get(k);
    if (list) list.push(edge);
    else byStart.set(k, [edge]);
  }

  const loops: [number, number][][] = [];
  for (const startEdge of edges) {
    if (startEdge.used) continue;
    const raw: [number, number][] = [];
    let current: DirectedEdge | undefined = startEdge;
    let guard = 0;
    const limit = edges.length + 2;

    while (current && !current.used && guard++ < limit) {
      current.used = true;
      raw.push([current.x1, current.y1]);
      const nextKey = pointKey(current.x2, current.y2);
      const candidates = (byStart.get(nextKey) ?? []).filter((e) => !e.used);
      if (candidates.length === 0) break;
      if (candidates.length === 1) {
        current = candidates[0];
      } else {
        // Right-hand turn in screen coordinates (y-down) prevents pinch loops from crossing.
        const inDx = Math.sign(current.x2 - current.x1);
        const inDy = Math.sign(current.y2 - current.y1);
        const rightDx = -inDy;
        const rightDy = inDx;
        current = candidates.find(
          (e) => Math.sign(e.x2 - e.x1) === rightDx && Math.sign(e.y2 - e.y1) === rightDy
        ) ?? candidates[0];
      }
    }

    if (raw.length < 3) continue;

    // Simplify collinear vertices.
    const simplified: [number, number][] = [];
    for (let i = 0; i < raw.length; i++) {
      const prev = raw[(i - 1 + raw.length) % raw.length];
      const curr = raw[i];
      const next = raw[(i + 1) % raw.length];
      const cross = (curr[0] - prev[0]) * (next[1] - curr[1]) - (curr[1] - prev[1]) * (next[0] - curr[0]);
      if (cross !== 0) simplified.push(curr);
    }
    if (simplified.length >= 3) loops.push(simplified);
  }

  return loops;
}

function insetOrthogonalLoop(points: [number, number][], inset: number): [number, number][] {
  const n = points.length;
  if (n < 3 || inset <= 0) return points;
  const out: [number, number][] = [];
  for (let i = 0; i < n; i++) {
    const prev = points[(i - 1 + n) % n];
    const curr = points[i];
    const next = points[(i + 1) % n];
    const ux1 = Math.sign(curr[0] - prev[0]);
    const uy1 = Math.sign(curr[1] - prev[1]);
    const ux2 = Math.sign(next[0] - curr[0]);
    const uy2 = Math.sign(next[1] - curr[1]);
    // For clockwise outer loops and CCW interior hole loops in y-down space,
    // (-uy, ux) always points strictly INTO the territory interior.
    const nx1 = -uy1;
    const ny1 = ux1;
    const nx2 = -uy2;
    const ny2 = ux2;
    out.push([curr[0] + (nx1 + nx2) * inset, curr[1] + (ny1 + ny2) * inset]);
  }
  return out;
}

export function computeTerritoryGeometry(
  cells: readonly Pick<SemanticGridCell, 'col' | 'row' | 'topic_id'>[],
  metrics: GridMetrics,
  scale = 1
): { contours: Map<string, TerritoryContour>; boundaries: TerritorySegment[] } {
  const contours = new Map<string, TerritoryContour>();
  const boundaries: TerritorySegment[] = [];
  if (cells.length === 0 || metrics.cols === 0 || metrics.rows === 0) {
    return { contours, boundaries };
  }

  const m = scale === 1 ? metrics : scaleMetrics(metrics, scale);
  const gridMap = new Map<string, string>();
  const byTopic = new Map<string, Pick<SemanticGridCell, 'col' | 'row' | 'topic_id'>[]>();
  for (const cell of cells) {
    gridMap.set(pointKey(cell.col, cell.row), cell.topic_id);
    const list = byTopic.get(cell.topic_id);
    if (list) list.push(cell);
    else byTopic.set(cell.topic_id, [cell]);
  }

  const gx = (c: number) => m.padX + c * m.stepX - m.gap / 2;
  const gy = (r: number) => m.padY + r * m.stepY - m.gap / 2;

  // Inter-cluster boundary segments (kept for geometric analysis & tests).
  for (const cell of cells) {
    const rightTopic = gridMap.get(pointKey(cell.col + 1, cell.row));
    if (rightTopic !== undefined && rightTopic !== cell.topic_id) {
      const x = gx(cell.col + 1);
      boundaries.push({
        x1: x,
        y1: gy(cell.row),
        x2: x,
        y2: gy(cell.row + 1),
        topicA: cell.topic_id,
        topicB: rightTopic
      });
    }
    const downTopic = gridMap.get(pointKey(cell.col, cell.row + 1));
    if (downTopic !== undefined && downTopic !== cell.topic_id) {
      const y = gy(cell.row + 1);
      boundaries.push({
        x1: gx(cell.col),
        y1: y,
        x2: gx(cell.col + 1),
        y2: y,
        topicA: cell.topic_id,
        topicB: downTopic
      });
    }
  }

  // Per-topic closed inset territory outlines: each territory pulls strictly inward from the shared
  // gutter centerline so adjacent contours NEVER overlap or layer under/over one another at any zoom.
  const halfGap = m.gap / 2;
  const cellMargin = Math.max(0.6, Math.min(halfGap * 0.45, 5.0));
  const inset = Math.min(halfGap * 0.88, Math.max(0.85, halfGap - cellMargin));
  const cornerRadius = Math.max(4, Math.min(12, cellMargin + 5.5));

  for (const [topicId, topicCells] of byTopic.entries()) {
    const edges: DirectedEdge[] = [];
    for (const c of topicCells) {
      if (gridMap.get(pointKey(c.col, c.row - 1)) !== topicId) {
        edges.push({ x1: c.col, y1: c.row, x2: c.col + 1, y2: c.row, used: false });
      }
      if (gridMap.get(pointKey(c.col + 1, c.row)) !== topicId) {
        edges.push({ x1: c.col + 1, y1: c.row, x2: c.col + 1, y2: c.row + 1, used: false });
      }
      if (gridMap.get(pointKey(c.col, c.row + 1)) !== topicId) {
        edges.push({ x1: c.col + 1, y1: c.row + 1, x2: c.col, y2: c.row + 1, used: false });
      }
      if (gridMap.get(pointKey(c.col - 1, c.row)) !== topicId) {
        edges.push({ x1: c.col, y1: c.row + 1, x2: c.col, y2: c.row, used: false });
      }
    }

    const loops = traceLoops(edges);
    const paths: string[] = [];
    for (const loop of loops) {
      const worldPoints: [number, number][] = loop.map(([c, r]) => [gx(c), gy(r)]);
      const insetPoints = insetOrthogonalLoop(worldPoints, inset);
      const d = roundedPolygonPath(insetPoints, cornerRadius);
      if (d) paths.push(d);
    }
    contours.set(topicId, { topicId, paths, fillPaths: paths });
  }

  return { contours, boundaries };
}

// ---------- Floating 1x Island Labels ----------

export function islandLabelOpacity(multiplier: number): number {
  const safe = Number.isFinite(multiplier) ? multiplier : 1;
  if (safe <= 1.15) return 1;
  if (safe >= 1.42) return 0;
  return Number(((1.42 - safe) / (1.42 - 1.15)).toFixed(3));
}

export function computeIslandLabels(
  topics: readonly SemanticGridTopic[],
  metrics: GridMetrics,
  scale = 1
): IslandLabelLayout[] {
  if (topics.length <= 1 || metrics.worldWidth <= 0 || metrics.worldHeight <= 0 ||
    metrics.cellWidth * scale < 104 || metrics.cellHeight * scale < 72) {
    return [];
  }

  const placed: IslandLabelLayout[] = [];
  for (const topic of topics) {
    if (topic.count <= 0) continue;
    const anchorCol = Number.isFinite(topic.anchor?.col) ? topic.anchor.col : topic.centroid.col;
    const anchorRow = Number.isFinite(topic.anchor?.row) ? topic.anchor.row : topic.centroid.row;
    const { cx: x, cy: y, width } = scaledCellRect(anchorCol, anchorRow, metrics, scale);
    const maxWidth = Math.min(170, width - 8);
    if (placed.some(prev => Math.abs(prev.x - x) < (maxWidth + prev.maxWidth) / 2 && Math.abs(prev.y - y) < 30)) continue;

    placed.push({
      topicId: topic.id,
      label: topic.label,
      count: topic.count,
      x,
      y,
      maxWidth,
      colorSlot: topic.color_slot,
      dominantColor: topic.dominant_color
    });
  }
  return placed;
}

// ---------- Live Spatial Affinity Overlay ----------

function borderPointToward(box: CellBox, targetX: number, targetY: number): { x: number; y: number } {
  const vx = targetX - box.cx;
  const vy = targetY - box.cy;
  const hw = box.width / 2;
  const hh = box.height / 2;
  const tx = Math.abs(vx) > 1e-6 ? hw / Math.abs(vx) : Infinity;
  const ty = Math.abs(vy) > 1e-6 ? hh / Math.abs(vy) : Infinity;
  const t = Math.min(1, tx, ty);
  if (!Number.isFinite(t)) return { x: box.cx, y: box.cy };
  return {
    x: box.cx + vx * t,
    y: box.cy + vy * t
  };
}

export function computeAffinityArcs(
  source: SemanticGridCell | null | undefined,
  cellById: ReadonlyMap<string, SemanticGridCell>,
  metrics: GridMetrics,
  matchingIds: ReadonlySet<string>,
  hasFilter: boolean,
  scale = 1
): AffinityArc[] {
  if (!source || !source.related?.length || metrics.worldWidth <= 0) return [];
  const s = Number.isFinite(scale) && scale > 0 ? scale : 1;
  const m = s === 1 ? metrics : scaleMetrics(metrics, s);
  const boxOf = (col: number, row: number) =>
    s === 1 ? cellRect(col, row, metrics) : scaledCellRect(col, row, metrics, s);
  const srcBox = boxOf(source.col, source.row);
  const arcs: AffinityArc[] = [];

  for (let i = 0; i < source.related.length; i++) {
    const rel = source.related[i];
    const target = cellById.get(rel.item_id);
    if (!target || target.item_id === source.item_id) continue;
    const dstBox = boxOf(target.col, target.row);
    const dx = dstBox.cx - srcBox.cx;
    const dy = dstBox.cy - srcBox.cy;
    const dist = Math.hypot(dx, dy);
    if (dist < 1) continue;

    // Balanced perpendicular bend: tight for adjacent neighbors, outer-gutter bias for same-column arcs.
    const sameCol = Math.abs(dx) < 1;
    const sameRow = Math.abs(dy) < 1;
    const adjacent = dist <= Math.max(m.stepX, m.stepY) * 1.2;
    let bendSign = i % 2 === 0 ? 1 : -1;
    if (sameCol) {
      bendSign = srcBox.cx < m.worldWidth / 2 ? -1 : 1;
      if (i % 2 === 1 && dist > m.stepY * 1.5) bendSign *= 1.18;
    } else if (sameRow) {
      bendSign = srcBox.cy < m.worldHeight / 2 ? -1 : 1;
    }
    const rawBend = adjacent
      ? Math.min(22 * s, Math.max(8, dist * 0.11))
      : Math.min(48 * s, Math.max(14, dist * 0.14));
    const bend = rawBend * bendSign;
    const mx = (srcBox.cx + dstBox.cx) / 2;
    const my = (srcBox.cy + dstBox.cy) / 2;
    const nx = -dy / dist;
    const ny = dx / dist;
    const edgePad = Math.max(8, 12 * s);
    const ctrlX = Math.max(edgePad, Math.min(m.worldWidth - edgePad, mx + nx * bend));
    const ctrlY = Math.max(edgePad, Math.min(m.worldHeight - edgePad, my + ny * bend));

    // Dock start and end points cleanly on each cell's border frame so threads & dots never cover card text.
    const start = borderPointToward(srcBox, ctrlX, ctrlY);
    const end = borderPointToward(dstBox, ctrlX, ctrlY);

    arcs.push({
      sourceId: source.item_id,
      targetId: target.item_id,
      topicId: source.topic_id,
      targetTopicId: target.topic_id,
      score: Number.isFinite(rel.score) ? Math.max(0, Math.min(1, rel.score)) : 0.5,
      crossCluster: target.topic_id !== source.topic_id,
      outsideFilter: hasFilter && !matchingIds.has(target.item_id),
      path: `M ${start.x.toFixed(1)} ${start.y.toFixed(1)} Q ${ctrlX.toFixed(1)} ${ctrlY.toFixed(1)} ${end.x.toFixed(1)} ${end.y.toFixed(1)}`,
      x1: start.x,
      y1: start.y,
      x2: end.x,
      y2: end.y
    });
  }
  return arcs;
}

// ---------- Search & Topic Filtering + Outside-Filter Related Classification ----------

function cellSearchHaystack(cell: SemanticGridCell, topic?: SemanticGridTopic): string {
  const parts: string[] = [
    cell.title,
    cell.full_title,
    cell.excerpt,
    cell.kind,
    cell.item.body ?? '',
    cell.item.channel_slug ?? '',
    cell.item.author_name ?? '',
    cell.item.source_device ?? ''
  ];
  if (topic) {
    parts.push(topic.label, topic.summary, ...topic.terms);
  }
  if (cell.item.tags?.length) {
    for (const t of cell.item.tags) parts.push(t.name);
  }
  if (cell.item.attachments?.length) {
    for (const a of cell.item.attachments) {
      parts.push(a.filename, a.kind, a.extracted_text ?? '');
      if (a.tags?.length) for (const t of a.tags) parts.push(t.name);
    }
  }
  if (cell.item.links?.length) {
    for (const l of cell.item.links) {
      parts.push(l.domain, l.title ?? '', l.description ?? '', l.site_name ?? '');
    }
  }
  return parts.join(' ').toLowerCase();
}

export function filterSemanticCells(
  cells: readonly SemanticGridCell[],
  topics: readonly SemanticGridTopic[],
  opts: { topicId: string | null; query: string }
): SemanticFilterResult {
  const topicById = new Map(topics.map((t) => [t.id, t]));
  const topicMatchCounts = new Map<string, number>();
  for (const t of topics) topicMatchCounts.set(t.id, 0);

  const trimmed = opts.query.trim().toLowerCase();
  const tokens = trimmed ? trimmed.split(/\s+/).filter(Boolean) : [];
  const hasTopic = !!opts.topicId;
  const hasQuery = tokens.length > 0;
  const hasFilter = hasTopic || hasQuery;
  const matchingIds = new Set<string>();

  for (const cell of cells) {
    const queryMatches = !hasQuery || (() => {
      const hay = cellSearchHaystack(cell, topicById.get(cell.topic_id));
      return tokens.every((tok) => hay.includes(tok));
    })();

    if (queryMatches) {
      topicMatchCounts.set(cell.topic_id, (topicMatchCounts.get(cell.topic_id) ?? 0) + 1);
    }
    if (queryMatches && (!hasTopic || cell.topic_id === opts.topicId)) {
      matchingIds.add(cell.item_id);
    }
  }

  return {
    matchingIds,
    topicMatchCounts,
    matchCount: matchingIds.size,
    hasFilter
  };
}

export function classifyRelatedItems(
  cell: SemanticGridCell | null | undefined,
  cellById: ReadonlyMap<string, SemanticGridCell>,
  topicById: ReadonlyMap<string, SemanticGridTopic>,
  matchingIds: ReadonlySet<string>,
  hasFilter: boolean
): ClassifiedRelated[] {
  if (!cell?.related?.length) return [];
  const out: ClassifiedRelated[] = [];
  for (const rel of cell.related) {
    const targetCell = cellById.get(rel.item_id);
    const topic = topicById.get(rel.topic_id) ?? (targetCell ? topicById.get(targetCell.topic_id) : undefined);
    out.push({
      ...rel,
      title: rel.title || targetCell?.full_title || targetCell?.title || 'Untitled item',
      outsideFilter: hasFilter && !matchingIds.has(rel.item_id),
      crossCluster: (targetCell?.topic_id ?? rel.topic_id) !== cell.topic_id,
      targetCell,
      topic
    });
  }
  return out;
}

// ---------- 2D Physical Neighbor Keyboard Navigation ----------

export function findNeighborCell(
  current: SemanticGridCell | null | undefined,
  direction: ArrowDirection,
  cells: readonly SemanticGridCell[],
  matchingIds?: ReadonlySet<string>
): SemanticGridCell | null {
  if (!cells.length) return null;
  if (!current) {
    if (matchingIds && matchingIds.size > 0) {
      return cells.find((c) => matchingIds.has(c.item_id)) ?? cells[0];
    }
    return cells[0];
  }

  const pickFrom = (pool: readonly SemanticGridCell[]): SemanticGridCell | null => {
    let bestSameAxis: SemanticGridCell | null = null;
    let bestSameAxisDist = Infinity;
    let bestCone: SemanticGridCell | null = null;
    let bestConeScore = Infinity;

    for (const candidate of pool) {
      if (candidate.item_id === current.item_id) continue;
      const dc = candidate.col - current.col;
      const dr = candidate.row - current.row;

      let primary = 0;
      let cross = 0;
      if (direction === 'right') {
        primary = dc;
        cross = Math.abs(dr);
      } else if (direction === 'left') {
        primary = -dc;
        cross = Math.abs(dr);
      } else if (direction === 'down') {
        primary = dr;
        cross = Math.abs(dc);
      } else {
        primary = -dr;
        cross = Math.abs(dc);
      }

      if (primary <= 0) continue;

      if (cross === 0 && primary < bestSameAxisDist) {
        bestSameAxisDist = primary;
        bestSameAxis = candidate;
      }

      // Strongly weight alignment along the pressed arrow axis so stepping feels crisp.
      const score = primary + cross * 2.6;
      if (score < bestConeScore) {
        bestConeScore = score;
        bestCone = candidate;
      }
    }

    return bestSameAxis ?? bestCone;
  };

  // Prefer matching (non-dimmed) cells when a filter is active, falling back to full grid if none exist in that direction.
  if (matchingIds && matchingIds.size > 0 && matchingIds.size < cells.length) {
    const filteredPool = cells.filter((c) => matchingIds.has(c.item_id));
    const filteredHit = pickFrom(filteredPool);
    if (filteredHit) return filteredHit;
  }

  return pickFrom(cells);
}

// ---------- Deterministic Miniature Text Skeleton & Audio Bars ----------

function hashString(str: string): number {
  let h = 2166136261;
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

export function generateTextSkeleton(seed: string, kind: SemanticCellKind): SkeletonLine[] {
  const h = hashString(seed || kind);
  if (kind === 'code') {
    const indents = [0, 12, 12, 24, 12, 0];
    return indents.map((indent, i) => {
      const bit = (h >>> (i * 4)) & 0xf;
      const maxW = 94 - indent;
      const width = Math.max(26, Math.min(maxW, 38 + (bit * 4)));
      return { width, indent, accent: i === 0 || i === 3 };
    });
  }
  if (kind === 'link') {
    return [
      { width: 42 + (h % 20), indent: 0, accent: true },
      { width: 88, indent: 0, accent: false },
      { width: 76 + ((h >>> 4) % 16), indent: 0, accent: false },
      { width: 52 + ((h >>> 8) % 24), indent: 0, accent: false }
    ];
  }
  const lineCount = 5;
  const lines: SkeletonLine[] = [];
  for (let i = 0; i < lineCount; i++) {
    const nibble = (h >>> (i * 5)) & 0x1f;
    const isLast = i === lineCount - 1;
    const width = isLast ? 36 + (nibble % 38) : 68 + (nibble % 26);
    lines.push({ width, indent: 0, accent: false });
  }
  return lines;
}

export function generateMiniWaveform(seed: string, peaks?: number[], bars = 24): number[] {
  if (peaks && peaks.length > 0) {
    const out: number[] = [];
    const step = peaks.length / bars;
    for (let i = 0; i < bars; i++) {
      const idx = Math.min(peaks.length - 1, Math.floor(i * step));
      const v = peaks[idx];
      out.push(Math.max(0.14, Math.min(1, Number.isFinite(v) ? v : 0.3)));
    }
    return out;
  }
  const h = hashString(seed || 'audio');
  const out: number[] = [];
  for (let i = 0; i < bars; i++) {
    const env = Math.sin(((i + 0.5) / bars) * Math.PI);
    const wave = (((h >>> ((i * 3) % 24)) & 0x7) + 2) / 9;
    out.push(Math.max(0.16, Math.min(1, 0.18 + env * wave * 0.82)));
  }
  return out;
}

// ---------- Multi-Item Post Detection & Tile Copy Hygiene ----------

const GENERIC_MEDIA_RE = /^(image|img|photo|picture|pic|screenshot|screen[\s_-]?shot|pasted[\s_-]?image|clipboard|capture|untitled|attachment|media|video|clip|recording|dsc|pxl|heic|frame)([\s_-]?\d[\d\s_.-]*)?(\.[a-z0-9]{2,5})?$/i;

export function isGenericMediaLabel(raw?: string | null): boolean {
  const clean = (raw ?? '').trim();
  if (!clean) return true;
  if (GENERIC_MEDIA_RE.test(clean)) return true;
  // Also catch macOS "Screenshot 2026-04-12 at 10.22.14.png" style auto-names.
  if (/^screen[\s_-]?shot\s+\d{4}[-._]\d{2}[-._]\d{2}/i.test(clean)) return true;
  return false;
}

export function summarizePostItems(item: Pick<Item, 'attachments' | 'links'> | null | undefined): PostItemSummary {
  const attachments = item?.attachments ?? [];
  const links = item?.links ?? [];
  const attCount = attachments.length;
  const linkCount = links.length;

  if (attCount > 1) {
    let images = 0;
    let videos = 0;
    let audio = 0;
    let files = 0;
    for (const att of attachments) {
      if (att.kind === 'image') images++;
      else if (att.kind === 'video') videos++;
      else if (att.kind === 'audio') audio++;
      else files++;
    }
    if (images === attCount) {
      return {
        isMulti: true,
        count: attCount,
        attachmentCount: attCount,
        linkCount,
        icon: 'image',
        label: `${attCount} images`,
        detailLabel: ''
      };
    }
    if (videos === attCount) {
      return {
        isMulti: true,
        count: attCount,
        attachmentCount: attCount,
        linkCount,
        icon: 'video',
        label: `${attCount} videos`,
        detailLabel: ''
      };
    }
    if (audio === attCount) {
      return {
        isMulti: true,
        count: attCount,
        attachmentCount: attCount,
        linkCount,
        icon: 'waveform',
        label: `${attCount} audio files`,
        detailLabel: ''
      };
    }
    if (files === attCount) {
      return {
        isMulti: true,
        count: attCount,
        attachmentCount: attCount,
        linkCount,
        icon: 'file',
        label: `${attCount} files`,
        detailLabel: ''
      };
    }
    const parts: string[] = [];
    if (images) parts.push(`${images} ${images === 1 ? 'image' : 'images'}`);
    if (videos) parts.push(`${videos} ${videos === 1 ? 'video' : 'videos'}`);
    if (audio) parts.push(`${audio} audio`);
    if (files) parts.push(`${files} ${files === 1 ? 'file' : 'files'}`);
    return {
      isMulti: true,
      count: attCount,
      attachmentCount: attCount,
      linkCount,
      icon: 'layers',
      label: `${attCount} attachments`,
      detailLabel: parts.join(', ')
    };
  }

  if (attCount === 0 && linkCount > 1) {
    return {
      isMulti: true,
      count: linkCount,
      attachmentCount: 0,
      linkCount,
      icon: 'link',
      label: `${linkCount} links`,
      detailLabel: ''
    };
  }

  const singleKind = attachments[0]?.kind;
  const icon: MultiItemIcon =
    singleKind === 'image' ? 'image' :
    singleKind === 'video' ? 'video' :
    singleKind === 'audio' ? 'waveform' :
    singleKind === 'file' || singleKind === 'document' ? 'file' :
    linkCount > 0 ? 'link' : 'layers';

  return {
    isMulti: false,
    count: Math.max(1, attCount || linkCount),
    attachmentCount: attCount,
    linkCount,
    icon,
    label: attCount === 1 ? '1 attachment' : linkCount === 1 ? '1 link' : '1 item',
    detailLabel: ''
  };
}

function cleanDomain(raw?: string | null): string {
  return (raw ?? '').trim().replace(/^www\./i, '');
}

export function resolveTileCopy(cell: SemanticGridCell, lod: LodTier): TileCopy {
  const primaryAtt = cell.item.attachments?.[0];
  const primaryLink = cell.item.links?.[0];
  const domain = cleanDomain(primaryLink?.domain || primaryLink?.site_name);
  const rawTitle = (lod >= 2 ? (cell.full_title || cell.title) : (cell.title || cell.full_title)).trim();
  let title = rawTitle;

  const isVisual = cell.kind === 'image' || cell.kind === 'video';
  const hasMeaningfulText = Boolean(
    cell.item.body?.trim() ||
    primaryLink?.title?.trim() ||
    (primaryAtt?.filename && !isGenericMediaLabel(primaryAtt.filename))
  );
  const genericMedia = isVisual && !hasMeaningfulText && isGenericMediaLabel(rawTitle);

  if (genericMedia) {
    const firstTag = cell.item.tags?.[0]?.name;
    title = firstTag ? firstTag : '';
  } else if (cell.kind === 'link' && domain) {
    if (!title || title.toLowerCase() === 'link') {
      title = primaryLink?.title?.trim() || domain;
    }
  }

  let excerpt = (cell.excerpt || primaryLink?.description || cell.item.body?.trim() || '').trim();
  // Avoid repeating identical or prefix-truncated text in both title and excerpt
  // (e.g. "Muh_keys" / "Muh_keys", "code.storage" / "code.storage", or 60-char truncated title + full sentence).
  if (excerpt && title) {
    const excerptLow = excerpt.toLowerCase();
    const titleLow = title.toLowerCase();
    const strippedTitle = title.replace(/(?:\.\.\.|…)\s*$/, '').trim();
    const strippedLow = strippedTitle.toLowerCase();
    if (excerptLow === titleLow) {
      excerpt = '';
    } else if (strippedTitle !== title && strippedLow.length >= 12 && excerptLow.startsWith(strippedLow)) {
      if (excerpt.length <= strippedTitle.length + 80) {
        title = excerpt;
        excerpt = '';
      } else {
        const rest = excerpt.slice(strippedTitle.length).replace(/^[\s\-–—:;,./]+/, '').trim();
        excerpt = rest;
      }
    } else if (titleLow.length >= 8 && excerptLow.startsWith(titleLow)) {
      const rest = excerpt.slice(title.length).replace(/^[\s\r\n\-–—:]+/, '').trim();
      excerpt = rest;
    }
  }
  if (cell.kind === 'link' && primaryLink?.url && !excerpt && domain && title.toLowerCase() === domain.toLowerCase()) {
    try {
      const u = new URL(primaryLink.url);
      const path = u.pathname && u.pathname !== '/' ? u.pathname.replace(/\/$/, '') : '';
      if (path) excerpt = path;
    } catch {}
  }

  const showMediaCaption = !genericMedia || Boolean(title) || lod === 3;
  return {
    title,
    excerpt,
    domain,
    showMediaCaption,
    genericMedia
  };
}
