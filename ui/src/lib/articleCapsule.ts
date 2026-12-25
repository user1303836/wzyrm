import { getEffectiveHubUrl, isSameHubOrigin, resolveApiUrl, sameOriginAuthHeaders } from './api.ts';
import { linkMediaMap } from './article.ts';
import type {
  ArticleVisualAncestor,
  ArticleVisualBundle,
  ArticleVisualCapsule,
  ArticleVisualNode,
  LinkMedia
} from './types';

export const CAPSULE_CSP =
  "default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; img-src data: blob:; font-src 'none'; connect-src 'none'; object-src 'none'; frame-src 'none'; worker-src 'none'; media-src 'none'; base-uri 'none'; form-action 'none'";

export const CAPSULE_SRCDOC =
  `<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="${CAPSULE_CSP}"><style id="wzyrm-base"></style><style id="wzyrm-site"></style><style id="wzyrm-adapt"></style></head><body><div id="wzyrm-mount"></div></body></html>`;

export const CAPSULE_MAX_INLINE_HEIGHT = 2400;
export const CAPSULE_MAX_ZOOM_HEIGHT = 4000;
export const DATA_URI_PREFERRED_MAX_BYTES = 512 * 1024;
export const TAURI_DATA_URI_MAX_BYTES = 2 * 1024 * 1024;

const HTML_NS = 'http://www.w3.org/1999/xhtml';
const SVG_NS = 'http://www.w3.org/2000/svg';
const MATH_NS = 'http://www.w3.org/1998/Math/MathML';
const XLINK_NS = 'http://www.w3.org/1999/xlink';

const MAX_DOM_DEPTH = 64;
const MAX_DOM_NODES = 25000;

export type CapsuleAppearance = 'light' | 'dark';
export type CapsuleAdaptMode = 'none' | 'invert-dark' | 'dark-backdrop';
export type CapsuleThemeOverride = 'auto' | 'light' | 'dark';

export interface CapsuleSkeleton {
  doc: Document;
  htmlEl: HTMLElement;
  headEl: HTMLElement;
  bodyEl: HTMLElement;
  baseStyleEl: HTMLStyleElement;
  siteStyleEl: HTMLStyleElement;
  adaptStyleEl: HTMLStyleElement;
  mountEl: HTMLDivElement;
}

export interface LoadedVisualBundle {
  bundle: ArticleVisualBundle;
  css: string;
}

export interface CapsuleLayoutMeasurement {
  width: number;
  height: number;
  naturalWidth: number;
  naturalHeight: number;
  scale: number;
  clipped: boolean;
  empty: boolean;
}

const CLOBBERING_IDS = new Set([
  'head',
  'body',
  'documentelement',
  'queryselector',
  'queryselectorall',
  'getelementbyid',
  'getelementsbytagname',
  'getelementsbyclassname',
  'getelementsbyname',
  'createelement',
  'createelementns',
  'createtextnode',
  'importnode',
  'adoptnode',
  'stylesheets',
  'scripts',
  'forms',
  'images',
  'links',
  'embeds',
  'plugins',
  'anchors',
  'all',
  'location',
  'domain',
  'cookie',
  'referrer',
  'title',
  'defaultview',
  'implementation',
  'firstchild',
  'lastchild',
  'children',
  'parentnode',
  'ownerdocument',
  'style',
  'classlist',
  'dataset',
  'innerhtml',
  'outerhtml',
  'textcontent',
  'appendchild',
  'removechild',
  'replacechildren',
  'setattribute',
  'removeattribute'
]);

const ANCESTOR_ALLOWED_TAGS = new Set([
  'div',
  'section',
  'article',
  'main',
  'aside',
  'figure',
  'span',
  'header',
  'footer'
]);

const HTML_ALLOWED_TAGS = new Set([
  'a',
  'abbr',
  'article',
  'aside',
  'b',
  'bdi',
  'bdo',
  'blockquote',
  'br',
  'button',
  'caption',
  'cite',
  'code',
  'col',
  'colgroup',
  'data',
  'dd',
  'del',
  'details',
  'dfn',
  'div',
  'dl',
  'dt',
  'em',
  'figcaption',
  'figure',
  'footer',
  'h1',
  'h2',
  'h3',
  'h4',
  'h5',
  'h6',
  'header',
  'hr',
  'i',
  'img',
  'ins',
  'kbd',
  'label',
  'li',
  'main',
  'mark',
  'meter',
  'nav',
  'ol',
  'output',
  'p',
  'picture',
  'pre',
  'progress',
  'q',
  'rp',
  'rt',
  'ruby',
  's',
  'samp',
  'section',
  'small',
  'span',
  'strong',
  'sub',
  'summary',
  'sup',
  'table',
  'tbody',
  'td',
  'tfoot',
  'th',
  'thead',
  'time',
  'tr',
  'u',
  'ul',
  'var',
  'wbr'
]);

const SVG_ALLOWED_TAGS = new Set([
  'a',
  'circle',
  'clipPath',
  'defs',
  'desc',
  'ellipse',
  'feBlend',
  'feColorMatrix',
  'feComponentTransfer',
  'feComposite',
  'feConvolveMatrix',
  'feDiffuseLighting',
  'feDisplacementMap',
  'feDistantLight',
  'feDropShadow',
  'feFlood',
  'feFuncA',
  'feFuncB',
  'feFuncG',
  'feFuncR',
  'feGaussianBlur',
  'feImage',
  'feMerge',
  'feMergeNode',
  'feMorphology',
  'feOffset',
  'fePointLight',
  'feSpecularLighting',
  'feSpotLight',
  'feTile',
  'feTurbulence',
  'filter',
  'foreignObject',
  'g',
  'image',
  'line',
  'linearGradient',
  'marker',
  'mask',
  'metadata',
  'path',
  'pattern',
  'polygon',
  'polyline',
  'radialGradient',
  'rect',
  'stop',
  'svg',
  'switch',
  'symbol',
  'text',
  'textPath',
  'title',
  'tspan',
  'use'
]);

const SVG_TAG_CANONICAL = new Map<string, string>(
  Array.from(SVG_ALLOWED_TAGS, (tag) => [tag.toLowerCase(), tag])
);

const MATH_ALLOWED_TAGS = new Set([
  'annotation',
  'math',
  'menclose',
  'mfenced',
  'mfrac',
  'mi',
  'mmultiscripts',
  'mn',
  'mo',
  'mover',
  'mpadded',
  'mphantom',
  'mprescripts',
  'mroot',
  'mrow',
  'ms',
  'mspace',
  'msqrt',
  'mstyle',
  'msub',
  'msubsup',
  'msup',
  'mtable',
  'mtd',
  'mtext',
  'mtr',
  'munder',
  'munderover',
  'none',
  'semantics'
]);

const SVG_FRAGMENT_REF_TAGS = new Set([
  'use',
  'feImage',
  'linearGradient',
  'radialGradient',
  'pattern',
  'textPath',
  'filter'
]);

const SVG_PAINTABLE_TAGS = new Set([
  'path',
  'rect',
  'circle',
  'ellipse',
  'line',
  'polyline',
  'polygon',
  'text',
  'tspan',
  'textPath'
]);

const SVG_ATTR_CANONICAL = new Map<string, string>(
  [
    'attributeName',
    'baseFrequency',
    'clipPathUnits',
    'diffuseConstant',
    'edgeMode',
    'filterUnits',
    'gradientTransform',
    'gradientUnits',
    'kernelMatrix',
    'kernelUnitLength',
    'lengthAdjust',
    'limitingConeAngle',
    'markerHeight',
    'markerUnits',
    'markerWidth',
    'maskContentUnits',
    'maskUnits',
    'numOctaves',
    'pathLength',
    'patternContentUnits',
    'patternTransform',
    'patternUnits',
    'pointsAtX',
    'pointsAtY',
    'pointsAtZ',
    'preserveAlpha',
    'preserveAspectRatio',
    'primitiveUnits',
    'refX',
    'refY',
    'specularConstant',
    'specularExponent',
    'spreadMethod',
    'startOffset',
    'stdDeviation',
    'stitchTiles',
    'surfaceScale',
    'systemLanguage',
    'tableValues',
    'targetX',
    'targetY',
    'textLength',
    'viewBox',
    'xChannelSelector',
    'yChannelSelector'
  ].map((name) => [name.toLowerCase(), name])
);

const ALLOWED_GLOBAL_ATTRS = new Set([
  'align',
  'alt',
  'class',
  'colspan',
  'dir',
  'headers',
  'height',
  'hidden',
  'high',
  'id',
  'lang',
  'low',
  'max',
  'min',
  'open',
  'optimum',
  'role',
  'rowspan',
  'scope',
  'span',
  'start',
  'style',
  'title',
  'valign',
  'value',
  'width'
]);

