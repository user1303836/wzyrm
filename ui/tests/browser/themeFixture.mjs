import { createHash } from 'node:crypto';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { crc32, deflateSync } from 'node:zlib';

/**
 * Generates a deterministic RGB PNG buffer without external image dependencies.
 */
export function generateSyntheticPng(width, height, pixelFn) {
  const raw = Buffer.alloc((width * 3 + 1) * height);
  for (let y = 0; y < height; y++) {
    const row = y * (width * 3 + 1);
    raw[row] = 0;
    for (let x = 0; x < width; x++) {
      const [r, g, b] = pixelFn(x, y, width, height);
      const idx = row + 1 + x * 3;
      raw[idx] = r & 0xff;
      raw[idx + 1] = g & 0xff;
      raw[idx + 2] = b & 0xff;
    }
  }
  const chunk = (type, data) => {
    const head = Buffer.alloc(8);
    head.writeUInt32BE(data.length, 0);
    head.write(type, 4, 4, 'ascii');
    const crc = Buffer.alloc(4);
    crc.writeUInt32BE(crc32(Buffer.concat([head.subarray(4), data])) >>> 0, 0);
    return Buffer.concat([head, data, crc]);
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // 8-bit depth
  ihdr[9] = 2; // RGB
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    chunk('IHDR', ihdr),
    chunk('IDAT', deflateSync(raw, { level: 3 })),
    chunk('IEND', Buffer.alloc(0))
  ]);
}

/**
 * Generates a deterministic 16-bit PCM mono WAV buffer (no ffmpeg required).
 */
export function generateSyntheticWav(durationSec = 2, freqHz = 220, sampleRate = 24000) {
  const numSamples = Math.floor(durationSec * sampleRate);
  const dataBytes = numSamples * 2;
  const buf = Buffer.alloc(44 + dataBytes);
  buf.write('RIFF', 0, 4, 'ascii');
  buf.writeUInt32LE(36 + dataBytes, 4);
  buf.write('WAVE', 8, 4, 'ascii');
  buf.write('fmt ', 12, 4, 'ascii');
  buf.writeUInt32LE(16, 16);
  buf.writeUInt16LE(1, 20); // PCM
  buf.writeUInt16LE(1, 22); // mono
  buf.writeUInt32LE(sampleRate, 24);
  buf.writeUInt32LE(sampleRate * 2, 28);
  buf.writeUInt16LE(2, 32);
  buf.writeUInt16LE(16, 34);
  buf.write('data', 36, 4, 'ascii');
  buf.writeUInt32LE(dataBytes, 40);
  for (let i = 0; i < numSamples; i++) {
    const t = i / sampleRate;
    const env = Math.sin(Math.PI * Math.min(1, t / durationSec)) * (0.55 + 0.45 * Math.abs(Math.sin(t * 7)));
    const sample = Math.sin(2 * Math.PI * freqHz * t) * env * 0.65;
    buf.writeInt16LE(Math.max(-32767, Math.min(32767, Math.round(sample * 32767))), 44 + i * 2);
  }
  return buf;
}

export function generateWaveformPeaks(seed = 1, count = 128) {
  return Array.from({ length: count }, (_, i) => {
    const a = Math.abs(Math.sin((i + seed * 11) * 0.21));
    const b = Math.abs(Math.cos((i + seed * 5) * 0.08));
    return Number(Math.max(0.08, Math.min(0.98, 0.2 + 0.78 * a * b)).toFixed(3));
  });
}

function makeGraphic(palette, variant = 0) {
  const [c1, c2, c3] = palette;
  return generateSyntheticPng(320, 240, (x, y, w, h) => {
    const nx = x / w;
    const ny = y / h;
    const band = Math.sin((nx * 4 + ny * 2 + variant * 0.35) * Math.PI);
    const dx = nx - (0.35 + variant * 0.08);
    const dy = ny - 0.45;
    const circle = Math.sqrt(dx * dx + dy * dy) < 0.26;
    if (circle) return c3;
    const t = Math.max(0, Math.min(1, (band + 1) * 0.5));
    return [
      Math.round(c1[0] * (1 - t) + c2[0] * t),
      Math.round(c1[1] * (1 - t) + c2[1] * t),
      Math.round(c1[2] * (1 - t) + c2[2] * t)
    ];
  });
}

