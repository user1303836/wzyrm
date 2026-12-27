import assert from 'node:assert/strict';
import { test } from 'node:test';
import { formatMixedReferenceText, referenceCopyToast, resolveCardCopyPlan } from '../src/lib/cardCopy.ts';
import { collectionEntries } from '../src/lib/shelf.ts';

function makeAttachment(id, itemId, overrides = {}) {
  return {
    id,
    item_id: itemId,
    kind: 'image',
    storage_mode: 'managed',
    storage_backend: 'local',
    filename: `${id}.png`,
    mime_type: 'image/png',
    size_bytes: 128,
    content_url: `/api/v1/attachments/${id}/content`,
    created_at: '2026-12-27T12:00:00Z',
    ...overrides
  };
}

function makeItem(id, overrides = {}) {
  return {
    id,
    seq: 1,
    channel_id: 'ch-notes',
    channel_slug: 'notes',
    author_kind: 'user',
    author_name: 'Tester',
    body: '',
    pinned: false,
    created_at: '2026-12-27T12:00:00Z',
    updated_at: '2026-12-27T12:00:00Z',
    ...overrides
  };
}

function makeShelfRefPost(id, sources, body = '') {
  const shelfEntries = sources.map(({ item, attachment }) => ({
    item_id: item.id,
    attachment_id: attachment?.id
  }));
  const refs = sources.map(({ item, available = true }, index) => ({
    source_item_id: id,
    target_item_id: item.id,
    relation: 'reference',
    position: index,
    target: available ? item : undefined
  }));
  return makeItem(id, {
    body,
    metadata: { kind: 'shelf_collection', shelf_entries: shelfEntries },
    refs
  });
}