const ALLOWED_SVG_ATTRS = new Set([
  'alignment-baseline',
  'azimuth',
  'baseFrequency',
  'baseline-shift',
  'bias',
  'class',
  'clip-path',
  'clip-rule',
  'clipPathUnits',
  'color',
  'color-interpolation',
  'color-interpolation-filters',
  'cx',
  'cy',
  'd',
  'diffuseConstant',
  'direction',
  'display',
  'divisor',
  'dominant-baseline',
  'dx',
  'dy',
  'edgeMode',
  'elevation',
  'fill',
  'fill-opacity',
  'fill-rule',
  'filter',
  'filterUnits',
  'flood-color',
  'flood-opacity',
  'font-family',
  'font-size',
  'font-stretch',
  'font-style',
  'font-variant',
  'font-weight',
  'fr',
  'fx',
  'fy',
  'gradientTransform',
  'gradientUnits',
  'height',
  'id',
  'in',
  'in2',
  'k1',
  'k2',
  'k3',
  'k4',
  'kernelMatrix',
  'kernelUnitLength',
  'lang',
  'lengthAdjust',
  'letter-spacing',
  'lighting-color',
  'limitingConeAngle',
  'marker-end',
  'marker-mid',
  'marker-start',
  'markerHeight',
  'markerUnits',
  'markerWidth',
  'mask',
  'maskContentUnits',
  'maskUnits',
  'mode',
  'numOctaves',
  'offset',
  'opacity',
  'operator',
  'order',
  'orient',
  'overflow',
  'paint-order',
  'pathLength',
  'patternContentUnits',
  'patternTransform',
  'patternUnits',
  'points',
  'pointsAtX',
  'pointsAtY',
  'pointsAtZ',
  'preserveAlpha',
  'preserveAspectRatio',
  'primitiveUnits',
  'r',
  'radius',
  'refX',
  'refY',
  'result',
  'role',
  'rotate',
  'rx',
  'ry',
  'scale',
  'seed',
  'shape-rendering',
  'slope',
  'specularConstant',
  'specularExponent',
  'spreadMethod',
  'startOffset',
  'stdDeviation',
  'stitchTiles',
  'stop-color',
  'stop-opacity',
  'stroke',
  'stroke-dasharray',
  'stroke-dashoffset',
  'stroke-linecap',
  'stroke-linejoin',
  'stroke-miterlimit',
  'stroke-opacity',
  'stroke-width',
  'style',
  'surfaceScale',
  'tableValues',
  'targetX',
  'targetY',
  'text-anchor',
  'text-decoration',
  'text-rendering',
  'textLength',
  'transform',
  'transform-origin',
  'type',
  'values',
  'vector-effect',
  'version',
  'viewBox',
  'visibility',
  'width',
  'word-spacing',
  'writing-mode',
  'x',
  'x1',
  'x2',
  'xChannelSelector',
  'y',
  'y1',
  'y2',
  'yChannelSelector',
  'z'
]);

const ALLOWED_MATH_ATTRS = new Set([
  'accent',
  'accentunder',
  'class',
  'columnalign',
  'columnlines',
  'columnspacing',
  'columnspan',
  'depth',
  'dir',
  'display',
  'displaystyle',
  'fence',
  'form',
  'frame',
  'height',
  'id',
  'largeop',
  'linethickness',
  'lspace',
  'mathcolor',
  'mathsize',
  'mathvariant',
  'maxsize',
  'minsize',
  'movablelimits',
  'notation',
  'rowalign',
  'rowlines',
  'rowspacing',
  'rowspan',
  'rspace',
  'scriptlevel',
  'separator',
  'stretchy',
  'style',
  'symmetric',
  'width'
]);

const LOCAL_FRAGMENT_RE = /^#[A-Za-z_][\w:.-]*$/;
const SAFE_RASTER_DATA_URI_RE = /^data:image\/(?:png|jpeg|jpg|gif|webp|avif);base64,[A-Za-z0-9+/=\s]+$/i;
const SAFE_DATA_ATTR_RE = /^data-[a-z0-9][a-z0-9_.:-]*$/i;
const SAFE_ARIA_ATTR_RE = /^aria-[a-z][a-z0-9-]*$/i;
const PREFERS_COLOR_SCHEME_RE = /\(\s*prefers-color-scheme\s*:\s*(dark|light)\s*\)/gi;

export function isSafeCapsuleId(id: string): boolean {
  const trimmed = id.trim();
  if (!trimmed || trimmed.length > 128) return false;
  const lower = trimmed.toLowerCase();
  if (lower.startsWith('wzyrm-')) return false;
  return !CLOBBERING_IDS.has(lower);
}

export function sanitizeInlineStyleValue(raw: string): string {
  if (!raw || !raw.trim()) return '';
  let out = raw
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/@import\b[^;]*;?/gi, '')
    .replace(/expression\s*\([^)]*\)/gi, 'none')
    .replace(/-moz-binding\s*:[^;]*(;|$)/gi, '')
    .replace(/behavior\s*:[^;]*(;|$)/gi, '')
    .replace(/<\/style/gi, '');

  // Strip any url(...) or image-set(...) except SVG local fragment url(#id).
  out = out.replace(/\bimage-set\s*\([^)]*\)/gi, 'none');
  out = out.replace(/\burl\s*\(([^)]*)\)/gi, (_m, inner: string) => {
    const cleaned = inner.trim().replace(/^['"]|['"]$/g, '').trim();
    return LOCAL_FRAGMENT_RE.test(cleaned) ? `url(${cleaned})` : 'none';
  });

  // Neutralize position: fixed and viewport-height rules that create blank voids or ResizeObserver loops.
  out = out.replace(/(\bposition\s*:\s*)fixed\b/gi, '$1relative');
  out = out.replace(/(\bmin-height\s*:\s*)-?\d*\.?\d+\s*(?:dvh|svh|lvh|vh)\b/gi, '$10');
  out = out.replace(/(\bheight\s*:\s*)-?\d*\.?\d+\s*(?:dvh|svh|lvh|vh)\b/gi, '$1auto');
  out = out.replace(/(-?\d*\.?\d+)\s*(?:dvh|svh|lvh|vh)\b/gi, (_m, num: string) => {
    const val = Number(num);
    if (!Number.isFinite(val) || Math.abs(val) >= 40) return '0px';
    const px = Math.max(-120, Math.min(120, Math.round(val * 2)));
    return `${px}px`;
  });

  return out.trim();
}

export function sanitizeCapsuleCSS(raw: string): string {
  if (!raw) return '';
  let out = raw.replace(/^\s*\/\*\s*wzyrm-article-css-v1\s*\*\/\s*/i, '');
  // Strip closing style tags and legacy script CSS vectors as defense-in-depth.
  out = out
    .replace(/<\/style/gi, '<\\/style')
    .replace(/@import\b[^;{}]*(?:;|$)/gi, '')
    .replace(/@font-face\s*\{[^}]*\}/gi, '')
    .replace(/expression\s*\([^)]*\)/gi, 'none')
    .replace(/-moz-binding\s*:[^;}]*(;|$)/gi, '$1')
    .replace(/behavior\s*:[^;}]*(;|$)/gi, '$1');

  // Strip external url(...) and image-set(...) preserving only local SVG fragment url(#id).
  out = out.replace(/\bimage-set\s*\([^)]*\)/gi, 'none');
  out = out.replace(/\burl\s*\(([^)]*)\)/gi, (_m, inner: string) => {
    const cleaned = inner.trim().replace(/^['"]|['"]$/g, '').trim();
    return LOCAL_FRAGMENT_RE.test(cleaned) ? `url(${cleaned})` : 'none';
  });

  // Neutralize fixed positioning and viewport height units that cause blank voids or RO loops.
  out = out.replace(/(\bposition\s*:\s*)fixed\b/gi, '$1relative');
  out = out.replace(/(\bmin-height\s*:\s*)-?\d*\.?\d+\s*(?:dvh|svh|lvh|vh)\b/gi, '$10');
  out = out.replace(/(\bheight\s*:\s*)-?\d*\.?\d+\s*(?:dvh|svh|lvh|vh)\b/gi, '$1auto');
  out = out.replace(/(-?\d*\.?\d+)\s*(?:dvh|svh|lvh|vh)\b/gi, (_m, num: string) => {
    const val = Number(num);
    if (!Number.isFinite(val) || Math.abs(val) >= 40) return '0px';
    const px = Math.max(-120, Math.min(120, Math.round(val * 2)));
    return `${px}px`;
  });

  return out;
}

export function rewritePrefersColorSchemeMedia(mediaText: string, appearance: CapsuleAppearance): string {
  if (!mediaText || !/prefers-color-scheme/i.test(mediaText)) return mediaText;
  return mediaText.replace(PREFERS_COLOR_SCHEME_RE, (_m, scheme: string) => {
    return scheme.toLowerCase() === appearance ? '(min-width: 0px)' : '(min-width: 999999px)';
  });
}