function writeBlob(home, bytes) {
  const hash = createHash('sha256').update(bytes).digest('hex');
  const dir = join(home, 'blobs', hash.slice(0, 2), hash.slice(2, 4));
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, hash), bytes);
  return { hash, size: bytes.length };
}

async function apiJson(baseURL, method, path, body) {
  const res = await fetch(baseURL + path, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: body !== undefined ? JSON.stringify(body) : undefined
  });
  const text = await res.text();
  if (!res.ok) throw new Error(`${method} ${path} failed (${res.status}): ${text}`);
  return text ? JSON.parse(text) : null;
}

async function postMultipartItem(baseURL, slug, fields, files) {
  const form = new FormData();
  for (const [k, v] of Object.entries(fields)) {
    if (v !== undefined && v !== null) form.set(k, String(v));
  }
  for (const f of files) {
    form.append('files', new Blob([f.buffer], { type: f.mimeType }), f.name);
  }
  const res = await fetch(`${baseURL}/api/v1/channels/${encodeURIComponent(slug)}/items`, {
    method: 'POST',
    body: form
  });
  const text = await res.text();
  if (!res.ok) throw new Error(`POST multipart ${slug} failed (${res.status}): ${text}`);
  return JSON.parse(text);
}

async function ensureChannel(baseURL, existingBySlug, { name, icon, tint, category_id }) {
  const slug = name.toLowerCase();
  const existing = existingBySlug.get(slug);
  if (existing) {
    return apiJson(baseURL, 'PATCH', `/api/v1/channels/${encodeURIComponent(existing.id)}`, {
      icon,
      tint,
      category_id
    });
  }
  const created = await apiJson(baseURL, 'POST', '/api/v1/channels', { name, icon, tint, category_id });
  existingBySlug.set(created.slug, created);
  return created;
}

/**
 * Seeds an isolated temporary wzyrmd hub with deterministic, rich synthetic content
 * covering Sidebar symbols/tints/threads, Stream, Grid + stacks, Semantic Grid,
 * Audio Browser, Quick Find, Reader with inline SVG diagram, and Settings.
 */
