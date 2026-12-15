import test from 'node:test';
import assert from 'node:assert/strict';
import { formatShareExpiry, shareFallbackActions, shareLinkUrl, shareReachability } from '../src/lib/shareReachability.ts';
import { previewText, sharePreview } from '../src/lib/sharePreview.ts';
import { shareGrants } from '../src/lib/shelf.ts';

const local = 'http://127.0.0.1:7433';
const wifi = 'http://192.168.1.14:7433';
const tailnet = 'https://studio.example.ts.net';
const serve = { connected: true, serve_active: true, serve_verified: true, serve_url: tailnet };
const link = { token: 'Qx-a_12', url: local + '/s/Qx-a_12' };

test('loopback and wildcard listeners never become copied share links', () => {
  for (const host of [local, 'http://127.0.0.2', 'http://localhost:5173', 'https://localhost.',
    'http://tauri.localhost', 'http://[::1]', 'http://[::ffff:127.0.0.1]', 'http://[::]', 'http://0.0.0.0:7433', 'tauri://localhost', '']) {
    const access = shareReachability({ hub: { listen: '0.0.0.0:7433', lan_discovery_enabled: true },
      tailscale: { ...serve, serve_active: false, dns_name: 'studio.example.ts.net' } }, host);
    assert.equal(access.tier, 'loopback', host);
    assert.equal(access.audience, 'Only this computer can open links right now.');
    assert.equal(access.canCreateLink, false);
    assert.equal(shareLinkUrl(access, link), '');
  }
});

test('local alternatives copy only available text or real files and always allow exporting a selection', () => {
  assert.deepEqual(shareFallbackActions(0, true, false), { copyFiles: '', copyText: true, exportSelection: true });
  assert.deepEqual(shareFallbackActions(1, false, true), { copyFiles: 'Copy file', copyText: false, exportSelection: true });
  assert.deepEqual(shareFallbackActions(3, true, true), { copyFiles: 'Copy files', copyText: true, exportSelection: true });
  assert.deepEqual(shareFallbackActions(1, false, false), { copyFiles: '', copyText: false, exportSelection: true });
  assert.equal(shareFallbackActions(0, false, true).exportSelection, false);
});

test('LAN hubs and the bound Wi-Fi listener use a local address and never the desktop loopback', () => {
  for (const host of [wifi, 'http://10.0.0.4', 'http://172.16.0.1', 'http://172.31.255.254', 'http://studio.local',
    'https://studio.lan', 'http://studio', 'http://[fd12:3456::7]:7433', 'http://[::ffff:192.168.5.8]']) {
    const access = shareReachability(null, host);
    assert.equal(access.tier, 'lan', host);
    assert.equal(access.audience, 'Devices on your local Wi-Fi network.');
    assert.equal(access.online, 'Your computer must remain online.');
    assert.equal(shareLinkUrl(access, link), new URL(host).origin + '/s/' + link.token);
  }
  for (const hub of [{ lan_url: wifi }, { listen: '192.168.1.14:7433' }]) {
    assert.equal(shareLinkUrl(shareReachability({ hub }, local), link), wifi + '/s/' + link.token);
  }
});

test('private Serve wins over LAN and mere installation or a stale URL cannot open access', () => {
  const access = shareReachability({ hub: { lan_url: wifi }, tailscale: serve }, local);
  assert.equal(access.audience, 'Devices on your private Tailscale network.');
  assert.equal(access.tier, 'tailscale');
  assert.equal(shareLinkUrl(access, link), tailnet + '/s/' + link.token);
  for (const host of [tailnet, 'http://100.64.0.1:7433', 'http://100.127.255.254', 'http://[fd7a:115c:a1e0::1]']) {
    assert.equal(shareReachability(null, host).tier, 'tailscale', host);
  }
  for (const inactive of [{ serve_active: false }, { connected: false }, { serve_verified: false }]) {
    assert.equal(shareReachability({ tailscale: { ...serve, ...inactive } }, local).tier, 'loopback');
  }
  assert.equal(shareReachability({ tailscale: { ...serve, serve_url: 'https://studio.corp.example' } }, local).tier, 'tailscale');
  const routedElsewhere = { ...serve, share_url: '' };
  assert.equal(shareReachability({ tailscale: routedElsewhere }, tailnet).tier, 'loopback');
  assert.equal(shareReachability({ tailscale: routedElsewhere, hub: { share_base_url: tailnet } }, local).tier, 'loopback');
  assert.equal(shareReachability({ tailscale: routedElsewhere, hub: { lan_url: wifi } }, local).baseUrl, wifi);
});