export function syncPrefersColorSchemeRules(
  styleEl: HTMLStyleElement,
  appearance: CapsuleAppearance,
  snapshots: WeakMap<CSSMediaRule, string>
): boolean {
  const sheet = styleEl.sheet;
  if (!sheet) return false;
  let changed = false;

  function visitRuleList(rules: CSSRuleList | undefined) {
    if (!rules) return;
    for (let i = 0; i < rules.length; i++) {
      const rule = rules[i];
      if (!rule) continue;
      if ('media' in rule && (rule as CSSMediaRule).media) {
        const mediaRule = rule as CSSMediaRule;
        let orig = snapshots.get(mediaRule);
        if (orig === undefined) {
          orig = mediaRule.media.mediaText;
          snapshots.set(mediaRule, orig);
        }
        if (/prefers-color-scheme/i.test(orig)) {
          const next = rewritePrefersColorSchemeMedia(orig, appearance);
          if (mediaRule.media.mediaText !== next) {
            mediaRule.media.mediaText = next;
            changed = true;
          }
        }
      }
      // Recurse into @media, @layer, @supports, @container, @scope AND nested CSSStyleRule.
      if ('cssRules' in rule) {
        try {
          visitRuleList((rule as CSSGroupingRule).cssRules);
        } catch {
          // Ignore unreadable rule lists.
        }
      }
    }
  }

  try {
    visitRuleList(sheet.cssRules);
  } catch {
    return false;
  }

  // Force WebKit/WKWebView style invalidation when CSSOM media lists mutate.
  if (changed) {
    styleEl.disabled = true;
    styleEl.disabled = false;
  }
  return changed;
}

export function resolveAppAppearance(themeKey?: string): CapsuleAppearance {
  const key = (themeKey ?? '').trim().toLowerCase();
  if (key === 'dark' || key === 'charcoal') return 'dark';
  if (key === 'light' || key === 'paper' || key === 'mono') return 'light';
  if (typeof document !== 'undefined') {
    const root = document.documentElement;
    if (root.classList.contains('dark')) return 'dark';
    const dataTheme = (root.dataset.theme ?? '').toLowerCase();
    if (dataTheme === 'dark' || dataTheme === 'charcoal') return 'dark';
    if (dataTheme === 'light' || dataTheme === 'paper' || dataTheme === 'mono') return 'light';
  }
  return 'light';
}

export function captureCapsuleSkeleton(doc: Document): CapsuleSkeleton | null {
  const getById = Document.prototype.getElementById;
  const htmlEl = doc.documentElement as HTMLElement | null;
  const headEl = doc.head as HTMLElement | null;
  const bodyEl = doc.body as HTMLElement | null;
  const baseStyleEl = getById.call(doc, 'wzyrm-base') as HTMLStyleElement | null;
  const siteStyleEl = getById.call(doc, 'wzyrm-site') as HTMLStyleElement | null;
  const adaptStyleEl = getById.call(doc, 'wzyrm-adapt') as HTMLStyleElement | null;
  const mountEl = getById.call(doc, 'wzyrm-mount') as HTMLDivElement | null;
  if (!htmlEl || !headEl || !bodyEl || !baseStyleEl || !siteStyleEl || !adaptStyleEl || !mountEl) {
    return null;
  }
  return { doc, htmlEl, headEl, bodyEl, baseStyleEl, siteStyleEl, adaptStyleEl, mountEl };
}

export function capsuleBaseCSS(appearance: CapsuleAppearance): string {
  return `
:root {
  color-scheme: ${appearance};
  color: CanvasText;
  font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif;
  -webkit-font-smoothing: antialiased;
}
html, body {
  margin: 0;
  padding: 0;
  background: transparent;
  color: CanvasText;
}
a:not([href]) {
  color: inherit;
  text-decoration: none;
}
*, *::before, *::after {
  box-sizing: border-box;
}
`;
}

export function capsuleAdaptCSS(appearance: CapsuleAppearance, adaptMode: CapsuleAdaptMode): string {
  const filterRule =
    adaptMode === 'invert-dark'
      ? `
#wzyrm-mount {
  filter: invert(0.9) hue-rotate(180deg);
}
#wzyrm-mount img,
#wzyrm-mount picture > img,
#wzyrm-mount video {
  filter: invert(1) hue-rotate(180deg);
}
`
      : '';
  return `
html, body {
  color-scheme: ${appearance} !important;
  margin: 0 !important;
  padding: 0 !important;
  min-height: 0 !important;
  max-height: none !important;
  height: auto !important;
  width: 100% !important;
  max-width: 100% !important;
  scrollbar-gutter: auto !important;
  background: transparent !important;
  background-image: none !important;
}
html {
  overflow: hidden !important;
}
body {
  overflow: visible !important;
}
#wzyrm-mount {
  display: flow-root !important;
  width: 100%;
  max-width: 100%;
  margin: 0 !important;
  padding: 0 !important;
  overflow: visible !important;
  transform-origin: top left !important;
}
[data-wzyrm-ancestor="1"] {
  display: flow-root !important;
  position: static !important;
  min-height: 0 !important;
  max-height: none !important;
  height: auto !important;
  width: auto !important;
  max-width: 100% !important;
  min-width: 0 !important;
  margin: 0 !important;
  padding: 0 !important;
  border: 0 !important;
  background: transparent !important;
  background-image: none !important;
  box-shadow: none !important;
  overflow: visible !important;
  grid-template-columns: none !important;
  grid-template-rows: none !important;
  grid-template-areas: none !important;
  transform: none !important;
}
[data-wzyrm-inner="1"] {
  display: flow-root !important;
  width: 100%;
  max-width: 100%;
  margin: 0 !important;
  padding: 0 !important;
  overflow: visible !important;
}
[data-wzyrm-root="1"] {
  margin-block: 0 !important;
  margin-inline: auto !important;
  max-width: 100% !important;
  min-height: 0 !important;
  left: auto !important;
  right: auto !important;
  inset-inline: auto !important;
}
[data-wzyrm-missing-asset="1"] {
  display: inline-flex !important;
  align-items: center !important;
  justify-content: center !important;
  min-height: 44px !important;
  max-width: 100% !important;
  padding: 8px 12px !important;
  border: 1px dashed currentColor !important;
  border-radius: 6px !important;
  opacity: 0.72 !important;
  font: 400 12px/1.4 -apple-system, BlinkMacSystemFont, "SF Pro Text", system-ui, sans-serif !important;
  text-align: center !important;
}
${filterRule}
`;
}

function splitClasses(raw?: string): string[] {
  if (!raw) return [];
  return raw
    .trim()
    .split(/\s+/)
    .filter((token) => Boolean(token) && /^[A-Za-z0-9_:-]+$/.test(token));
}

function applySafeRootAttrs(
  el: HTMLElement,
  attrs?: Record<string, string>
) {
  if (!attrs) return;
  for (const [rawKey, rawVal] of Object.entries(attrs)) {
    const key = rawKey.trim().toLowerCase();
    const val = String(rawVal ?? '');
    if (!key || key.startsWith('on') || key === 'name' || key.startsWith('data-wzyrm-')) continue;
    if (key === 'id') {
      if (isSafeCapsuleId(val)) Element.prototype.setAttribute.call(el, 'id', val.trim());
      continue;
    }
    if (key === 'class') {
      for (const cls of splitClasses(val)) el.classList.add(cls);
      continue;
    }
    if (key === 'style') {
      const safe = sanitizeInlineStyleValue(val);
      if (safe) Element.prototype.setAttribute.call(el, 'style', safe);
      continue;
    }
    if (key === 'lang' || key === 'dir' || SAFE_DATA_ATTR_RE.test(key)) {
      Element.prototype.setAttribute.call(el, key, val);
    }
  }
}