export async function seedThemeFixture(hub) {
  const { baseURL, home } = hub;

  const existingChannels = await apiJson(baseURL, 'GET', '/api/v1/channels');
  const existingBySlug = new Map((existingChannels || []).map((c) => [c.slug, c]));

  // 1. Categories + Tinted Channels with Custom Symbols + Threads
  const catStudio = await apiJson(baseURL, 'POST', '/api/v1/categories', {
    name: 'Studio',
    icon: 'matrix-pads',
    tint: 'amber'
  });
  const catSystems = await apiJson(baseURL, 'POST', '/api/v1/categories', {
    name: 'Systems',
    icon: 'circuit-chip',
    tint: 'violet'
  });

  const chVisual = await ensureChannel(baseURL, existingBySlug, {
    name: 'visual',
    icon: 'optics-lens',
    tint: 'sky',
    category_id: catStudio.id
  });
  const chAudio = await ensureChannel(baseURL, existingBySlug, {
    name: 'audio',
    icon: 'waveform-rack',
    tint: 'teal',
    category_id: catStudio.id
  });
  const chReading = await ensureChannel(baseURL, existingBySlug, {
    name: 'reading',
    icon: 'bookshelf',
    tint: 'sage',
    category_id: catStudio.id
  });
  const chCode = await ensureChannel(baseURL, existingBySlug, {
    name: 'code',
    icon: 'code-tile',
    tint: 'coral',
    category_id: catSystems.id
  });
  const chInspo = await ensureChannel(baseURL, existingBySlug, {
    name: 'inspo',
    icon: 'crest-star',
    tint: 'rose',
    category_id: catSystems.id
  });

  // Threads on general and visual
  const thGeneral1 = await apiJson(baseURL, 'POST', '/api/v1/channels/general/threads', { title: 'Theme checklist' });
  await apiJson(baseURL, 'POST', '/api/v1/channels/general/threads', { title: 'Typography notes' });
  const thVisual1 = await apiJson(baseURL, 'POST', '/api/v1/channels/visual/threads', { title: 'Poster studies' });

  await apiJson(baseURL, 'POST', '/api/v1/channels/general/items', {
    body: 'Check contrast on tinted sidebar rows, modals, code blocks, and waveform controls.',
    thread_id: thGeneral1.id
  });
  await apiJson(baseURL, 'POST', '/api/v1/channels/visual/items', {
    body: 'Comparing archival poster proportions and matte paper margins.',
    thread_id: thVisual1.id
  });

  // 2. Synthetic visual assets
  const palettes = [
    [[218, 86, 54], [244, 178, 92], [32, 42, 68]],
    [[34, 86, 198], [108, 168, 240], [246, 232, 196]],
    [[36, 134, 88], [134, 198, 148], [24, 34, 30]],
    [[146, 76, 196], [224, 146, 192], [250, 244, 232]],
    [[198, 52, 68], [240, 128, 112], [28, 24, 26]],
    [[48, 132, 148], [154, 212, 216], [240, 196, 96]]
  ];
  const imgA = makeGraphic(palettes[0], 0);
  const imgB = makeGraphic(palettes[1], 1);
  const imgC = makeGraphic(palettes[2], 2);
  const imgD = makeGraphic(palettes[3], 3);
  const imgE = makeGraphic(palettes[4], 4);
  const imgF = makeGraphic(palettes[5], 5);
  // Near-duplicate of imgA (tiny pixel shift) for Grid "Stack similar"
  const imgADup = makeGraphic([[220, 88, 56], [244, 178, 92], [32, 42, 68]], 0.02);

  // Transparent black-ink technical SVG diagram for Reader & figure-mat verification
  const diagramSvg = Buffer.from(
    `<svg xmlns="http://www.w3.org/2000/svg" width="760" height="240" viewBox="0 0 760 240">
      <g fill="none" stroke="#111111" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <rect x="28" y="64" width="144" height="92" rx="8"/>
        <rect x="284" y="64" width="176" height="92" rx="8"/>
        <rect x="568" y="64" width="164" height="92" rx="8"/>
        <path d="M172 110 H284 M274 102 L284 110 L274 118"/>
        <path d="M460 110 H568 M558 102 L568 110 L558 118"/>
        <path d="M372 156 V196 H100 V156 M92 166 L100 156 L108 166" stroke-dasharray="6 5"/>
      </g>
      <g fill="#111111" font-family="ui-monospace, Menlo, monospace" font-size="14" text-anchor="middle">
        <text x="100" y="106">Theme CSS</text>
        <text x="100" y="128" font-size="11">tokens + parts</text>
        <text x="372" y="106">Validator &amp; Runtime</text>
        <text x="372" y="128" font-size="11">AA contrast + policy</text>
        <text x="650" y="106">Contact Sheet</text>
        <text x="650" y="128" font-size="11">8 views + DOM audit</text>
        <text x="236" y="216" font-size="11">deterministic feedback loop</text>
      </g>
    </svg>`,
    'utf8'
  );

  // 3. Stream items in #general (notes, code, 4-image mosaic, audio, link article, file)
  const pinnedNote = await apiJson(baseURL, 'POST', '/api/v1/channels/general/items', {
    body: '# Studio Design System #studio #design\n\n> Keep surfaces calm, text contrast >= 4.5:1, and direct file drag-out effortless.\n\n- Verify `tabular-nums` alignment on timestamps and counts\n- Check **pinned accent rules** and hover toolbar contrast',
    pinned: true
  });

  const codeItem = await apiJson(baseURL, 'POST', '/api/v1/channels/general/items', {
    body: 'Contrast compositor reference #code #theme\n\n```typescript\nexport function contrastRatio(fgLum: number, bgLum: number): number {\n  // WCAG 2.1 relative luminance contrast ratio\n  const hi = Math.max(fgLum, bgLum) + 0.05;\n  const lo = Math.min(fgLum, bgLum) + 0.05;\n  return Number((hi / lo).toFixed(3));\n}\n```'
  });

  const mosaicItem = await postMultipartItem(
    baseURL,
    'general',
    { body: 'Color balance studies for cover layout #visual #inspo' },
    [
      { name: 'terracotta-study.png', mimeType: 'image/png', buffer: imgA },
      { name: 'cobalt-facade.png', mimeType: 'image/png', buffer: imgB },
      { name: 'emerald-print.png', mimeType: 'image/png', buffer: imgC },
      { name: 'violet-glass.png', mimeType: 'image/png', buffer: imgD }
    ]
  );

  const wav1 = generateSyntheticWav(2.4, 220);
  const wav2 = generateSyntheticWav(3.1, 330);
  const wav3 = generateSyntheticWav(1.8, 165);

  const generalAudio = await postMultipartItem(
    baseURL,
    'general',
    { body: 'Warm analog bass bounce 124 BPM #audio #studio' },
    [{ name: 'analog_bass_124bpm.wav', mimeType: 'audio/wav', buffer: wav1 }]
  );

  // Seed a clean synthetic PNG icon for .txt so /api/v1/ext-icons/txt never 404s in headless preview
  const txtIconPng = generateSyntheticPng(32, 32, (x, y) => {
    const border = x < 4 || x > 27 || y < 2 || y > 29;
    if (border) return [226, 232, 240];
    const isLine = x >= 8 && x <= 23 && (y === 10 || y === 15 || y === 20 || (y === 25 && x <= 18));
    return isLine ? [71, 85, 105] : [255, 255, 255];
  });
  await fetch(`${baseURL}/api/v1/ext-icons/txt`, {
    method: 'PUT',
    headers: { 'Content-Type': 'image/png' },
    body: txtIconPng
  });

  await postMultipartItem(
    baseURL,
    'general',
    { body: 'Release checklist attachment #ops' },
    [{ name: 'session_notes.txt', mimeType: 'text/plain', buffer: Buffer.from('1. Run theme-check\n2. Capture 8-view contact sheet\n3. Verify safe mode\n') }]
  );

  // Archived article item in #general (and #reading) so Reader can open directly from #general
  const articleItem = await apiJson(baseURL, 'POST', '/api/v1/channels/general/items', {
    body: 'https://archive.example/calm-desktop-surfaces — essential reading on hairline layering and archival ink contrast #reading #design'
  });

  // 4. Grid + Stacks items in #visual
  const visualSeed = [
    ['poster-warm-v1.png', 'Warm terracotta poster take 1 #visual #warm', imgA],
    ['poster-warm-v2.png', 'Warm terracotta poster take 2 (stack variant) #visual #warm', imgADup],
    ['cobalt-elevation.png', 'Cobalt architectural study #visual #cool', imgB],
    ['botanical-grid.png', 'Emerald screenprint sheet #visual #cool', imgC],
    ['violet-prism.png', 'Violet studio refraction #visual #glass', imgD],
    ['crimson-sleeve.png', 'Crimson record sleeve layout #visual #warm', imgE],
    ['teal-blueprint.png', 'Teal studio acoustics chart #visual #cool', imgF],
    ['signal-diagram.svg', 'Transparent black-ink diagram for figure-mat check #visual #diagram', diagramSvg]
  ];
  for (const [name, body, buffer] of visualSeed) {
    const mimeType = name.endsWith('.svg') ? 'image/svg+xml' : 'image/png';
    await postMultipartItem(baseURL, 'visual', { body }, [{ name, mimeType, buffer }]);
  }

  // 5. Audio Browser items in #audio
  const audioItems = [];
  const audioSeed = [
    ['acid_bass_124bpm_Fm.wav', 'TB-303 dry acid loop 124 BPM F minor #audio #synth', wav1],
    ['rhodes_chords_96bpm_Cmaj7.wav', 'Electric piano Rhodes take 96 BPM Cmaj7 #audio #keys', wav2],
    ['tape_break_132bpm_Am.wav', 'Resampled drum break 132 BPM A minor #audio #drums', wav3]
  ];
  for (const [name, body, buffer] of audioSeed) {
    const it = await postMultipartItem(baseURL, 'audio', { body }, [{ name, mimeType: 'audio/wav', buffer }]);
    audioItems.push(it);
  }

  // 6. Semantic Grid dense topical items in #code (3 clear clusters -> territories & affinity arcs)
  const semanticSeed = [
    ['Rust zero-copy parser borrow checker ergonomics for fast CLI startup', ['rust', 'cli']],
    ['Cargo incremental workspace caching and deterministic release artifacts', ['rust', 'cli']],
    ['SQLite WAL checkpoint tuning and prepared statement pooling in Go hubs', ['systems', 'sqlite']],
    ['Pure Go CSS tokenizer handling backslash escapes and bounded reads', ['systems', 'css']],
    ['Analog tape saturation compressor attack release curves for drum bus', ['audio', 'dsp']],
    ['Biquad parametric equalizer filter stability and zero-delay feedback', ['audio', 'dsp']],
    ['Granular synthesizer windowing envelope and time-stretch grain clouds', ['audio', 'synth']],
    ['Mastering LUFS loudness metering and true-peak limiter calibration', ['audio', 'dsp']],
    ['Swiss editorial typography grid proportions and tabular numeral rhythm', ['design', 'type']],
    ['Archival paper contrast ratios WCAG AA ink hierarchy and 1px hairlines', ['design', 'ui']],
    ['Minimalist spatial canvas camera interpolation and cluster contours', ['design', 'ui']],
    ['Monochrome print layout ink density and optical micro-typography', ['design', 'type']]
  ];
  for (const [body, tags] of semanticSeed) {
    const it = await apiJson(baseURL, 'POST', '/api/v1/channels/code/items', { body });
    await apiJson(baseURL, 'POST', `/api/v1/items/${encodeURIComponent(it.id)}/tags`, { add: tags });
  }

  // Also seed a note in #reading and #inspo so sidebar counts look populated
  await apiJson(baseURL, 'POST', '/api/v1/channels/reading/items', {
    body: 'Collected essays on typographic restraint, e-ink displays, and local-first tools #reading'
  });
  await apiJson(baseURL, 'POST', '/api/v1/channels/inspo/items', {
    body: 'Hardware synthesizer front-panel silkscreen markings and tactile keycaps #inspo #hardware'
  });

  // 7. Enrich SQLite directly with offline archived Reader article + inline figure + deterministic audio waveforms
  const figBlob = writeBlob(home, diagramSvg);
  const articleMarkdown = [
    '## Calm Desktop Surfaces',
    '',
    'Refined tools let user media and prose dominate visual weight while structural chrome recedes into subtle tonal shifts and `1px` hairlines.',
    '',
    '> Good contrast is not harshness; it is clear separation across resting, hovered, selected, and tinted states.',
    '',
    '![Theme verification loop diagram](https://archive.example/diagram.svg)',
    '',
    '### Verification Pipeline',
    '',
    'Every custom theme passes static tokenization, composited WCAG AA checks, and a deterministic multi-view screenshot sheet.',
    '',
    '```css',
    ':root[data-custom-theme="studio-glass"] {',
    '  --bg-canvas: #ffffff;',
    '  --ink-primary: #161922;',
    '}',
    '```'
  ].join('\n');

  const articleText = articleMarkdown.replace(/[#>`*`[\]()!]/g, ' ');
  const now = new Date().toISOString();

  const db = new DatabaseSync(join(home, 'wzyrm.db'));
  try {
    db.exec('PRAGMA busy_timeout = 5000;');
    // Populate deterministic waveform peaks & durations on seeded WAV attachments (works even without ffmpeg)
    const allAudio = [generalAudio, ...audioItems];
    const updAtt = db.prepare('UPDATE attachments SET waveform_json = ?, duration_ms = ?, sample_rate = 24000 WHERE id = ?');
    allAudio.forEach((it, idx) => {
      const att = it.attachments?.[0];
      if (!att) return;
      const peaks = JSON.stringify(generateWaveformPeaks(idx + 1, 128));
      updAtt.run(peaks, [2400, 2400, 3100, 1800][idx] ?? 2200, att.id);
    });

    // Upsert archived link embed + local cached inline SVG figure for ReaderModal
    const linkId = 'lnk-theme-preview-article';
    db.prepare('DELETE FROM link_embeds WHERE item_id = ?').run(articleItem.id);
    db.prepare(
      `INSERT INTO link_embeds (id, item_id, url, canonical_url, domain, title, description, article_markdown, article_text, status, media_hydrated, created_at)
       VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'ready', 1, ?)`
    ).run(
      linkId,
      articleItem.id,
      'https://archive.example/calm-desktop-surfaces',
      'https://archive.example/calm-desktop-surfaces',
      'archive.example',
      'Calm Desktop Surfaces & Archival Contrast',
      'Hairline layering, composited AA contrast, and deterministic theme verification.',
      articleMarkdown,
      articleText,
      now
    );

    db.prepare(
      `INSERT OR REPLACE INTO link_embed_media (link_id, url, blob_hash, mime_type, width, height, size_bytes, transparent, created_at)
       VALUES (?, ?, ?, 'image/svg+xml', 760, 240, ?, 1, ?)`
    ).run(linkId, 'https://archive.example/diagram.svg', figBlob.hash, figBlob.size, now);
  } finally {
    db.close();
  }

  return {
    categories: { catStudio, catSystems },
    channels: { chVisual, chAudio, chReading, chCode, chInspo },
    items: { pinnedNote, codeItem, mosaicItem, generalAudio, articleItem }
  };
}