test('only a matching Funnel or public origin promises access to anyone with the link', () => {
  const funnel = shareReachability({ tailscale: { ...serve, serve_url: tailnet + '/s/', funnel_active: true } }, local);
  assert.equal(funnel.tier, 'public');
  assert.equal(funnel.audience, 'Anyone with this link.');
  assert.equal(shareLinkUrl(funnel, link), tailnet + '/s/' + link.token);
  const secondary = { ...serve, funnel_active: true, share_url: tailnet + ':8443' };
  assert.equal(shareLinkUrl(shareReachability({ tailscale: secondary }, local), link), tailnet + ':8443/s/' + link.token);
  const other = shareReachability({ hub: { share_base_url: 'https://private.ts.net' }, tailscale: secondary }, local);
  assert.equal(other.tier, 'tailscale');
  const proxy = shareReachability({ hub: { share_base_url: 'https://share.example.org/', server_role: 'nas' }, tailscale: serve }, local);
  assert.equal(proxy.online, 'Your server must remain online.');
  assert.equal(proxy.tier, 'public');
  assert.equal(shareLinkUrl(proxy, link), 'https://share.example.org/s/' + link.token);
  assert.equal(shareReachability(null, 'https://hub.example.org').tier, 'public');
  assert.equal(shareReachability(null, 'https://tail.ts.net.example.org').tier, 'public');
});

test('credentials, queries, malformed URLs and untrusted schemes are never copied', () => {
  for (const bad of [local, 'not a URL', 'file:///tmp/secret', 'javascript:alert(1)', 'https://user:password@host.org',
    'https://host.org/?token=x', 'https://host.org/#private', 'https://host.org/other']) {
    const reach = shareReachability({ hub: { share_base_url: bad, lan_url: wifi } }, local);
    assert.equal(shareLinkUrl(reach, link), wifi + '/s/' + link.token, bad);
  }
});

test('expiry uses the local calendar across midnight and year boundaries and the exact expiry minute', () => {
  const now = new Date(2026, 11, 31, 16, 30);
  const tomorrow = new Date(2027, 0, 1, 16, 30);
  assert.equal(formatShareExpiry(tomorrow, now, 'en-US'), 'Tomorrow at 4:30 PM');
  assert.equal(formatShareExpiry(tomorrow, now, 'en-GB'), 'Tomorrow at 16:30');
  assert.equal(formatShareExpiry(new Date(2026, 11, 31, 23, 59), now, 'en-US'), 'Today at 11:59 PM');
  assert.equal(formatShareExpiry(new Date(2027, 0, 2, 0, 5), now, 'en-US'), 'Jan 2, 2027 at 12:05 AM');
});

test('the preview, submitted fields and local text omit private notes, sibling files and archived metadata', () => {
  const file = id => ({ id, item_id: 'post', filename: id + '.txt', kind: 'file', mime_type: 'text/plain',
    size_bytes: 42, blob_hash: id, created_at: '2026-09-20T12:00:00Z', linked_path: 'PRIVATE', extracted_text: 'PRIVATE' });
  const post = { id: 'post', body: 'Private note', attachments: [file('a'), file('b'), file('c')],
    created_at: '2026-09-20T11:30:00Z', tags: [{ name: 'PRIVATE' }],
    links: [{ url: 'https://example.org/', title: 'Original title', domain: 'example.org', description: 'Original description', article_text: 'PRIVATE' },
      { url: 'javascript:alert(1)' }] };
  const note = { id: 'note', body: 'Shared text', created_at: post.created_at };
  const targets = [{ item_id: 'post', attachment_id: 'c' }, { item_id: 'note' }, { item_id: 'post', attachment_id: 'a' }];
  const selected = sharePreview([post, note], shareGrants(targets), false);
  assert.deepEqual(selected.map(row => row.approval.id), ['note', 'post']);
  const approved = selected[1].approval;
  assert.deepEqual(approved.attachments.map(file => file.id), ['c', 'a']);
  assert.equal(approved.body, '');
  assert.equal(approved.created_at, file('c').created_at);
  assert.deepEqual(approved.links, []);
  assert.doesNotMatch(JSON.stringify(approved), /private|b\.txt/i);
  assert.equal(previewText(selected), 'Shared text');
  const withNote = sharePreview([post, note], shareGrants(targets), true)[1].approval;
  assert.equal(withNote.body, post.body);
  assert.deepEqual(withNote.links, []);
  assert.deepEqual(withNote.attachments, approved.attachments);
  const whole = sharePreview([post, note], shareGrants(targets, true), false)[1].approval;
  assert.deepEqual(whole.attachments.map(file => file.id), ['a', 'b', 'c']);
  assert.equal(whole.body, post.body);
  assert.equal(whole.created_at, post.created_at);
  assert.equal(whole.links[0].description, post.links[0].description);
  assert.doesNotMatch(JSON.stringify(whole), /PRIVATE|javascript/);
  const savedURL = { ...post, body: post.links[0].url };
  assert.equal(previewText(sharePreview([savedURL], shareGrants([{ item_id: 'post' }]), false)), savedURL.body);
});
