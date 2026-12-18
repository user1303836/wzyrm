import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const { chromium } = createRequire(import.meta.url)('playwright');
const root = fileURLToPath(new URL('../', import.meta.url));
const read = name => readFileSync(join(root, name));
const save = (name, data) => writeFileSync(join(root, name), data);
const svg = read('docs/assets/logo.svg').toString();
const paths = [...svg.matchAll(/<path .*?fill="(#[0-9A-F]{6})".*? d="([^"]+)"\/>/g)];
if (!paths.length || !paths[0][0].includes('id="wyrm"')) throw Error('Missing wyrm silhouette');
if (paths.length !== svg.match(/<path\b/g).length) throw Error('Unsupported path in docs/assets/logo.svg');

function android(name, size, viewport, scale, monochrome) {
  const translate = n => Number((viewport / 2 - n * scale).toFixed(3));
  const body = (monochrome ? paths.slice(0, 1) : paths).map(([, color, d]) =>
    `        <path android:fillColor="${monochrome || color}" android:fillType="${d === paths[0][2] ? 'evenOdd' : 'nonZero'}"
            android:pathData="${d}" />`
  ).join('\n');
  const tile = name === 'ic_brand_mark'
    ? '\n    <path android:fillColor="#FFFFFF" android:pathData="M141,9H459Q591,9 591,141V459Q591,591 459,591H141Q9,591 9,459V141Q9,9 141,9Z" />'
    : '';
  save('mobile/android/app/src/main/res/drawable/' + name + '.xml', `<?xml version="1.0" encoding="utf-8"?>
<vector xmlns:android="http://schemas.android.com/apk/res/android"
    android:width="${size}dp" android:height="${size}dp"
    android:viewportWidth="${viewport}" android:viewportHeight="${viewport}">${tile}
    <group android:scaleX="${scale}" android:scaleY="${scale}"
        android:translateX="${translate(300)}" android:translateY="${translate(250)}">
${body}
    </group>
</vector>
`);
}

function ico(images) {
  const directory = Buffer.alloc(6 + 16 * images.length);
  directory.writeUInt16LE(1, 2);
  directory.writeUInt16LE(images.length, 4);
  let offset = directory.length;
  images.forEach((png, i) => {
    const base = 6 + i * 16;
    directory[base] = directory[base + 1] = png.readUInt32BE(16) % 256;
    directory.writeUInt16LE(1, base + 4);
    directory.writeUInt16LE(32, base + 6);
    directory.writeUInt32LE(png.length, base + 8);
    directory.writeUInt32LE(offset, base + 12);
    offset += png.length;
  });
  return Buffer.concat([directory, ...images]);
}

const browser = await chromium.launch(process.env.CHROMIUM_PATH
  ? { executablePath: process.env.CHROMIUM_PATH }
  : { channel: 'chrome' });
const images = new Map();
async function render(size, style = 'tile') {
  const key = style + size;
  if (!images.has(key)) {
    const url = await page.evaluate(async ({ size, style }) => {
      const ctx = document.createElement('canvas').getContext('2d');
      ctx.canvas.width = ctx.canvas.height = size;
      const tile = style === 'dock' ? size * 824 / 1024 : size;
      const padding = (size - tile) / 2;
      const flat = style === 'maskable' || style === 'touch';
      if (style !== 'template') {
        ctx.fillStyle = 'white';
        ctx.beginPath();
        ctx.roundRect(padding, padding, tile, tile, flat ? 0 : tile * 0.224);
        ctx.fill();
      }
      const width = tile * (style === 'maskable' ? 0.70 : style === 'template' ? 0.91 : 0.84);
      const image = style === 'template' ? window.mask : size <= 26 ? window.tiny
        : size <= 48 ? window.vector : window.model;
      const height = width * image.naturalHeight / image.naturalWidth;
      ctx.imageSmoothingQuality = 'high';
      ctx.drawImage(image, (size - width) / 2, (size - height) / 2, width, height);
      return ctx.canvas.toDataURL();
    }, { size, style });
    images.set(key, Buffer.from(url.split(',')[1], 'base64'));
  }
  return images.get(key);
}

let page;
const desktop = 'desktop/src-tauri/icons/';
try {
  page = await browser.newPage();
  const artwork = svg.slice(svg.indexOf('<path'), svg.indexOf('</g>'));
  const vector = content => 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(
    `<svg xmlns="http://www.w3.org/2000/svg" width="600" height="500" viewBox="0 0 600 500">${content}</svg>`);
  await page.evaluate(async sources => {
    for (const [key, src] of Object.entries(sources)) {
      const image = new Image();
      image.src = src;
      await image.decode();
      window[key] = image;
    }
  }, {
    mask: vector(paths[0][0].replace(paths[0][1], '#000000')),
    tiny: vector(artwork.replace(/<path class="detail".+?\/>/g, '')),
    vector: vector(artwork),
    model: 'data:image/png;base64,' + read('docs/assets/wzyrm.png').toString('base64')
  });
  for (const path of ['ui/public/icon.svg', 'site/public/favicon.svg', 'extensions/browser/icons/icon.svg']) {
    save(path, svg);
  }
  for (const size of [16, 32, 48, 128]) save(`extensions/browser/icons/icon-${size}.png`, await render(size));
  save('extensions/raycast/assets/icon.png', await render(512));
  for (const size of [192, 512]) save(`ui/public/icon-${size}.png`, await render(size));
  save('ui/public/icon-maskable-512.png', await render(512, 'maskable'));
  save('ui/public/apple-touch-icon.png', await render(180, 'touch'));
  save('ui/public/favicon-32.png', await render(32));
  save('ui/public/favicon.ico', ico([await render(16), await render(32), await render(48)]));

  save(desktop + '32x32.png', await render(32));
  save(desktop + '128x128.png', await render(128));
  save(desktop + '128x128@2x.png', await render(256));
  save(desktop + 'drag-badge.png', await render(64));
  save(desktop + 'tray-icon.png', await render(44, 'template'));
  save(desktop + 'icon.png', await render(1024, 'dock'));
  // Tauri uses the first ICO frame for the default window icon.
  save(desktop + 'icon.ico', ico([await render(256), await render(48), await render(32), await render(16)]));

  android('ic_brand_mark', 28, 600, 0.82);
  android('ic_launcher_foreground', 108, 108, 0.094);
  android('ic_launcher_monochrome', 108, 108, 0.094, '#000000');
  android('ic_notification_upload', 24, 600, 0.94, '#FFFFFF');

  if (process.platform === 'darwin') {
    const dir = mkdtempSync(join(tmpdir(), 'wzyrm-icons-'));
    try {
      const iconset = join(dir, 'wzyrm.iconset');
      mkdirSync(iconset);
      for (const n of [16, 32, 128, 256, 512]) {
        writeFileSync(join(iconset, `icon_${n}x${n}.png`), await render(n, 'dock'));
        writeFileSync(join(iconset, `icon_${n}x${n}@2x.png`), await render(2 * n, 'dock'));
      }
      execFileSync('iconutil', ['-c', 'icns', '-o', join(root, desktop, 'icon.icns'), iconset]);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  }
} finally {
  await browser.close();
}