export function applyCapsuleThemeToSkeleton(
  skeleton: CapsuleSkeleton,
  bundle: ArticleVisualBundle,
  appearance: CapsuleAppearance,
  mediaSnapshots: WeakMap<CSSMediaRule, string>,
  adaptMode: CapsuleAdaptMode = 'none'
): void {
  const { htmlEl, bodyEl, baseStyleEl, siteStyleEl, adaptStyleEl } = skeleton;
  const opposite: CapsuleAppearance = appearance === 'dark' ? 'light' : 'dark';

  // Reset classes & known theme attributes, then restore original base attrs cleanly.
  Element.prototype.removeAttribute.call(htmlEl, 'class');
  Element.prototype.removeAttribute.call(bodyEl, 'class');
  for (const attr of ['data-theme', 'data-color-mode', 'data-bs-theme', 'data-mode']) {
    Element.prototype.removeAttribute.call(htmlEl, attr);
    Element.prototype.removeAttribute.call(bodyEl, attr);
  }
  for (const item of [...(bundle.theme_hooks?.dark_attrs ?? []), ...(bundle.theme_hooks?.light_attrs ?? [])]) {
    const name = item?.name?.trim().toLowerCase();
    if (name && (SAFE_DATA_ATTR_RE.test(name) || name === 'class') && !name.startsWith('data-wzyrm-')) {
      Element.prototype.removeAttribute.call(htmlEl, name);
      Element.prototype.removeAttribute.call(bodyEl, name);
    }
  }

  applySafeRootAttrs(htmlEl, bundle.html_attrs);
  applySafeRootAttrs(bodyEl, bundle.body_attrs);

  // Strip opposite polarity classes if the captured page originally saved them.
  const hooks = bundle.theme_hooks;
  const oppClasses = new Set([
    opposite,
    `theme-${opposite}`,
    `${opposite}-theme`,
    `${opposite}-mode`,
    ...(opposite === 'dark' ? hooks?.dark_classes ?? [] : hooks?.light_classes ?? [])
  ]);
  for (const cls of oppClasses) {
    if (cls) {
      htmlEl.classList.remove(cls);
      bodyEl.classList.remove(cls);
    }
  }

  // Apply explicit universal + detected theme attributes and classes.
  Element.prototype.setAttribute.call(htmlEl, 'data-theme', appearance);
  Element.prototype.setAttribute.call(htmlEl, 'data-color-mode', appearance);
  Element.prototype.setAttribute.call(htmlEl, 'data-bs-theme', appearance);
  Element.prototype.setAttribute.call(htmlEl, 'data-mode', appearance);
  htmlEl.classList.add(appearance);

  const activeAttrs = appearance === 'dark' ? hooks?.dark_attrs : hooks?.light_attrs;
  const activeClasses = appearance === 'dark' ? hooks?.dark_classes : hooks?.light_classes;
  for (const entry of activeAttrs ?? []) {
    const name = entry?.name?.trim().toLowerCase();
    if (!name || name.startsWith('on') || name.startsWith('data-wzyrm-') || name === 'name' || name === 'style') {
      continue;
    }
    if (SAFE_DATA_ATTR_RE.test(name)) {
      Element.prototype.setAttribute.call(htmlEl, name, String(entry.value ?? ''));
    }
  }
  for (const cls of activeClasses ?? []) {
    for (const token of splitClasses(cls)) {
      htmlEl.classList.add(token);
      if (bundle.body_attrs?.class) bodyEl.classList.add(token);
    }
  }

  htmlEl.style.colorScheme = appearance;
  baseStyleEl.textContent = capsuleBaseCSS(appearance);
  adaptStyleEl.textContent = capsuleAdaptCSS(appearance, adaptMode);
  syncPrefersColorSchemeRules(siteStyleEl, appearance, mediaSnapshots);
}

function setSafeAttribute(
  el: Element,
  ns: string,
  tagName: string,
  rawName: string,
  rawValue: string,
  resolvedAssets: ReadonlyMap<string, string>
): void {
  const lower = rawName.trim().toLowerCase();
  if (!lower || lower.startsWith('on') || lower === 'name' || lower === 'srcdoc') return;
  if (lower === 'form' || lower === 'formaction' || lower === 'action' || lower === 'ping' || lower === 'poster') return;

  // Strip href/xlink:href on <a> ALWAYS to block clickable iframe navigation leaks (Trap #1).
  if ((lower === 'href' || lower === 'xlink:href') && tagName.toLowerCase() === 'a') {
    return;
  }

  // Zero-trust local asset binding for archived <img> and SVG <image>.
  if (lower === 'data-wzyrm-asset') {
    const assetKey = rawValue.trim();
    const resolvedUrl = resolvedAssets.get(assetKey);
    if (resolvedUrl) {
      if (ns === HTML_NS && tagName === 'img') {
        Element.prototype.setAttribute.call(el, 'src', resolvedUrl);
      } else if (ns === SVG_NS && tagName === 'image') {
        Element.prototype.setAttribute.call(el, 'href', resolvedUrl);
      }
    }
    return;
  }
  if (lower.startsWith('data-wzyrm-')) return;

  if (lower === 'id') {
    if (isSafeCapsuleId(rawValue)) {
      Element.prototype.setAttribute.call(el, 'id', rawValue.trim());
    }
    return;
  }

  if (lower === 'style') {
    const safeStyle = sanitizeInlineStyleValue(rawValue);
    if (safeStyle) Element.prototype.setAttribute.call(el, 'style', safeStyle);
    return;
  }

  if (lower === 'src' || lower === 'srcset') {
    if (
      lower === 'src' &&
      ns === HTML_NS &&
      tagName === 'img' &&
      SAFE_RASTER_DATA_URI_RE.test(rawValue.trim()) &&
      !Element.prototype.hasAttribute.call(el, 'src')
    ) {
      Element.prototype.setAttribute.call(el, 'src', rawValue.trim());
    }
    return;
  }

  if (lower === 'href' || lower === 'xlink:href') {
    const trimmed = rawValue.trim();
    if (ns === SVG_NS && tagName === 'image') {
      if (SAFE_RASTER_DATA_URI_RE.test(trimmed) && !Element.prototype.hasAttribute.call(el, 'href')) {
        Element.prototype.setAttribute.call(el, 'href', trimmed);
      }
      return;
    }
    if (ns === SVG_NS && SVG_FRAGMENT_REF_TAGS.has(tagName) && LOCAL_FRAGMENT_RE.test(trimmed)) {
      if (lower === 'xlink:href') {
        Element.prototype.setAttributeNS.call(el, XLINK_NS, 'xlink:href', trimmed);
      } else {
        Element.prototype.setAttribute.call(el, 'href', trimmed);
      }
    }
    return;
  }

  if (lower === 'tabindex') {
    Element.prototype.setAttribute.call(el, 'tabindex', '-1');
    return;
  }

  if (ns === HTML_NS && tagName === 'button' && lower === 'type') {
    Element.prototype.setAttribute.call(el, 'type', 'button');
    return;
  }

  if (SAFE_ARIA_ATTR_RE.test(lower) || SAFE_DATA_ATTR_RE.test(lower)) {
    Element.prototype.setAttribute.call(el, lower, rawValue);
    return;
  }

  if (ns === SVG_NS) {
    const canonical = SVG_ATTR_CANONICAL.get(lower) ?? lower;
    if (ALLOWED_SVG_ATTRS.has(canonical)) {
      Element.prototype.setAttribute.call(el, canonical, rawValue);
    }
    return;
  }

  if (ns === MATH_NS) {
    if (ALLOWED_MATH_ATTRS.has(lower)) {
      Element.prototype.setAttribute.call(el, lower, rawValue);
    }
    return;
  }

  if (ALLOWED_GLOBAL_ATTRS.has(lower)) {
    Element.prototype.setAttribute.call(el, lower, rawValue);
  }
}

function resolveAllowedTag(
  rawTag: string,
  parentNs: string,
  explicitNs?: 'html' | 'svg' | 'math'
): { ns: string; tag: string } | null {
  const trimmed = rawTag.trim();
  if (!trimmed) return null;
  const lower = trimmed.toLowerCase();

  let targetNs = parentNs;
  if (explicitNs === 'svg' || lower === 'svg') targetNs = SVG_NS;
  else if (explicitNs === 'math' || lower === 'math') targetNs = MATH_NS;
  else if (explicitNs === 'html') targetNs = HTML_NS;

  if (targetNs === SVG_NS) {
    const canonical = SVG_TAG_CANONICAL.get(lower);
    if (!canonical) return null;
    return { ns: SVG_NS, tag: canonical };
  }
  if (targetNs === MATH_NS) {
    if (!MATH_ALLOWED_TAGS.has(lower)) return null;
    return { ns: MATH_NS, tag: lower };
  }
  if (!HTML_ALLOWED_TAGS.has(lower)) return null;
  return { ns: HTML_NS, tag: lower };
}

function buildFromAST(
  doc: Document,
  node: ArticleVisualNode,
  parentNs: string,
  resolvedAssets: ReadonlyMap<string, string>,
  budget: { remaining: number },
  depth: number
): Node | null {
  if (depth > MAX_DOM_DEPTH || budget.remaining <= 0) return null;
  if ('text' in node) {
    budget.remaining -= 1;
    return Document.prototype.createTextNode.call(doc, String(node.text ?? ''));
  }
  const resolved = resolveAllowedTag(node.tag, parentNs, node.ns);
  if (!resolved) return null;
  budget.remaining -= 1;

  // Surface a calm alt/unavailable state if an archived HTML <img> asset is missing instead of a blank box.
  if (resolved.ns === HTML_NS && resolved.tag === 'img' && node.attrs) {
    const assetEntry = Object.entries(node.attrs).find(([k]) => k.toLowerCase() === 'data-wzyrm-asset');
    if (assetEntry && !resolvedAssets.has(String(assetEntry[1] ?? '').trim())) {
      const placeholder = Document.prototype.createElementNS.call(doc, HTML_NS, 'span');
      Element.prototype.setAttribute.call(placeholder, 'data-wzyrm-missing-asset', '1');
      const altEntry = Object.entries(node.attrs).find(([k]) => k.toLowerCase() === 'alt');
      const label = String(altEntry?.[1] ?? '').trim() || 'Image unavailable offline';
      Node.prototype.appendChild.call(placeholder, Document.prototype.createTextNode.call(doc, label));
      return placeholder;
    }
  }

  const el = Document.prototype.createElementNS.call(doc, resolved.ns, resolved.tag);
  if (resolved.ns === HTML_NS && resolved.tag === 'button') {
    Element.prototype.setAttribute.call(el, 'type', 'button');
    Element.prototype.setAttribute.call(el, 'tabindex', '-1');
  }
  if (node.attrs) {
    // Process data-wzyrm-asset before src/href so verified assets take precedence.
    for (const [k, v] of Object.entries(node.attrs)) {
      if (k.toLowerCase() === 'data-wzyrm-asset') {
        setSafeAttribute(el, resolved.ns, resolved.tag, k, String(v ?? ''), resolvedAssets);
      }
    }
    for (const [k, v] of Object.entries(node.attrs)) {
      if (k.toLowerCase() !== 'data-wzyrm-asset') {
        setSafeAttribute(el, resolved.ns, resolved.tag, k, String(v ?? ''), resolvedAssets);
      }
    }
  }
  const childNs = resolved.ns === SVG_NS && resolved.tag === 'foreignObject' ? HTML_NS : resolved.ns;
  for (const child of node.children ?? []) {
    const built = buildFromAST(doc, child, childNs, resolvedAssets, budget, depth + 1);
    if (built) Node.prototype.appendChild.call(el, built);
  }
  return el;
}