test('reference-only multi-image post resolves honest link/file labels and preserves order', () => {
  const a1 = makeAttachment('a1', 's1');
  const a2 = makeAttachment('a2', 's2');
  const a3 = makeAttachment('a3', 's3');
  const s1 = makeItem('s1', { channel_slug: 'general', attachments: [a1] });
  const s2 = makeItem('s2', { channel_slug: 'general', attachments: [a2] });
  const s3 = makeItem('s3', { channel_slug: 'general', attachments: [a3] });
  const post = makeShelfRefPost('ref-multi', [
    { item: s1, attachment: a1 },
    { item: s2, attachment: a2 },
    { item: s3, attachment: a3 }
  ]);
  const collection = collectionEntries(post);
  const references = post.refs.filter((r) => r.relation !== 'copy' && r.target);

  const browserPlan = resolveCardCopyPlan({
    item: post, selectedFiles: [], visible: [], collection, references, source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(browserPlan.kind, 'reference-files');
  assert.equal(browserPlan.available, true);
  assert.equal(browserPlan.label, 'Copy reference links');
  assert.deepEqual(browserPlan.files.map((f) => f.id), ['a1', 'a2', 'a3']);

  const desktopPlan = resolveCardCopyPlan({
    item: post, selectedFiles: [], visible: [], collection, references, source: null, desktop: true, browserImageCopy: true
  });
  assert.equal(desktopPlan.kind, 'reference-files');
  assert.equal(desktopPlan.label, 'Copy referenced files');
});

test('reference-only single-file post distinguishes browser image copy, link fallback, non-image files, and desktop', () => {
  const img = makeAttachment('img1', 's1', { kind: 'image', filename: 'shot.png' });
  const pdf = makeAttachment('pdf1', 's2', { kind: 'document', filename: 'spec.pdf', mime_type: 'application/pdf' });
  const imgPost = makeShelfRefPost('ref-img', [{ item: makeItem('s1', { attachments: [img] }), attachment: img }]);
  const pdfPost = makeShelfRefPost('ref-pdf', [{ item: makeItem('s2', { attachments: [pdf] }), attachment: pdf }]);

  const imgBrowser = resolveCardCopyPlan({
    item: imgPost, selectedFiles: [], visible: [], collection: collectionEntries(imgPost),
    references: imgPost.refs, source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(imgBrowser.kind, 'reference-files');
  assert.equal(imgBrowser.label, 'Copy referenced image');

  const imgNoImageApi = resolveCardCopyPlan({
    item: imgPost, selectedFiles: [], visible: [], collection: collectionEntries(imgPost),
    references: imgPost.refs, source: null, desktop: false, browserImageCopy: false
  });
  assert.equal(imgNoImageApi.kind, 'reference-files');
  assert.equal(imgNoImageApi.label, 'Copy reference link');

  const pdfBrowser = resolveCardCopyPlan({
    item: pdfPost, selectedFiles: [], visible: [], collection: collectionEntries(pdfPost),
    references: pdfPost.refs, source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(pdfBrowser.kind, 'reference-files');
  assert.equal(pdfBrowser.label, 'Copy reference link');

  const pdfDesktop = resolveCardCopyPlan({
    item: pdfPost, selectedFiles: [], visible: [], collection: collectionEntries(pdfPost),
    references: pdfPost.refs, source: null, desktop: true, browserImageCopy: true
  });
  assert.equal(pdfDesktop.kind, 'reference-files');
  assert.equal(pdfDesktop.label, 'Copy referenced file');
});

test('reference-only text, link, and mixed posts resolve clean copy payloads', () => {
  const note1 = makeItem('n1', { body: 'First composition note' });
  const note2 = makeItem('n2', { body: 'Second lighting note' });
  const notesPost = makeShelfRefPost('ref-notes', [{ item: note1 }, { item: note2 }]);
  const notesPlan = resolveCardCopyPlan({
    item: notesPost, selectedFiles: [], visible: [], collection: collectionEntries(notesPost),
    references: notesPost.refs, source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(notesPlan.kind, 'reference-text');
  assert.equal(notesPlan.label, 'Copy reference content');
  assert.equal(notesPlan.allUrls, false);
  assert.equal(notesPlan.text, 'First composition note\n\nSecond lighting note');

  const link1 = makeItem('l1', { links: [{ id: 'lk1', item_id: 'l1', url: 'https://example.com/a', domain: 'example.com', status: 'ready', created_at: '' }] });
  const link2 = makeItem('l2', { links: [{ id: 'lk2', item_id: 'l2', url: 'https://example.com/b', canonical_url: 'https://example.com/b-canon', domain: 'example.com', status: 'ready', created_at: '' }] });
  const linksPost = makeShelfRefPost('ref-links', [{ item: link1 }, { item: link2 }]);
  const linksPlan = resolveCardCopyPlan({
    item: linksPost, selectedFiles: [], visible: [], collection: collectionEntries(linksPost),
    references: linksPost.refs, source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(linksPlan.kind, 'reference-text');
  assert.equal(linksPlan.label, 'Copy reference links');
  assert.equal(linksPlan.allUrls, true);
  assert.equal(linksPlan.text, 'https://example.com/a\nhttps://example.com/b-canon');

  const img = makeAttachment('m1', 's1');
  const imgSource = makeItem('s1', { attachments: [img] });
  const mixedPost = makeShelfRefPost('ref-mixed', [{ item: imgSource, attachment: img }, { item: note1 }]);
  const mixedPlan = resolveCardCopyPlan({
    item: mixedPost, selectedFiles: [], visible: [], collection: collectionEntries(mixedPost),
    references: mixedPost.refs, source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(mixedPlan.kind, 'reference-mixed');
  assert.equal(mixedPlan.label, 'Copy reference content');
  assert.equal(
    formatMixedReferenceText(mixedPlan.units, (f) => `http://hub${f.content_url}`),
    'http://hub/api/v1/attachments/m1/content\nFirst composition note'
  );
});

test('unavailable and offline reference-only posts are honestly marked unavailable instead of no-oping', () => {
  const gone = makeItem('s1', { attachments: [makeAttachment('a1', 's1')] });
  const unavailablePost = makeShelfRefPost('ref-gone', [{ item: gone, attachment: gone.attachments[0], available: false }]);
  const unavailablePlan = resolveCardCopyPlan({
    item: unavailablePost, selectedFiles: [], visible: [], collection: collectionEntries(unavailablePost),
    references: [], source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(unavailablePlan.kind, 'unavailable');
  assert.equal(unavailablePlan.available, false);
  assert.match(unavailablePlan.label, /referenced items unavailable/i);
  assert.equal(unavailablePlan.reason, 'Referenced items unavailable');

  const offlineFile = makeAttachment('off1', 's2', { source_offline: true });
  const offlineSource = makeItem('s2', { attachments: [offlineFile] });
  const offlinePost = makeShelfRefPost('ref-offline', [{ item: offlineSource, attachment: offlineFile }]);
  const offlinePlan = resolveCardCopyPlan({
    item: offlinePost, selectedFiles: [], visible: [], collection: collectionEntries(offlinePost),
    references: offlinePost.refs, source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(offlinePlan.kind, 'unavailable');
  assert.equal(offlinePlan.available, false);
  assert.match(offlinePlan.reason, /offline/i);

  // Mixed offline + online skips the offline file and copies the surviving online file.
  const onlineFile = makeAttachment('on1', 's3');
  const onlineSource = makeItem('s3', { attachments: [onlineFile] });
  const partialPost = makeShelfRefPost('ref-partial', [
    { item: offlineSource, attachment: offlineFile },
    { item: onlineSource, attachment: onlineFile }
  ]);
  const partialPlan = resolveCardCopyPlan({
    item: partialPost, selectedFiles: [], visible: [], collection: collectionEntries(partialPost),
    references: partialPost.refs, source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(partialPlan.kind, 'reference-files');
  assert.deepEqual(partialPlan.files.map((f) => f.id), ['on1']);
});

test('captioned reference posts, plain text posts, direct media posts, and selected files keep consistent behavior', () => {
  const gone = makeItem('s1', { attachments: [makeAttachment('a1', 's1')] });
  const captioned = makeShelfRefPost('ref-cap', [{ item: gone, available: false }], 'Curated reference caption');
  const captionedPlan = resolveCardCopyPlan({
    item: captioned, selectedFiles: [], visible: [], collection: collectionEntries(captioned),
    references: [], source: null, desktop: false, browserImageCopy: true
  });
  assert.deepEqual(captionedPlan, {
    kind: 'text', available: true, label: 'Copy content', text: 'Curated reference caption'
  });

  // Whitespace-only body falls through to available references instead of copying blank spaces.
  const img = makeAttachment('a2', 's2');
  const whitespaceRef = makeShelfRefPost('ref-ws', [{ item: makeItem('s2', { attachments: [img] }), attachment: img }], '   \n  ');
  const wsPlan = resolveCardCopyPlan({
    item: whitespaceRef, selectedFiles: [], visible: [], collection: collectionEntries(whitespaceRef),
    references: whitespaceRef.refs, source: null, desktop: false, browserImageCopy: false
  });
  assert.equal(wsPlan.kind, 'reference-files');
  assert.equal(wsPlan.label, 'Copy reference link');

  const directImg = makeAttachment('d1', 'p1');
  const mediaPost = makeItem('p1', { attachments: [directImg] });
  const mediaPlan = resolveCardCopyPlan({
    item: mediaPost, selectedFiles: [], visible: [directImg], collection: [], references: [], source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(mediaPlan.kind, 'file');
  assert.equal(mediaPlan.label, 'Copy content');

  const selectedPlan = resolveCardCopyPlan({
    item: mediaPost, selectedFiles: [directImg], visible: [directImg], collection: [], references: [], source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(selectedPlan.kind, 'selected');
  assert.equal(selectedPlan.label, 'Copy image');

  // Non-shelf generic item.refs reference-only post also works.
  const genericTarget = makeItem('g1', { attachments: [makeAttachment('ga1', 'g1'), makeAttachment('ga2', 'g1')] });
  const genericPost = makeItem('gp1', {
    refs: [{ source_item_id: 'gp1', target_item_id: 'g1', relation: 'reference', position: 0, target: genericTarget }]
  });
  const genericPlan = resolveCardCopyPlan({
    item: genericPost, selectedFiles: [], visible: [], collection: [], references: genericPost.refs, source: null, desktop: false, browserImageCopy: true
  });
  assert.equal(genericPlan.kind, 'reference-files');
  assert.equal(genericPlan.label, 'Copy reference links');
  assert.deepEqual(genericPlan.files.map((f) => f.id), ['ga1', 'ga2']);
});

test('referenceCopyToast maps file-link notices to reference-link notices and leaves image/native notices quiet', () => {
  assert.equal(referenceCopyToast('File link copied'), 'Reference link copied');
  assert.equal(referenceCopyToast('File links copied'), 'Reference links copied');
  assert.equal(referenceCopyToast('Image copied'), null);
  assert.equal(referenceCopyToast('File copied'), null);
  assert.equal(referenceCopyToast('3 files copied'), null);
});
