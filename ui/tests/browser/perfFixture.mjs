import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';

export const topics = ['studio', 'mastering', 'archive', 'drums', 'guitar', 'vocals', 'mixdown', 'sketch', 'sampler', 'panorama', 'sequence', 'synth'];
export const itemId = n => String(n).padStart(26, '0');

// Seed the temporary hub in one transaction, without timing media processing or indexing.
export async function seed(home, browser) {
  const page = await browser.newPage();
  const photos = await page.evaluate(() => {
    const canvas = document.createElement('canvas');
    const ctx = canvas.getContext('2d');
    return Array.from({ length: 48 }, (_, i) => {
      canvas.width = [384, 288, 240, 384, 320][i % 5];
      canvas.height = [240, 384, 320, 288, 320][i % 5];
      for (let j = 0; j < 400; j++) {
        ctx.fillStyle = 'hsl(' + (i * 39 + j) + ' 42% ' + (25 + j % 56) + '%)';
        ctx.fillRect(j * 53 % 384, j * 139 % 384, 384 / (j + 1) + 16, 384 / (j + 1) + 40);
      }
      return [canvas.width, canvas.height, canvas.toDataURL('image/jpeg', .85).split(',')[1]];
    });
  });
  await page.close();
  function blob(data) {
    const hash = createHash('sha256').update(data).digest('hex');
    const dir = join(home, 'blobs', hash.slice(0, 2), hash.slice(2, 4));
    mkdirSync(dir, { recursive: true });
    const path = join(dir, hash);
    writeFileSync(path, data);
    return { path, hash, size: data.length };
  }
  const images = photos.map(([width, height, data]) => ({ width, height, ...blob(Buffer.from(data, 'base64')) }));
  function clip(name, source) {
    const file = join(home, name);
    execFileSync('ffmpeg', ['-v', 'error', '-f', 'lavfi', '-i', source, '-t', '1', file]);
    return blob(readFileSync(file));
  }
  const video = clip('clip.mp4', 'testsrc2=size=320x180:rate=12');
  const audio = clip('loop.wav', 'sine=frequency=330');
  const text = blob(Buffer.from('Session track list'));
  const wave = JSON.stringify(Array.from({ length: 160 }, (_, i) => Math.abs(Math.sin(i / 5))));
  const db = new DatabaseSync(join(home, 'wzyrm.db'));
  try {
    db.exec(`PRAGMA busy_timeout=5000;
      BEGIN IMMEDIATE;
      INSERT OR IGNORE INTO channels(id,slug,name,position,created_at)
      VALUES('visual','visual','visual',2,'2026-01-01T00:00:00Z');
      UPDATE channels SET default_view='grid' WHERE slug='visual';
      INSERT INTO tags(id,name,created_at) VALUES('group','production','2026-01-01T00:00:00Z');`);
    const channel = db.prepare('SELECT id FROM channels WHERE slug=?');
    const general = channel.get('general').id, visual = channel.get('visual').id;
    const item = db.prepare(`INSERT INTO items(id,seq,channel_id,body,created_at,updated_at,source_device)
      VALUES(?,?,?,?,?,?,'Studio Mac')`);
    const file = db.prepare(`INSERT INTO attachments(id,item_id,kind,filename,mime_type,size_bytes,
      blob_hash,created_at,width,height,duration_ms,thumb_path,waveform_json) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`);
    const tag = db.prepare("INSERT INTO item_tags(item_id,tag_id) VALUES(?,'group')");
    const link = db.prepare(`INSERT INTO link_embeds(id,item_id,url,domain,title,status,created_at)
      VALUES(?,?,'https://example.org/reference','example.org','Making a record','ready',?)`);
    for (let n = 1; n <= 1100; n++) {
      const id = itemId(n), topic = topics[n % topics.length];
      const stamp = new Date(Date.UTC(2026, 0, 1, 0, n * 73)).toISOString();
      const body = '**Session ' + n + '** · ' + topic + ' with [reference](https://example.org/) and *notes*' +
        (n % 3 ? '\n\n- Arrange layers and listen to the dry signal\n- Revise `return` levels' :
          '\n\n```typescript\nexport function mix' + n + '(level: number) {\n  return Math.min(1, level * 0.85);\n}\n```');
      item.run(id, n, n > 1000 ? visual : general, body, stamp, stamp);
      if (n % 4 === 0) tag.run(id);
      if (n <= 1000 && n % 11 === 0) link.run('link' + n, id, stamp);
      const imagesInPost = n > 1000 ? 4 + Number(n % 5 === 0) : n % 5 === 0 ? 4 : 0;
      for (let k = 0; k < imagesInPost; k++) {
        const p = images[(n * 7 + k) % images.length];
        file.run(id + '-' + k, id, 'image', topic + '-' + n + '-' + k + '.jpg', 'image/jpeg',
          p.size, p.hash, stamp, p.width, p.height, null, p.path, '');
      }
      if (n > 1000) continue;
      if (n % 13 === 0) file.run(id + '-a', id, 'audio', topic + n + '.wav', 'audio/wav',
        audio.size, audio.hash, stamp, null, null, 1000, '', wave);
      if (n % 17 === 0) file.run(id + '-v', id, 'video', topic + n + '.mp4', 'video/mp4',
        video.size, video.hash, stamp, 320, 180, 1000, images[n % images.length].path, '');
      if (n % 19 === 0) file.run(id + '-f', id, 'file', topic + n + '.txt', 'text/plain',
        text.size, text.hash, stamp, null, null, null, '', '');
    }
    db.exec(`INSERT INTO file_index(id,item_id,channel_id,kind,extension,filename,name_key,type_key,size_bytes,saved_at,posted_at)
      SELECT a.id,a.item_id,i.channel_id,a.kind,substr(a.filename,-3),a.filename,cast(a.filename as blob),
        a.kind,a.size_bytes,a.created_at,i.created_at FROM attachments a JOIN items i ON i.id=a.item_id;
      INSERT INTO items_fts(item_id,body,filenames,link_text,tags)
      SELECT i.id,i.body,coalesce(group_concat(a.filename,' '),''),coalesce(l.url,''),
        CASE WHEN i.seq%4=0 THEN 'production' ELSE '' END
      FROM items i LEFT JOIN attachments a ON i.id=a.item_id LEFT JOIN link_embeds l ON l.item_id=i.id GROUP BY i.id;
      UPDATE meta SET value='1100' WHERE key='seq';
      COMMIT;`);
  } finally {
    db.close();
  }
}