function buildFromParsedNode(
  doc: Document,
  srcNode: Node,
  parentNs: string,
  resolvedAssets: ReadonlyMap<string, string>,
  budget: { remaining: number },
  depth: number
): Node | null {
  if (depth > MAX_DOM_DEPTH || budget.remaining <= 0) return null;
  if (srcNode.nodeType === 3) {
    budget.remaining -= 1;
    return Document.prototype.createTextNode.call(doc, srcNode.nodeValue ?? '');
  }
  if (srcNode.nodeType !== 1) return null;

  const srcEl = srcNode as Element;
  const srcNs = srcEl.namespaceURI === SVG_NS ? 'svg' : srcEl.namespaceURI === MATH_NS ? 'math' : undefined;
  const resolved = resolveAllowedTag(srcEl.localName || srcEl.tagName, parentNs, srcNs);
  if (!resolved) return null;

  budget.remaining -= 1;

  // Surface a calm alt/unavailable state if an archived HTML <img> asset is missing instead of a blank box.
  if (resolved.ns === HTML_NS && resolved.tag === 'img') {
    const missingKey = Element.prototype.getAttribute.call(srcEl, 'data-wzyrm-asset')?.trim();
    if (missingKey && !resolvedAssets.has(missingKey)) {
      const placeholder = Document.prototype.createElementNS.call(doc, HTML_NS, 'span');
      Element.prototype.setAttribute.call(placeholder, 'data-wzyrm-missing-asset', '1');
      const altText = Element.prototype.getAttribute.call(srcEl, 'alt')?.trim() || 'Image unavailable offline';
      Node.prototype.appendChild.call(placeholder, Document.prototype.createTextNode.call(doc, altText));
      return placeholder;
    }
  }

  const el = Document.prototype.createElementNS.call(doc, resolved.ns, resolved.tag);
  if (resolved.ns === HTML_NS && resolved.tag === 'button') {
    Element.prototype.setAttribute.call(el, 'type', 'button');
    Element.prototype.setAttribute.call(el, 'tabindex', '-1');
  }
  const attrs = srcEl.attributes;
  for (let i = 0; i < attrs.length; i++) {
    const a = attrs[i];
    if (a.name.toLowerCase() === 'data-wzyrm-asset') {
      setSafeAttribute(el, resolved.ns, resolved.tag, a.name, a.value, resolvedAssets);
    }
  }
  for (let i = 0; i < attrs.length; i++) {
    const a = attrs[i];
    if (a.name.toLowerCase() !== 'data-wzyrm-asset') {
      setSafeAttribute(el, resolved.ns, resolved.tag, a.name, a.value, resolvedAssets);
    }
  }

  const childNs = resolved.ns === SVG_NS && resolved.tag === 'foreignObject' ? HTML_NS : resolved.ns;
  for (let child = srcEl.firstChild; child; child = child.nextSibling) {
    const built = buildFromParsedNode(doc, child, childNs, resolvedAssets, budget, depth + 1);
    if (built) Node.prototype.appendChild.call(el, built);
  }
  return el;
}

function buildAncestorChain(
  doc: Document,
  ancestors: ArticleVisualAncestor[] | undefined,
  resolvedAssets: ReadonlyMap<string, string>
): { outer: HTMLElement; inner: HTMLElement } {
  const rootWrapper = Document.prototype.createElementNS.call(doc, HTML_NS, 'div') as HTMLElement;
  Element.prototype.setAttribute.call(rootWrapper, 'data-wzyrm-inner', '1');
  let outer: HTMLElement = rootWrapper;
  let current: HTMLElement = rootWrapper;

  const list = (ancestors ?? []).slice(0, 16);
  if (list.length > 0) {
    let first: HTMLElement | null = null;
    let prev: HTMLElement | null = null;
    for (const anc of list) {
      const tag = anc?.tag?.trim().toLowerCase() ?? 'div';
      const safeTag = ANCESTOR_ALLOWED_TAGS.has(tag) ? tag : 'div';
      const el = Document.prototype.createElementNS.call(doc, HTML_NS, safeTag) as HTMLElement;
      Element.prototype.setAttribute.call(el, 'data-wzyrm-ancestor', '1');
      if (anc?.attrs) {
        for (const [k, v] of Object.entries(anc.attrs)) {
          setSafeAttribute(el, HTML_NS, safeTag, k, String(v ?? ''), resolvedAssets);
        }
      }
      if (!first) first = el;
      if (prev) Node.prototype.appendChild.call(prev, el);
      prev = el;
    }
    if (first && prev) {
      Node.prototype.appendChild.call(prev, rootWrapper);
      outer = first;
      current = rootWrapper;
    }
  }
  return { outer, inner: current };
}

export function mountCapsuleContent(
  skeleton: CapsuleSkeleton,
  capsule: ArticleVisualCapsule,
  resolvedAssets: ReadonlyMap<string, string>
): { innerEl: HTMLElement; rootEl: Element | null } {
  const { doc, mountEl } = skeleton;
  const { outer, inner } = buildAncestorChain(doc, capsule.ancestors, resolvedAssets);
  const budget = { remaining: MAX_DOM_NODES };
  let primaryRoot: Element | null = null;

  if (capsule.root) {
    const built = buildFromAST(doc, capsule.root, HTML_NS, resolvedAssets, budget, 0);
    if (built) {
      if (built.nodeType === 1) {
        primaryRoot = built as Element;
        Element.prototype.setAttribute.call(primaryRoot, 'data-wzyrm-root', '1');
      }
      Node.prototype.appendChild.call(inner, built);
    }
  } else if (capsule.html) {
    // Parse strictly inside a child-owned inert <template> after CSP is locked (never host DOMParser).
    const tpl = Document.prototype.createElementNS.call(doc, HTML_NS, 'template') as HTMLTemplateElement;
    tpl.innerHTML = capsule.html;
    for (let child = tpl.content.firstChild; child; child = child.nextSibling) {
      const built = buildFromParsedNode(doc, child, HTML_NS, resolvedAssets, budget, 0);
      if (built) {
        if (!primaryRoot && built.nodeType === 1) {
          primaryRoot = built as Element;
          Element.prototype.setAttribute.call(primaryRoot, 'data-wzyrm-root', '1');
        }
        Node.prototype.appendChild.call(inner, built);
      }
    }
  }

  Element.prototype.replaceChildren.call(mountEl, outer);
  return { innerEl: inner, rootEl: primaryRoot };
}

function srgbChannelToLinear(c: number): number {
  const clamped = Math.max(0, Math.min(1, c));
  return clamped <= 0.04045 ? clamped / 12.92 : ((clamped + 0.055) / 1.055) ** 2.4;
}

function linearSrgbLum(r: number, g: number, b: number): number {
  return Math.max(0, Math.min(1, 0.2126 * r + 0.7152 * g + 0.0722 * b));
}

function parseAlphaToken(raw?: string): number {
  if (!raw) return 1;
  const trimmed = raw.trim().toLowerCase();
  if (!trimmed || trimmed === 'none') return 0;
  const val = trimmed.endsWith('%') ? parseFloat(trimmed) / 100 : parseFloat(trimmed);
  return Number.isFinite(val) ? Math.max(0, Math.min(1, val)) : 1;
}

function parseNumToken(raw: string, pctScale = 1): number {
  const trimmed = raw.trim().toLowerCase();
  if (trimmed === 'none') return 0;
  return trimmed.endsWith('%') ? (parseFloat(trimmed) / 100) * pctScale : parseFloat(trimmed);
}

function parseAngleRad(raw: string): number {
  const trimmed = raw.trim().toLowerCase();
  if (trimmed === 'none') return 0;
  const val = parseFloat(trimmed);
  if (!Number.isFinite(val)) return 0;
  if (trimmed.endsWith('rad')) return val;
  if (trimmed.endsWith('grad')) return (val * Math.PI) / 200;
  if (trimmed.endsWith('turn')) return val * 2 * Math.PI;
  return (val * Math.PI) / 180;
}

