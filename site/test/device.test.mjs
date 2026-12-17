import assert from 'node:assert/strict';
import test from 'node:test';
import { detectDevice, identifyMac, installer } from '../public/assets/device.js';

const mac = { userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)', platform: 'MacIntel' };

test('MacIntel alone does not distinguish Intel from Apple Silicon', async () => {
  assert.deepEqual(detectDevice(mac), { os: 'mac' });
  assert.equal(installer(await identifyMac(mac)), null);
  const denied = { platform: 'macOS', getHighEntropyValues: async () => { throw new Error('Unavailable'); } };
  assert.equal(installer(await identifyMac({ ...mac, userAgentData: denied })), null);
  for (const [architecture, expected] of [['arm', 'silicon'], ['x86', 'intel'], ['', null]]) {
    const userAgentData = {
      platform: 'macOS',
      getHighEntropyValues: async () => ({ architecture, bitness: '64' })
    };
    assert.equal(installer(await identifyMac({ ...mac, userAgentData })), expected);
  }
});

test('touch-enabled iPadOS desktop mode goes to the pairing guide', () => {
  const device = detectDevice({ ...mac, maxTouchPoints: 5 });
  assert.equal(device.os, 'ipad');
  assert.equal(installer(device), null);
});

for (const [ua, os, file] of [
  ['Macintosh; ARM64 Mac OS X 14_4', 'mac', 'silicon'],
  ['Macintosh; x86_64 Mac OS X 10_15_7', 'mac', 'intel'],
  ['Windows NT 10.0; Win64; x64', 'windows', 'windows'],
  ['Windows NT 10.0; ARM64', 'windows', null],
  ['Windows NT 10.0; Win32; x86', 'windows', null],
  ['X11; Linux x86_64', 'linux', 'linux'],
  ['X11; Linux aarch64', 'linux', null],
  ['X11; Linux i686', 'linux', null],
  ['Linux; Android 15; Pixel', 'android', 'android'],
  ['iPhone; CPU iPhone OS 18_1 like Mac OS X', 'iphone', null],
  ['X11; CrOS x86_64', 'other', null],
  ['', 'other', null]
]) {
  test(ua || 'unknown device', () => {
    const device = detectDevice({ userAgent: ua });
    assert.equal(device.os, os);
    assert.equal(installer(device), file);
  });
}
