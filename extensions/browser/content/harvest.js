(() => {
  const MAX_IMAGES = 200;
  const MAX_CSS_NODES = 6000;
  const LAZY_ATTRS = [
    'data-full-src',
    'data-hires',
    'data-zoom-src',
    'data-original',
    'data-src',
    'data-lazy-src'
  ];
  const KNOWN_FORMATS = new Set(['jpg', 'jpeg', 'png', 'webp', 'gif', 'avif', 'svg']);
  const SKIP_TAGS = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'META', 'LINK', 'HEAD', 'TITLE', 'SVG', 'PATH']);

  function resolveUrl(raw) {
    const trimmed = String(raw || '').trim();
    if (!trimmed) return '';
    if (trimmed.startsWith('data:image/')) {
      return trimmed.length >= 120 ? trimmed : '';
    }
    try {
      const parsed = new URL(trimmed, document.baseURI);
      if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return '';
      return parsed.href;
    } catch {
      return '';
    }
  }

  // Spec-safe srcset parser: handles commas embedded inside CDN URLs (Cloudinary/Imgix).
  function parseSrcset(srcset) {
    const str = String(srcset || '');
    const out = [];
    let i = 0;
    const len = str.length;

    while (i < len) {
      while (i < len && (str[i] === ' ' || str[i] === '\t' || str[i] === '\n' || str[i] === '\r' || str[i] === ',')) {
        i++;
      }
      if (i >= len) break;

      const urlStart = i;
      while (i < len && !/\s/.test(str[i])) i++;
      let url = str.slice(urlStart, i);

      let descriptor = '';
      if (url.endsWith(',')) {
        url = url.replace(/,+$/, '');
      } else {
        while (i < len && /\s/.test(str[i])) i++;
        const descStart = i;
        let inParen = false;
        while (i < len) {
          const ch = str[i];
          if (ch === '(') inParen = true;
          else if (ch === ')') inParen = false;
          else if (ch === ',' && !inParen) {
            i++;
            break;
          }
          i++;
        }
        descriptor = str.slice(descStart, i).replace(/,+$/, '').trim();
      }

      if (!url) continue;
      let width = 0;
      let density = 1;
      const wMatch = descriptor.match(/^(\d+)w$/i);
      const xMatch = descriptor.match(/^(\d+(?:\.\d+)?)x$/i);
      if (wMatch) width = parseInt(wMatch[1], 10);
      else if (xMatch) density = parseFloat(xMatch[1]);
      out.push({ url, width, density });
    }
    return out;
  }

  function pickBestSrcset(srcset, baseWidth = 0) {
    const candidates = parseSrcset(srcset);
    if (candidates.length === 0) return null;
    let best = candidates[0];
    let bestScore = best.width || best.density * Math.max(baseWidth, 300);

    for (let i = 1; i < candidates.length; i++) {
      const c = candidates[i];
      const score = c.width || c.density * Math.max(baseWidth, 300);
      if (score > bestScore) {
        best = c;
        bestScore = score;
      }
    }
    return best;
  }

  function detectFormat(url, hintType = '') {
    const lowerHint = String(hintType || '').toLowerCase();
    if (lowerHint.includes('jpeg') || lowerHint.includes('jpg')) return 'jpg';
    if (lowerHint.includes('png')) return 'png';
    if (lowerHint.includes('webp')) return 'webp';
    if (lowerHint.includes('gif')) return 'gif';
    if (lowerHint.includes('avif')) return 'avif';
    if (lowerHint.includes('svg')) return 'svg';

    if (url.startsWith('data:image/')) {
      const m = url.match(/^data:image\/([a-z0-9+.-]+)/i);
      if (m) {
        const sub = m[1].toLowerCase();
        if (sub === 'jpeg') return 'jpg';
        if (sub === 'svg+xml') return 'svg';
        if (KNOWN_FORMATS.has(sub)) return sub;
      }
      return 'other';
    }

    try {
      const parsed = new URL(url);
      for (const key of ['format', 'fm', 'f', 'ext']) {
        const val = (parsed.searchParams.get(key) || '').toLowerCase();
        if (val === 'jpeg') return 'jpg';
        if (KNOWN_FORMATS.has(val)) return val;
      }
      const extMatch = parsed.pathname.toLowerCase().match(/\.([a-z0-9]{2,5})$/);
      if (extMatch) {
        const ext = extMatch[1] === 'jpeg' ? 'jpg' : extMatch[1];
        if (KNOWN_FORMATS.has(ext)) return ext;
      }
    } catch {}
    return 'other';
  }

  function extractCssUrls(bgValue) {
    if (!bgValue || bgValue === 'none' || !bgValue.includes('url(')) return [];
    const urls = [];
    const re = /url\(\s*(?:"([^"]+)"|'([^']+)'|([^)"']+))\s*\)/gi;
    let m;
    while ((m = re.exec(bgValue)) !== null) {
      const raw = (m[1] || m[2] || m[3] || '').trim();
      if (raw) urls.push(raw);
    }
    return urls;
  }

  const found = new Map();

  function recordImage({ url, width = 0, height = 0, alt = '', formatHint = '', source = 'img' }) {
    const resolved = resolveUrl(url);
    if (!resolved) return;

    const w = Math.max(0, Math.round(Number(width) || 0));
    const h = Math.max(0, Math.round(Number(height) || 0));
    if (w > 0 && h > 0 && Math.max(w, h) <= 16) return;

    const format = detectFormat(resolved, formatHint);
    const existing = found.get(resolved);
    if (existing) {
      if (w * h > existing.width * existing.height) {
        existing.width = w;
        existing.height = h;
      }
      if (!existing.alt && alt) existing.alt = alt.slice(0, 140);
      if (existing.format === 'other' && format !== 'other') existing.format = format;
      return;
    }

    found.set(resolved, {
      url: resolved,
      width: w,
      height: h,
      alt: String(alt || '').trim().slice(0, 140),
      format,
      source
    });
  }

  function inspectImgElement(img, pictureSources = []) {
    const rect = img.getBoundingClientRect();
    const natW = img.naturalWidth || 0;
    const natH = img.naturalHeight || 0;
    const baseW = natW || Math.round(rect.width) || 0;
    const baseH = natH || Math.round(rect.height) || 0;
    const aspect = baseW > 0 && baseH > 0 ? baseH / baseW : 0;
    const alt = img.alt || img.getAttribute('aria-label') || img.title || '';

    let bestUrl = '';
    let bestW = natW;
    let bestH = natH;
    let bestHint = '';
    let source = pictureSources.length > 0 ? 'picture' : 'img';

    for (const srcEl of pictureSources) {
      const srcset = srcEl.getAttribute('srcset') || srcEl.getAttribute('data-srcset') || '';
      const best = pickBestSrcset(srcset, baseW);
      if (!best) continue;
      const candW = best.width || Math.round(baseW * best.density);
      if (!bestUrl || candW > bestW) {
        bestUrl = best.url;
        bestW = candW || baseW;
        bestH = aspect && bestW ? Math.round(bestW * aspect) : baseH;
        bestHint = srcEl.getAttribute('type') || '';
      }
    }

    const imgSrcset = img.getAttribute('srcset') || img.getAttribute('data-srcset') || '';
    const imgBest = pickBestSrcset(imgSrcset, baseW);
    if (imgBest) {
      const candW = imgBest.width || Math.round(baseW * imgBest.density);
      if (!bestUrl || candW >= bestW) {
        bestUrl = imgBest.url;
        bestW = Math.max(natW, candW || baseW);
        bestH = aspect && bestW ? Math.round(bestW * aspect) : baseH;
      }
    }

    for (const attr of LAZY_ATTRS) {
      const lazyVal = img.getAttribute(attr);
      if (lazyVal && !bestUrl) {
        bestUrl = lazyVal;
        break;
      }
    }

    const fallbackUrl = img.currentSrc || img.src || img.getAttribute('src') || '';
    if (!bestUrl) {
      bestUrl = fallbackUrl;
    }

    if (bestUrl) {
      recordImage({
        url: bestUrl,
        width: bestW || baseW,
        height: bestH || baseH,
        alt,
        formatHint: bestHint,
        source
      });
    }
    if (fallbackUrl && fallbackUrl !== bestUrl) {
      recordImage({
        url: fallbackUrl,
        width: natW || Math.round(rect.width),
        height: natH || Math.round(rect.height),
        alt,
        source: 'img'
      });
    }
  }

  const visitedImgs = new Set();
  for (const picture of document.querySelectorAll('picture')) {
    const sources = Array.from(picture.querySelectorAll('source'));
    const img = picture.querySelector('img');
    if (img) {
      visitedImgs.add(img);
      inspectImgElement(img, sources);
    } else {
      for (const s of sources) {
        const best = pickBestSrcset(s.getAttribute('srcset') || '', 0);
        if (best) {
          recordImage({
            url: best.url,
            width: best.width,
            height: 0,
            formatHint: s.getAttribute('type') || '',
            source: 'picture'
          });
        }
      }
    }
  }

  for (const img of document.querySelectorAll('img')) {
    if (!visitedImgs.has(img)) {
      inspectImgElement(img);
    }
  }

  const allNodes = document.body ? document.body.getElementsByTagName('*') : [];
  const limit = Math.min(allNodes.length, MAX_CSS_NODES);
  for (let i = 0; i < limit; i++) {
    const el = allNodes[i];
    if (SKIP_TAGS.has(el.tagName)) continue;
    const bg = getComputedStyle(el).backgroundImage;
    if (!bg || bg === 'none' || !bg.includes('url(')) continue;
    const urls = extractCssUrls(bg);
    if (urls.length === 0) continue;
    const rect = el.getBoundingClientRect();
    const dpr = window.devicePixelRatio || 1;
    const w = Math.round(rect.width * dpr);
    const h = Math.round(rect.height * dpr);
    const alt = el.getAttribute('aria-label') || el.getAttribute('title') || '';
    for (const u of urls) {
      recordImage({ url: u, width: w, height: h, alt, source: 'css' });
    }
  }

  for (const sel of ['meta[property="og:image"]', 'meta[name="twitter:image"]']) {
    const meta = document.querySelector(sel);
    const content = meta?.getAttribute('content');
    if (content) {
      recordImage({ url: content, width: 0, height: 0, alt: document.title || '', source: 'meta' });
    }
  }

  const images = Array.from(found.values())
    .sort((a, b) => {
      const areaA = a.width * a.height;
      const areaB = b.width * b.height;
      if (areaB !== areaA) return areaB - areaA;
      return Math.max(b.width, b.height) - Math.max(a.width, a.height);
    })
    .slice(0, MAX_IMAGES);

  return {
    pageUrl: location.href,
    pageTitle: document.title || '',
    images
  };
})();