export function parseColorLuminance(raw: string): { lum: number; alpha: number } | null {
  if (!raw) return null;
  const trimmed = raw.trim().toLowerCase();
  if (!trimmed || trimmed === 'none' || trimmed === 'transparent') return null;

  // rgb(...) / rgba(...)
  const rgbMatch = trimmed.match(/^rgba?\(\s*([^\s,/]+)[,\s]+([^\s,/]+)[,\s]+([^\s,/]+)(?:\s*[,/]\s*([^\s)]+))?\s*\)$/);
  if (rgbMatch) {
    const r = parseNumToken(rgbMatch[1], 255) / 255;
    const g = parseNumToken(rgbMatch[2], 255) / 255;
    const b = parseNumToken(rgbMatch[3], 255) / 255;
    const alpha = parseAlphaToken(rgbMatch[4]);
    if (![r, g, b, alpha].every(Number.isFinite) || alpha <= 0.05) return null;
    return { lum: linearSrgbLum(srgbChannelToLinear(r), srgbChannelToLinear(g), srgbChannelToLinear(b)), alpha };
  }

  // color(<space> c1 c2 c3 [/ alpha]) — srgb, srgb-linear, display-p3, a98-rgb, rec2020, xyz*
  const colorFnMatch = trimmed.match(
    /^color\(\s*([a-z0-9-]+)\s+([^\s/]+)\s+([^\s/]+)\s+([^\s/]+)(?:\s*\/\s*([^\s)]+))?\s*\)$/
  );
  if (colorFnMatch) {
    const space = colorFnMatch[1];
    const c1 = parseNumToken(colorFnMatch[2], 1);
    const c2 = parseNumToken(colorFnMatch[3], 1);
    const c3 = parseNumToken(colorFnMatch[4], 1);
    const alpha = parseAlphaToken(colorFnMatch[5]);
    if (![c1, c2, c3, alpha].every(Number.isFinite) || alpha <= 0.05) return null;
    if (space === 'srgb') {
      return { lum: linearSrgbLum(srgbChannelToLinear(c1), srgbChannelToLinear(c2), srgbChannelToLinear(c3)), alpha };
    }
    if (space === 'srgb-linear') {
      return { lum: linearSrgbLum(c1, c2, c3), alpha };
    }
    if (space === 'display-p3') {
      const r = srgbChannelToLinear(c1);
      const g = srgbChannelToLinear(c2);
      const b = srgbChannelToLinear(c3);
      return { lum: Math.max(0, Math.min(1, 0.2289746 * r + 0.6917385 * g + 0.0792869 * b)), alpha };
    }
    if (space === 'a98-rgb') {
      const r = Math.max(0, Math.min(1, c1)) ** (563 / 256);
      const g = Math.max(0, Math.min(1, c2)) ** (563 / 256);
      const b = Math.max(0, Math.min(1, c3)) ** (563 / 256);
      return { lum: Math.max(0, Math.min(1, 0.297345 * r + 0.627364 * g + 0.075291 * b)), alpha };
    }
    if (space === 'rec2020') {
      const r = srgbChannelToLinear(c1);
      const g = srgbChannelToLinear(c2);
      const b = srgbChannelToLinear(c3);
      return { lum: Math.max(0, Math.min(1, 0.2627 * r + 0.678 * g + 0.0593 * b)), alpha };
    }
    if (space === 'xyz' || space === 'xyz-d65' || space === 'xyz-d50') {
      return { lum: Math.max(0, Math.min(1, c2)), alpha };
    }
  }

  // oklch(L C H [/ alpha]) / oklab(L a b [/ alpha])
  const okMatch = trimmed.match(/^(oklch|oklab)\(\s*([^\s/]+)\s+([^\s/]+)\s+([^\s/]+)(?:\s*\/\s*([^\s)]+))?\s*\)$/);
  if (okMatch) {
    const kind = okMatch[1];
    const L = Math.max(0, Math.min(1, parseNumToken(okMatch[2], 1)));
    const alpha = parseAlphaToken(okMatch[5]);
    let a: number;
    let b: number;
    if (kind === 'oklch') {
      const C = Math.max(0, parseNumToken(okMatch[3], 0.4));
      const hRad = parseAngleRad(okMatch[4]);
      a = C * Math.cos(hRad);
      b = C * Math.sin(hRad);
    } else {
      a = parseNumToken(okMatch[3], 0.4);
      b = parseNumToken(okMatch[4], 0.4);
    }
    if (![L, a, b, alpha].every(Number.isFinite) || alpha <= 0.05) return null;
    const l_ = L + 0.3963377774 * a + 0.2158037573 * b;
    const m_ = L - 0.1055613458 * a - 0.0638541728 * b;
    const s_ = L - 0.0894841775 * a - 1.291485548 * b;
    const l = l_ * l_ * l_;
    const m = m_ * m_ * m_;
    const s = s_ * s_ * s_;
    const r = Math.max(0, Math.min(1, +4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s));
    const g = Math.max(0, Math.min(1, -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s));
    const bl = Math.max(0, Math.min(1, -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s));
    return { lum: linearSrgbLum(r, g, bl), alpha };
  }

  // lab(L a b [/ alpha]) / lch(L C H [/ alpha])
  const cieMatch = trimmed.match(/^(lab|lch)\(\s*([^\s/]+)\s+([^\s/]+)\s+([^\s/]+)(?:\s*\/\s*([^\s)]+))?\s*\)$/);
  if (cieMatch) {
    const lStar = Math.max(0, Math.min(100, parseNumToken(cieMatch[2], 100)));
    const alpha = parseAlphaToken(cieMatch[5]);
    if (!Number.isFinite(lStar) || !Number.isFinite(alpha) || alpha <= 0.05) return null;
    const y = lStar > 8 ? ((lStar + 16) / 116) ** 3 : lStar / 903.296296;
    return { lum: Math.max(0, Math.min(1, y)), alpha };
  }

  // hsl(...) / hsla(...)
  const hslMatch = trimmed.match(/^hsla?\(\s*([^\s,/]+)[,\s]+([^\s,/]+)[,\s]+([^\s,/]+)(?:\s*[,/]\s*([^\s)]+))?\s*\)$/);
  if (hslMatch) {
    const hDeg = ((parseAngleRad(hslMatch[1]) * 180) / Math.PI) % 360;
    const h = hDeg < 0 ? hDeg + 360 : hDeg;
    const sat = Math.max(0, Math.min(1, parseNumToken(hslMatch[2], 1)));
    const lig = Math.max(0, Math.min(1, parseNumToken(hslMatch[3], 1)));
    const alpha = parseAlphaToken(hslMatch[4]);
    if (![h, sat, lig, alpha].every(Number.isFinite) || alpha <= 0.05) return null;
    const c = (1 - Math.abs(2 * lig - 1)) * sat;
    const x = c * (1 - Math.abs(((h / 60) % 2) - 1));
    const m = lig - c / 2;
    let r = 0,
      g = 0,
      b = 0;
    if (h < 60) [r, g, b] = [c, x, 0];
    else if (h < 120) [r, g, b] = [x, c, 0];
    else if (h < 180) [r, g, b] = [0, c, x];
    else if (h < 240) [r, g, b] = [0, x, c];
    else if (h < 300) [r, g, b] = [x, 0, c];
    else [r, g, b] = [c, 0, x];
    return {
      lum: linearSrgbLum(srgbChannelToLinear(r + m), srgbChannelToLinear(g + m), srgbChannelToLinear(b + m)),
      alpha
    };
  }

  return null;
}

function sortedPercentile(values: number[], p: number): number {
  const idx = Math.max(0, Math.min(values.length - 1, Math.floor((values.length - 1) * p)));
  return values[idx];
}

export function detectCapsuleAdaptMode(
  skeleton: CapsuleSkeleton,
  rootEl: Element | null,
  bundle: ArticleVisualBundle,
  capsule: ArticleVisualCapsule,
  appearance: CapsuleAppearance
): CapsuleAdaptMode {
  if (!rootEl) return 'none';
  const view = skeleton.doc.defaultView;
  if (!view || typeof view.getComputedStyle !== 'function') return 'none';

  // Detect photo-only capsules so photographic bitmaps are never inverted.
  let imgCount = 0;
  let svgCount = 0;
  let vectorOrDiagramCount = 0;
  const fgLums: number[] = [];
  const textLums: number[] = [];
  let opaqueRootBgLum: number | null = null;
  let hasLargeLightBg = false;
  let hasLargeDarkBg = false;

  const rootRect = rootEl.getBoundingClientRect();
  const rootArea = Math.max(1, rootRect.width * rootRect.height);
  const svgAreas = new WeakMap<Element, number>();

  const stack: Element[] = [rootEl];
  let visited = 0;
  while (stack.length > 0 && visited < 160) {
    const el = stack.pop()!;
    const tag = el.localName.toLowerCase();
    if (tag === 'defs' || tag === 'marker' || tag === 'clippath' || tag === 'mask' || tag === 'title' || tag === 'desc') {
      continue;
    }
    visited += 1;

    if (tag === 'img' || tag === 'picture') imgCount += 1;
    if (tag === 'svg') {
      svgCount += 1;
      const sr = el.getBoundingClientRect();
      svgAreas.set(el, Math.max(1, sr.width * sr.height));
    }
    if (
      tag === 'path' ||
      tag === 'rect' ||
      tag === 'circle' ||
      tag === 'line' ||
      tag === 'polyline' ||
      tag === 'polygon' ||
      tag === 'ellipse'
    ) {
      vectorOrDiagramCount += 1;
    }

    const cs = view.getComputedStyle(el);
    if (cs.display === 'none' || cs.visibility === 'hidden' || parseFloat(cs.opacity || '1') < 0.08) {
      continue;
    }

    const bg = parseColorLuminance(cs.backgroundColor);
    if (bg && bg.alpha >= 0.7) {
      if (el === rootEl) opaqueRootBgLum = bg.lum;
      const r = el.getBoundingClientRect();
      if (r.width * r.height >= rootArea * 0.4) {
        if (bg.lum > 0.65) hasLargeLightBg = true;
        else if (bg.lum <= 0.28) hasLargeDarkBg = true;
      }
    }

    // Collect foreground ink/stroke/fill luminances strictly from actual paintable elements
    // (never unpainted <svg>/<g> browser-default black fills or text halo strokes).
    if (el.namespaceURI === SVG_NS) {
      if (SVG_PAINTABLE_TAGS.has(el.localName)) {
        const isTextNode = tag === 'text' || tag === 'tspan' || tag === 'textpath';
        if (!isTextNode) {
          const stroke = parseColorLuminance(cs.stroke);
          if (stroke) fgLums.push(stroke.lum);
        }
        const fill = parseColorLuminance(cs.fill);
        if (fill) {
          const r = el.getBoundingClientRect();
          const ownerSvg = (el as SVGElement).ownerSVGElement;
          const refArea = ownerSvg && svgAreas.has(ownerSvg) ? Math.min(rootArea, svgAreas.get(ownerSvg)!) : rootArea;
          if (tag === 'rect' && r.width * r.height >= refArea * 0.45) {
            if (fill.lum > 0.65) hasLargeLightBg = true;
            else if (fill.lum <= 0.28) hasLargeDarkBg = true;
          } else if (isTextNode) {
            textLums.push(fill.lum);
            fgLums.push(fill.lum);
          } else {
            fgLums.push(fill.lum);
          }
        }
      }
    } else {
      let hasDirectText = false;
      for (let c = el.firstChild; c; c = c.nextSibling) {
        if (c.nodeType === 3 && (c.nodeValue ?? '').trim().length > 0) {
          hasDirectText = true;
          break;
        }
      }
      if (hasDirectText) {
        const fg = parseColorLuminance(cs.color);
        if (fg) {
          textLums.push(fg.lum);
          fgLums.push(fg.lum);
        }
      }
    }

    for (let i = el.children.length - 1; i >= 0; i--) {
      stack.push(el.children[i]);
    }
  }

  // Never invert photo-only figures (e.g. a lone JPEG inside a <figure>).
  if (imgCount > 0 && svgCount === 0 && vectorOrDiagramCount === 0 && fgLums.length <= 2) {
    return 'none';
  }

  fgLums.sort((a, b) => a - b);
  textLums.sort((a, b) => a - b);
  const maxFgLum = fgLums.length > 0 ? fgLums[fgLums.length - 1] : null;
  const maxTextLum = textLums.length > 0 ? textLums[textLums.length - 1] : null;
  const dualNative = bundle.theme_support === 'dual' || capsule.has_dark_css === true;

  if (appearance === 'dark') {
    // Glaring light canvas/card inside dark mode always adapts cleanly.
    if (hasLargeLightBg || (opaqueRootBgLum !== null && opaqueRootBgLum > 0.65)) {
      return 'invert-dark';
    }
    // Native dark surface painted (e.g. Tailwind v4 / oklch dark container or dark chart rect) stays untouched.
    if ((opaqueRootBgLum !== null && opaqueRootBgLum <= 0.3) || hasLargeDarkBg) {
      return 'none';
    }
    // Dual-theme transparent capsules (e.g. Hatchery dark charts & sparse grids): trust native dark styling
    // unless every painted foreground & text sample is invisible dark-on-dark.
    if (dualNative) {
      const bestVisible = Math.max(maxTextLum ?? -1, maxFgLum ?? -1);
      if (bestVisible >= 0 && bestVisible < 0.16) return 'invert-dark';
      return 'none';
    }
    // Light-only transparent diagram: only adapt if inverting genuinely improves contrast on dark canvas.
    if (opaqueRootBgLum === null) {
      if (textLums.length > 0 && sortedPercentile(textLums, 0.75) < 0.24) {
        return 'invert-dark';
      }
      if (textLums.length === 0 && fgLums.length > 0 && sortedPercentile(fgLums, 0.85) < 0.24) {
        return 'invert-dark';
      }
    }
    return 'none';
  }

  // In light themes, rescue transparent dark-only white-ink diagrams onto dark backing.
  if (opaqueRootBgLum === null && !hasLargeLightBg && !hasLargeDarkBg && fgLums.length > 0) {
    if (textLums.length > 0 && sortedPercentile(textLums, 0.25) > 0.78) {
      return 'dark-backdrop';
    }
    if (textLums.length === 0 && sortedPercentile(fgLums, 0.25) > 0.78) {
      return 'dark-backdrop';
    }
  }
  return 'none';
}

export function measureCapsuleLayout(
  skeleton: CapsuleSkeleton,
  innerEl: HTMLElement,
  rootEl: Element | null,
  containerWidth: number,
  maxHeight: number,
  zoomFactor = 1
): CapsuleLayoutMeasurement {
  const safeContainerW = Math.max(120, Math.floor(containerWidth));
  const safeZoom = Number.isFinite(zoomFactor) && zoomFactor > 0 ? zoomFactor : 1;
  const { mountEl } = skeleton;

  // Single-owner layout: always measure unscaled at exact target base width first.
  mountEl.style.transform = '';
  if (safeZoom > 1) {
    mountEl.style.width = `${safeContainerW}px`;
    mountEl.style.maxWidth = 'none';
  } else {
    mountEl.style.width = '100%';
    mountEl.style.maxWidth = '100%';
  }

  const innerRect = innerEl.getBoundingClientRect();
  let minLeft = innerRect.left;
  let maxRight = innerRect.left;
  let maxBottom = innerRect.top;
  let hasVisibleBox = false;

  if (rootEl) {
    const r = rootEl.getBoundingClientRect();
    if (r.width >= 2 && r.height >= 2) {
      hasVisibleBox = true;
      minLeft = Math.min(minLeft, r.left);
      maxRight = Math.max(maxRight, r.right);
      maxBottom = Math.max(maxBottom, r.bottom);
    }

    // Inspect direct/near descendants to catch full-bleed negative-margin overflow (Trap #4 / #324).
    const stack: Element[] = Array.from(rootEl.children);
    let count = 0;
    while (stack.length > 0 && count < 120) {
      const child = stack.pop()!;
      const tag = child.localName.toLowerCase();
      if (tag === 'defs' || tag === 'marker' || tag === 'clippath' || tag === 'mask') continue;
      count += 1;
      const cr = child.getBoundingClientRect();
      if (cr.width >= 1 && cr.height >= 1) {
        hasVisibleBox = true;
        minLeft = Math.min(minLeft, cr.left);
        maxRight = Math.max(maxRight, cr.right);
        maxBottom = Math.max(maxBottom, cr.bottom);
      }
      if (tag !== 'svg' && child.children.length > 0 && count < 60) {
        for (let i = child.children.length - 1; i >= 0; i--) {
          stack.push(child.children[i]);
        }
      }
    }
  }

  const measuredW = Math.max(innerEl.scrollWidth, maxRight - Math.min(0, minLeft) - innerRect.left);
  const measuredH = Math.max(innerEl.scrollHeight, maxBottom - innerRect.top);
  const empty = !rootEl || (!hasVisibleBox && measuredH < 2);
  if (empty) {
    return {
      width: 0,
      height: 0,
      naturalWidth: 0,
      naturalHeight: 0,
      scale: 1,
      clipped: false,
      empty: true
    };
  }

  const naturalWidth = Math.max(1, Math.ceil(measuredW));
  const naturalHeight = Math.max(24, Math.ceil(measuredH));

  if (safeZoom > 1) {
    const unscaledW = Math.max(safeContainerW, naturalWidth);
    mountEl.style.width = `${unscaledW}px`;
    mountEl.style.maxWidth = 'none';
    mountEl.style.transform = `scale(${safeZoom})`;
    const zoomedW = Math.ceil(unscaledW * safeZoom) + 2;
    const zoomedH = Math.ceil(naturalHeight * safeZoom) + 2;
    const clampedHeight = Math.max(32, Math.min(maxHeight, zoomedH));
    return {
      width: zoomedW,
      height: clampedHeight,
      naturalWidth,
      naturalHeight,
      scale: safeZoom,
      clipped: zoomedH > maxHeight,
      empty: false
    };
  }

  let scale = 1;
  let finalWidth = safeContainerW;
  let finalHeight = naturalHeight + 2;
  if (naturalWidth > safeContainerW + 2) {
    // Shrink smoothly to fit wide fixed layouts (e.g. 1140px inside a 252px mobile frame)
    // without right-edge cropping; only floor at 0.05 for extreme >5000px canvases, where
    // finalWidth > safeContainerW signals the host container to allow horizontal scrolling.
    const fitTargetW = Math.max(1, safeContainerW - 1);
    scale = Math.max(0.05, Math.min(1, fitTargetW / naturalWidth));
    mountEl.style.width = `${naturalWidth}px`;
    mountEl.style.maxWidth = 'none';
    mountEl.style.transform = `scale(${scale})`;
    const scaledW = Math.ceil(naturalWidth * scale);
    finalWidth = scaledW > safeContainerW ? scaledW + 2 : safeContainerW;
    finalHeight = Math.ceil(naturalHeight * scale) + 2;
  }

  const clampedHeight = Math.max(32, Math.min(maxHeight, finalHeight));
  return {
    width: finalWidth,
    height: clampedHeight,
    naturalWidth,
    naturalHeight,
    scale,
    clipped: finalHeight > maxHeight,
    empty: false
  };
}

// --- Content-Addressed Bundle, Stylesheet & Zero-Trust Asset Caches ---

const MAX_BUNDLES = 24;
const MAX_STYLESHEETS = 16;
const MAX_ASSETS = 96;

const bundleCache = new Map<string, Promise<ArticleVisualBundle>>();
const styleCache = new Map<string, Promise<string>>();

interface CachedAssetEntry {
  url: string;
  isBlob: boolean;
}
const assetCache = new Map<string, Promise<CachedAssetEntry | null>>();
const assetRevokers = new Map<string, string>();

function lruSet<K, V>(map: Map<K, V>, key: K, val: V, max: number, onEvict?: (k: K, v: V) => void) {
  if (map.has(key)) map.delete(key);
  map.set(key, val);
  while (map.size > max) {
    const oldest = map.keys().next().value;
    if (oldest === undefined) break;
    const evicted = map.get(oldest)!;
    map.delete(oldest);
    onEvict?.(oldest, evicted);
  }
}

const SAFE_BLOB_PATH_RE = /^\/api\/v1\/blobs\/[A-Za-z0-9_-]+$/;

export function isTrustedHubPath(raw?: string): boolean {
  if (!raw) return false;
  const trimmed = raw.trim();
  if (!trimmed || trimmed.startsWith('//') || /\.\.|\\|%2e|%2f|%5c/i.test(trimmed)) return false;
  try {
    const base = typeof window !== 'undefined' ? window.location.origin : 'http://127.0.0.1';
    const parsed = new URL(trimmed, base);
    if (!SAFE_BLOB_PATH_RE.test(parsed.pathname)) return false;
    if (trimmed.startsWith('/')) return true;
    return typeof window !== 'undefined' && isSameHubOrigin(trimmed);
  } catch {
    return false;
  }
}

function isTauriOriginRuntime(): boolean {
  if (typeof window === 'undefined') return false;
  return (
    window.location.protocol === 'tauri:' ||
    window.location.hostname === 'tauri.localhost' ||
    '__TAURI_INTERNALS__' in window ||
    '__TAURI__' in window
  );
}

async function fetchHubText(path: string): Promise<string> {
  if (!isTrustedHubPath(path)) throw new Error('Untrusted visual asset URL');
  const resolved = resolveApiUrl(path);
  const resp = await fetch(resolved, { headers: sameOriginAuthHeaders(resolved) });
  if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
  return resp.text();
}

export function fetchVisualBundle(bundleUrl: string): Promise<ArticleVisualBundle> {
  const key = `${getEffectiveHubUrl()}|${bundleUrl}`;
  const cached = bundleCache.get(key);
  if (cached) return cached;
  const req = fetchHubText(bundleUrl)
    .then((raw) => {
      const parsed = JSON.parse(raw) as ArticleVisualBundle;
      if (!parsed || typeof parsed !== 'object' || typeof parsed.capsules !== 'object' || !parsed.capsules) {
        throw new Error('Invalid visual bundle payload');
      }
      return parsed;
    })
    .catch((err) => {
      if (bundleCache.get(key) === req) bundleCache.delete(key);
      throw err;
    });
  lruSet(bundleCache, key, req, MAX_BUNDLES);
  return req;
}

export function fetchVisualStylesheet(styleUrl: string): Promise<string> {
  const key = `${getEffectiveHubUrl()}|${styleUrl}`;
  const cached = styleCache.get(key);
  if (cached) return cached;
  const req = fetchHubText(styleUrl)
    .then((raw) => sanitizeCapsuleCSS(raw))
    .catch((err) => {
      if (styleCache.get(key) === req) styleCache.delete(key);
      throw err;
    });
  lruSet(styleCache, key, req, MAX_STYLESHEETS);
  return req;
}

export async function loadArticleVisualBundle(
  bundleUrl?: string,
  styleUrl?: string
): Promise<LoadedVisualBundle | null> {
  if (!bundleUrl?.trim()) return null;
  const bundle = await fetchVisualBundle(bundleUrl.trim());
  const cssParts: string[] = [];
  const targetStyleUrl = styleUrl?.trim() || bundle.style_blob_url?.trim() || '';
  if (targetStyleUrl && isTrustedHubPath(targetStyleUrl)) {
    try {
      const fetchedCss = await fetchVisualStylesheet(targetStyleUrl);
      if (fetchedCss) cssParts.push(fetchedCss);
    } catch {
      // Render capsule gracefully even if optional style blob fails.
    }
  }
  for (const inlineSheet of bundle.stylesheets ?? []) {
    if (inlineSheet) cssParts.push(sanitizeCapsuleCSS(inlineSheet));
  }
  return { bundle, css: cssParts.join('\n') };
}

function blobToDataUrl(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result ?? ''));
    reader.onerror = () => reject(reader.error ?? new Error('FileReader failed'));
    reader.readAsDataURL(blob);
  });
}

function loadVerifiedMediaAsset(blobUrl: string): Promise<CachedAssetEntry | null> {
  if (!isTrustedHubPath(blobUrl)) return Promise.resolve(null);
  const key = `${getEffectiveHubUrl()}|${blobUrl}`;
  const cached = assetCache.get(key);
  if (cached) return cached;

  const req = (async (): Promise<CachedAssetEntry | null> => {
    const resolved = resolveApiUrl(blobUrl);
    const resp = await fetch(resolved, { headers: sameOriginAuthHeaders(resolved) });
    if (!resp.ok) return null;
    const blob = await resp.blob();
    const mime = (blob.type || '').toLowerCase();
    if (!mime.startsWith('image/')) return null;
    const inTauri = isTauriOriginRuntime();
    const preferDataUri =
      blob.size <= DATA_URI_PREFERRED_MAX_BYTES || (inTauri && blob.size <= TAURI_DATA_URI_MAX_BYTES);
    if (preferDataUri) {
      const dataUrl = await blobToDataUrl(blob);
      return dataUrl ? { url: dataUrl, isBlob: false } : null;
    }
    const objUrl = URL.createObjectURL(blob);
    assetRevokers.set(key, objUrl);
    return { url: objUrl, isBlob: true };
  })().catch(() => {
    if (assetCache.get(key) === req) assetCache.delete(key);
    return null;
  });

  lruSet(assetCache, key, req, MAX_ASSETS, (evictedKey) => {
    const objUrl = assetRevokers.get(evictedKey);
    if (objUrl) {
      URL.revokeObjectURL(objUrl);
      assetRevokers.delete(evictedKey);
    }
  });
  return req;
}

// Zero-trust asset resolution: bind capsule data-wzyrm-asset keys exclusively through authenticated link.media.
export async function resolveCapsuleAssets(
  capsule: ArticleVisualCapsule,
  media?: LinkMedia[]
): Promise<Map<string, string>> {
  const out = new Map<string, string>();
  const refs = capsule.assets;
  if (!refs || !media?.length) return out;
  const byUrl = linkMediaMap(media);
  const entries = Object.entries(refs);
  await Promise.all(
    entries.map(async ([assetKey, ref]) => {
      const origUrl = ref?.original_url?.trim();
      if (!origUrl) return;
      const verified = byUrl.get(origUrl);
      if (!verified?.blob_url) return;
      const loaded = await loadVerifiedMediaAsset(verified.blob_url);
      if (loaded?.url) {
        out.set(assetKey, loaded.url);
      }
    })
  );
  return out;
}
